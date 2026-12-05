// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package nodeinit

import (
	"bytes"
	"fmt"
	"path/filepath"

	machinecontroller "github.com/gardener/machine-controller-manager/pkg/util/provider/machinecontroller"

	nodeagentconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/nodeagent/v1alpha1"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	"github.com/gardener/gardener/pkg/component/extensions/operatingsystemconfig/original/components"
	"github.com/gardener/gardener/pkg/component/extensions/operatingsystemconfig/original/components/gardeneruser"
	"github.com/gardener/gardener/pkg/component/extensions/operatingsystemconfig/original/components/sshdensurer"
	"github.com/gardener/gardener/pkg/utils"
)

const (
	// GardenadmBaseDir is the directory on the control plane machine that contains gardenadm-related files.
	GardenadmBaseDir = "/var/lib/gardenadm"
	// GardenadmPathDownloadScript is the path to the download script.
	GardenadmPathDownloadScript = GardenadmBaseDir + "/download.sh"
	// GardenadmBinaryDir is the directory on the control plane machine that contains the gardenadm binary.
	GardenadmBinaryDir = "/opt/bin"
	// GardenadmBinaryName is the name of the gardenadm binary.
	GardenadmBinaryName = "gardenadm"

	sshHostKeyPath = "/etc/ssh/ssh_host_rsa_key"
)

var (
	// GardenadmBinaryPath is the path to the gardenadm binary.
	GardenadmBinaryPath = filepath.Join(GardenadmBinaryDir, GardenadmBinaryName)
)

// GardenadmConfig returns the init units and the files for the OperatingSystemConfig for the first control plane node
// of a self-hosted shoot cluster. The hostPrivateKey is written as the machine's SSH host key so that the client can
// pin it instead of trusting it on first use.
// ### !CAUTION! ###
// Most cloud providers have a limit of 16 KB regarding the user-data that may be sent during VM creation.
// The result of this operating system config is exactly the user-data that will be sent to the providers.
// We must not exceed the 16 KB, so be careful when extending/changing anything in here.
// ### !CAUTION! ###
func GardenadmConfig(sshPublicKey string, hostPrivateKey []byte) ([]extensionsv1alpha1.Unit, []extensionsv1alpha1.File, error) {
	var (
		units []extensionsv1alpha1.Unit
		files []extensionsv1alpha1.File
	)

	for _, component := range []components.Component{
		gardeneruser.New(),
		sshdensurer.New(),
	} {
		u, f, err := component.Config(components.Context{SSHPublicKeys: []string{sshPublicKey}, SSHAccessEnabled: true})
		if err != nil {
			return nil, nil, fmt.Errorf("error generating gardener user component contents: %w", err)
		}

		units = append(units, u...)
		files = append(files, f...)
	}

	downloadScript, err := generateGardenadmDownloadScript()
	if err != nil {
		return nil, nil, fmt.Errorf("failed generating download script: %w", err)
	}

	files = append(files, []extensionsv1alpha1.File{
		{
			Path:        GardenadmPathDownloadScript,
			Permissions: new(int32(0755)),
			Content: extensionsv1alpha1.FileContent{
				Inline: &extensionsv1alpha1.FileContentInline{
					Encoding: "b64",
					Data:     utils.EncodeBase64(downloadScript),
				},
			},
		},
		{
			// Instruct gardener-node-agent to request a client certificate corresponding to the machine name.
			// Later on, when the node-agent-authorizer is enabled, gardener-node-agent's user will need to correspond to
			// a machine object name, which might be different from the node/host name.
			Path:        nodeagentconfigv1alpha1.MachineNameFilePath,
			Permissions: new(int32(0640)),
			Content: extensionsv1alpha1.FileContent{
				Inline: &extensionsv1alpha1.FileContentInline{
					Data: machinecontroller.MachineNamePlaceholder,
				},
				TransmitUnencoded: new(true),
			},
		},
		{
			// Provision the SSH host key so that the client can pin the corresponding public key and authenticate the
			// machine instead of trusting it on first use. The restart-sshd.service unit below reloads sshd so that it
			// serves this key.
			Path:        sshHostKeyPath,
			Permissions: new(int32(0600)),
			Content: extensionsv1alpha1.FileContent{
				Inline: &extensionsv1alpha1.FileContentInline{
					Encoding: "b64",
					Data:     utils.EncodeBase64(hostPrivateKey),
				},
			},
		},
	}...)

	units = append(units, extensionsv1alpha1.Unit{
		// sshd is already running with a self-generated host key by the time the OSC file above is written, so it must
		// be restarted to serve the provisioned key. gardener-node-agent re-runs this unit whenever the key changes
		// because it is listed in FilePaths.
		Name:    "restart-sshd.service",
		Command: new(extensionsv1alpha1.CommandRestart),
		Enable:  new(true),
		Content: new(`[Unit]
Description=Restarts sshd to serve the provisioned SSH host key
[Service]
Type=oneshot
ExecStart=/bin/sh -c "systemctl restart sshd.service || systemctl restart ssh.service"
[Install]
WantedBy=multi-user.target`),
		FilePaths: []string{sshHostKeyPath},
	})

	return units, files, nil
}

func generateGardenadmDownloadScript() ([]byte, error) {
	var script bytes.Buffer
	if err := initScriptTpl.Execute(&script, map[string]any{
		"binaryName":      GardenadmBinaryName,
		"binaryDirectory": GardenadmBinaryDir,
	}); err != nil {
		return nil, err
	}

	return script.Bytes(), nil
}
