// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package botanist

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"

	machinev1alpha1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/component/extensions/operatingsystemconfig/original/components/rootcertificates"
	"github.com/gardener/gardener/pkg/gardenadm"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	"github.com/gardener/gardener/pkg/utils/imagevector"
	secretsutils "github.com/gardener/gardener/pkg/utils/secrets"
	sshutils "github.com/gardener/gardener/pkg/utils/ssh"
)

// ConnectToControlPlaneMachine opens an SSH connection via the Bastion to the first control plane machine of the
// self-hosted shoot. The connection is stored in the sshConnection field.
func (b *GardenadmBotanist) ConnectToControlPlaneMachine(ctx context.Context) error {
	machineList := &machinev1alpha1.MachineList{}
	if err := b.SeedClientSet.Client().List(ctx, machineList, client.InNamespace(b.Shoot.ControlPlaneNamespace)); err != nil {
		return fmt.Errorf("failed to list machines: %w", err)
	}
	if len(machineList.Items) == 0 {
		return fmt.Errorf("no control plane machines found")
	}
	machine := machineList.Items[0]

	machineAddr, found := gardenerutils.PreferredNodeAddress(machine.Status.Addresses)
	if !found {
		return fmt.Errorf("no addresses found for machine %q", machine.Name)
	}
	sshAddr := net.JoinHostPort(machineAddr, "22")

	sshKeypairSecret, found := b.SecretsManager.Get(v1beta1constants.SecretNameSSHKeyPair)
	if !found {
		return fmt.Errorf("secret %q not found", v1beta1constants.SecretNameSSHKeyPair)
	}

	sshHostKeypairSecret, found := b.SecretsManager.Get(v1beta1constants.SecretNameSSHHostKeyPair)
	if !found {
		return fmt.Errorf("secret %q not found", v1beta1constants.SecretNameSSHHostKeyPair)
	}

	conn, err := sshutils.Dial(ctx, sshAddr,
		sshutils.WithProxyConnection(b.Shoot.Components.Bastion.Connection),
		sshutils.WithUser("gardener"),
		sshutils.WithPrivateKeyBytes(sshKeypairSecret.Data[secretsutils.DataKeyRSAPrivateKey]),
		sshutils.WithHostKey(sshHostKeypairSecret.Data[secretsutils.DataKeySSHAuthorizedKeys]),
	)
	if err != nil {
		return fmt.Errorf("failed to connect to machine %q at %q via bastion: %w", machine.Name, sshAddr, err)
	}

	// We need root permissions for running gardenadm commands on the machine.
	// Also, add a line prefix to distinguish output from different machines.
	b.sshConnection = conn.RunAsUser("root").WithOutputPrefix(fmt.Sprintf("[%s] ", machine.Name))

	return nil
}

// SSHConnection returns the SSH connection to the control plane machine opened by ConnectToControlPlaneMachine.
func (b *GardenadmBotanist) SSHConnection() *sshutils.Connection {
	return b.sshConnection
}

// InstallRegistryCABundle installs the private container registry's CA bundle into the control plane machine's trust
// store, so that the subsequent `ctr` pull of the gardenadm binary can verify the registry's TLS certificate. It is a
// no-op unless a registry CA bundle is configured (via the image vector's containers CA bundle). Unlike shoot worker
// nodes, the control plane machine has no running kube-apiserver yet from which gardener-node-agent's init script would
// otherwise fetch and install the registry CA before pulling images, so we install it here directly from the bundle.
func (b *GardenadmBotanist) InstallRegistryCABundle(ctx context.Context) error {
	if b.RegistryCABundle == nil {
		return nil
	}

	updateLocalCACertificatesScript, err := rootcertificates.RenderUpdateLocalCACertificatesScript()
	if err != nil {
		return fmt.Errorf("failed rendering CA update script: %w", err)
	}

	if _, _, err := b.sshConnection.Run(ctx, "mkdir -p "+strings.Join([]string{
		rootcertificates.PathLocalSSLCerts,
		rootcertificates.PathPKITrustAnchors,
		path.Dir(rootcertificates.PathUpdateLocalCACertificates),
	}, " ")); err != nil {
		return fmt.Errorf("failed creating CA directories on control plane machine: %w", err)
	}

	// Write the CA bundle to both Debian/Flatcar and RedHat/SUSE trust anchor paths.
	for _, caPath := range []string{rootcertificates.PathLocalSSLRegistryCACerts, rootcertificates.PathPKITrustAnchorsRegistryCACerts} {
		if err := b.sshConnection.Copy(ctx, caPath, "0644", []byte(*b.RegistryCABundle)); err != nil {
			return fmt.Errorf("failed copying registry CA bundle to %s on control plane machine: %w", caPath, err)
		}
	}

	if err := b.sshConnection.Copy(ctx, rootcertificates.PathUpdateLocalCACertificates, "0744", updateLocalCACertificatesScript); err != nil {
		return fmt.Errorf("failed copying CA update script to control plane machine: %w", err)
	}

	if _, stderr, err := b.sshConnection.Run(ctx, rootcertificates.PathUpdateLocalCACertificates); err != nil {
		out, _ := io.ReadAll(stderr)
		return fmt.Errorf("failed installing registry CA bundle into the control plane machine's trust store: %w: %s", err, string(out))
	}

	if _, stderr, err := b.sshConnection.Run(ctx, "systemctl restart containerd"); err != nil {
		out, _ := io.ReadAll(stderr)
		return fmt.Errorf("failed restarting containerd on control plane machine: %w: %s", err, string(out))
	}

	return nil
}

var (
	// envToOverrideFile maps ImageVector overwrite environment variables to their corresponding remote file paths on
	// the control plane machine. If the environment variable is set locally, the file is copied to the remote path
	// and ImageVectorOverrideEnv configures the remote commands to use the respective file.
	// NB: We don't use filepath.Join here, because we explicitly need Linux path separators for the target machine,
	// even when running `gardenadm bootstrap` on Windows.
	envToOverrideFile = map[string]string{
		imagevector.OverrideEnv:          GardenadmBaseDir + "/imagevector-overwrite.yaml",
		imagevector.ComponentOverrideEnv: GardenadmBaseDir + "/imagevector-overwrite-components.yaml",
		imagevector.OverrideChartsEnv:    GardenadmBaseDir + "/imagevector-overwrite-charts.yaml",
	}

	// ManifestsDir is the path where the manifests are copied to on the control plane machine.
	ManifestsDir = GardenadmBaseDir + "/manifests"

	manifestFilePermissions = "0600"
)

// CopyManifests copies all manifests needed for `gardenadm init` to the remote machine under GardenadmBaseDir.
func (b *GardenadmBotanist) CopyManifests(ctx context.Context, configDir fs.FS) error {
	if err := prepareRemoteDirs(ctx, b.sshConnection); err != nil {
		return err
	}

	// Copy all manifest files from --config-dir
	if err := gardenadm.VisitManifestFiles(configDir, func(path string, file fs.File) error {
		if err := b.sshConnection.CopyFile(ctx, filepath.Join(ManifestsDir, path), manifestFilePermissions, file); err != nil {
			return fmt.Errorf("failed copying file %s: %w", path, err)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("error copying manifests: %w", err)
	}

	if err := copyImageVectorOverrides(ctx, b.sshConnection); err != nil {
		return err
	}

	if err := b.copyShootUID(ctx); err != nil {
		return err
	}

	return b.copyShootState(ctx)
}

func prepareRemoteDirs(ctx context.Context, conn *sshutils.Connection) error {
	// Empty manifests dir to start with a clean state on re-runs
	if _, _, err := conn.Run(ctx, "rm -rf "+ManifestsDir); err != nil {
		return fmt.Errorf("error removing manifests dir: %w", err)
	}
	if _, _, err := conn.Run(ctx, "mkdir -p "+ManifestsDir); err != nil {
		return fmt.Errorf("error ensuring manifests dir: %w", err)
	}

	return nil
}

func copyImageVectorOverrides(ctx context.Context, conn *sshutils.Connection) error {
	for env, remotePath := range envToOverrideFile {
		localPath := os.Getenv(env)
		if localPath == "" {
			continue
		}

		if err := func() (rErr error) {
			localFile, err := os.Open(localPath) // #nosec: G304,G703 -- ImageVectorOverwrite is a feature.
			if err != nil {
				return fmt.Errorf("error opening %s file: %w", env, err)
			}
			defer func() {
				if closeErr := localFile.Close(); closeErr != nil {
					rErr = errors.Join(rErr, closeErr)
				}
			}()

			if err := conn.CopyFile(ctx, remotePath, manifestFilePermissions, localFile); err != nil {
				return fmt.Errorf("error copying %s file: %w", env, err)
			}
			return nil
		}(); err != nil {
			return err
		}
	}

	return nil
}

func (b *GardenadmBotanist) copyShootUID(ctx context.Context) error {
	var (
		targetPath  = filepath.Join(string(filepath.Separator), GardenadmBaseDir, shootUIDFileName)
		content     = []byte(b.Shoot.GetInfo().Status.UID)
		permissions = "0600"
	)
	return b.sshConnection.Copy(ctx, targetPath, permissions, content)
}

func (b *GardenadmBotanist) copyShootState(ctx context.Context) error {
	shootState := &gardencorev1beta1.ShootState{}
	if err := b.GardenClient.Get(ctx, client.ObjectKeyFromObject(b.Shoot.GetInfo()), shootState); err != nil {
		return fmt.Errorf("error getting ShootState: %w", err)
	}

	// Clear fields that must not be set on creation
	shootState.SetResourceVersion("")

	shootStateBytes, err := runtime.Encode(kubernetes.GardenCodec.EncoderForVersion(kubernetes.GardenSerializer, gardencorev1beta1.SchemeGroupVersion), shootState)
	if err != nil {
		return fmt.Errorf("error encoding ShootState: %w", err)
	}

	if err := b.sshConnection.Copy(ctx, filepath.Join(ManifestsDir, "shootstate.yaml"), manifestFilePermissions, shootStateBytes); err != nil {
		return fmt.Errorf("error copying ShootState: %w", err)
	}

	return nil
}

// ImageVectorOverrideEnv returns the image vector overwrite environment variables for remote commands based on the
// existence in the local environment in a key=value string format. The pairs are separated by spaces, values are
// quoted, and a trailing space is added for convenience, so that the output can be directly prepended to remote
// commands.
func ImageVectorOverrideEnv() string {
	out := strings.Builder{}

	for env, filePath := range envToOverrideFile {
		if os.Getenv(env) != "" {
			fmt.Fprintf(&out, "%s=%q ", env, filePath)
		}
	}

	return out.String()
}
