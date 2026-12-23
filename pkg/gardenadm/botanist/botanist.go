// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package botanist

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"uuid"

	"github.com/go-logr/logr"
	"github.com/spf13/afero"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	"k8s.io/component-base/version"
	"k8s.io/utils/clock"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/gardener/gardener/imagevector"
	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardenletconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/gardenlet/v1alpha1"
	gardencorev1 "github.com/gardener/gardener/pkg/apis/core/v1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	fakekubernetes "github.com/gardener/gardener/pkg/client/kubernetes/fake"
	"github.com/gardener/gardener/pkg/extensions"
	"github.com/gardener/gardener/pkg/gardenadm"
	gardenadmadmission "github.com/gardener/gardener/pkg/gardenadm/admission"
	"github.com/gardener/gardener/pkg/gardenlet/operation"
	botanistpkg "github.com/gardener/gardener/pkg/gardenlet/operation/botanist"
	"github.com/gardener/gardener/pkg/nodeagent"
	"github.com/gardener/gardener/pkg/nodeagent/dbus"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	kubernetesutils "github.com/gardener/gardener/pkg/utils/kubernetes"
	sshutils "github.com/gardener/gardener/pkg/utils/ssh"
)

const (
	// GardenadmBaseDir is the directory that gardenadm works with for storing information, transferring manifests, etc.
	// NB: We don't use filepath.Join here, because we explicitly need Linux path separators for the target machine,
	// even when running `gardenadm bootstrap` on Windows.
	GardenadmBaseDir = "/var/lib/gardenadm"

	// shootUIDFileName is the name of the file storing the UID of the Shoot cluster.
	shootUIDFileName = "shoot-uid"
)

// GardenadmBotanist is a struct which has methods that perform operations for a self-hosted shoot cluster.
type GardenadmBotanist struct {
	*botanistpkg.Botanist

	HostName string
	DBus     dbus.DBus
	FS       afero.Afero

	Resources  gardenadm.Resources
	Extensions []Extension
	// Zone is the availability zone in which the new node is being added. This is used to set the
	// topology.kubernetes.io/zone label on the node resource.
	// This field is only relevant for shoot with unmanaged infrastructure.
	Zone *string
	// IsRestore is true when the botanist was created for `gardenadm restore`. It distinguishes restore from
	// `gardenadm init` even on an init retry, where a persisted ShootState makes Shoot.IsRestorePhase() return true.
	IsRestore bool

	operatingSystemConfigSecret *corev1.Secret

	// sshConnection is the SSH connection to the first control plane machine. It is set by ConnectToControlPlaneMachine
	// during `gardenadm bootstrap`.
	sshConnection *sshutils.Connection
}

// Extension contains the resources needed for an extension registration.
type Extension struct {
	ControllerRegistration *gardencorev1beta1.ControllerRegistration
	ControllerDeployment   *gardencorev1.ControllerDeployment
	ControllerInstallation *gardencorev1beta1.ControllerInstallation
}

var (
	// DirFS returns a fs.FS for the files in the given directory.
	// Exposed for testing.
	DirFS = os.DirFS
	// NewFs returns an afero.Fs.
	// Exposed for testing.
	NewFs = afero.NewOsFs
)

// NewGardenadmBotanistFromManifests reads the manifests from dir and initializes a new GardenadmBotanist with them.
// The gardener-apiserver admission chain is run against the Shoot before constructing the botanist — mutations are
// applied in-memory.
func NewGardenadmBotanistFromManifests(
	ctx context.Context,
	log logr.Logger,
	clientSet kubernetes.Interface,
	dir string,
	runsControlPlane bool,
) (
	*GardenadmBotanist,
	error,
) {
	resources, err := gardenadm.ReadManifests(log, DirFS(dir))
	if err != nil {
		return nil, fmt.Errorf("failed reading Kubernetes resources from config directory %s: %w", dir, err)
	}

	if err := gardenadmadmission.RunAdmissionChain(ctx, log, &resources); err != nil {
		return nil, fmt.Errorf("admission chain rejected the configuration: %w", err)
	}

	if !runsControlPlane {
		if !BastionSupported(resources.Shoot.Spec.Provider.Type, resources.ControllerRegistrations) {
			return nil, fmt.Errorf("bastion resource not supported by any controller registration")
		}
	}

	return NewGardenadmBotanistFromResources(ctx, log, clientSet, resources, runsControlPlane)
}

// NewGardenadmBotanistFromResources computes the extensions for the given resources and initializes a new
// GardenadmBotanist with them.
func NewGardenadmBotanistFromResources(
	ctx context.Context,
	log logr.Logger,
	clientSet kubernetes.Interface,
	resources gardenadm.Resources,
	runsControlPlane bool,
) (
	*GardenadmBotanist,
	error,
) {
	extensions, err := ComputeExtensions(resources, runsControlPlane, v1beta1helper.HasManagedInfrastructure(resources.Shoot))
	if err != nil {
		return nil, fmt.Errorf("failed computing extensions: %w", err)
	}

	b, err := NewGardenadmBotanist(ctx, log, clientSet, resources, extensions, runsControlPlane)
	if err != nil {
		return nil, fmt.Errorf("failed constructing botanist: %w", err)
	}

	return b, nil
}

// NewGardenadmBotanist creates a new botanist.GardenadmBotanist instance for the gardenadm command execution.
func NewGardenadmBotanist(
	ctx context.Context,
	log logr.Logger,
	clientSet kubernetes.Interface,
	resources gardenadm.Resources,
	extensions []Extension,
	runsControlPlane bool,
) (
	*GardenadmBotanist,
	error,
) {
	gardenadmBotanist, err := NewGardenadmBotanistWithoutResources(log)
	if err != nil {
		return nil, fmt.Errorf("failed creating gardenadm botanist: %w", err)
	}

	if err := initializeShootResource(ctx, clientSet, resources, gardenadmBotanist.FS, runsControlPlane); err != nil {
		return nil, fmt.Errorf("failed initializing shoot resource: %w", err)
	}

	gardenClient := newFakeGardenClient()
	if err := initializeFakeGardenResources(ctx, gardenClient, resources, extensions); err != nil {
		return nil, fmt.Errorf("failed initializing resources in fake garden client: %w", err)
	}

	gardenadmBotanist.Botanist, err = newBotanist(ctx, log, clientSet, gardenClient, gardenClient, resources, runsControlPlane)
	if err != nil {
		return nil, fmt.Errorf("failed creating botanist: %w", err)
	}

	if !gardenadmBotanist.Shoot.RunsControlPlane() {
		// For `gardenadm bootstrap`, we don't initialize the control plane machines with a "full OSC".
		// Instead, we provide a small alternative OSC, that only fetches the `gardenadm` binary from the registry.
		gardenadmBotanist.Shoot.Components.Extensions.OperatingSystemConfig, err = gardenadmBotanist.ControlPlaneBootstrapOperatingSystemConfig()
		if err != nil {
			return nil, err
		}
	}

	gardenadmBotanist.Resources = resources
	gardenadmBotanist.Extensions = extensions

	return gardenadmBotanist, nil
}

// NewGardenadmBotanistWithoutResources creates a new GardenadmBotanist without instantiating a Botanist struct.
func NewGardenadmBotanistWithoutResources(log logr.Logger) (*GardenadmBotanist, error) {
	hostName, err := nodeagent.GetHostName()
	if err != nil {
		return nil, fmt.Errorf("failed fetching hostname: %w", err)
	}

	gardenletConfig := &gardenletconfigv1alpha1.GardenletConfiguration{}
	gardenletconfigv1alpha1.SetObjectDefaults_GardenletConfiguration(gardenletConfig)

	// Stub `Operation`; used only for hostname/client-set creation (e.g., `gardenadm join`).
	b := &GardenadmBotanist{
		Botanist: &botanistpkg.Botanist{Operation: &operation.Operation{
			Logger:         log,
			Clock:          clock.RealClock{},
			Config:         gardenletConfig,
			GardenClient:   newFakeGardenClient(),
			SeedClientSet:  newFakeSeedClientSet(""),
			ShootClientSet: newFakeSeedClientSet(""),
		}},

		HostName: hostName,
		DBus:     dbus.New(log),
		FS:       afero.Afero{Fs: NewFs()},
	}

	if caBundle := imagevector.ContainersCABundle(); caBundle != nil && caBundle.Inline != nil {
		b.RegistryCABundle = caBundle.Inline
	}

	return b, nil
}

func newBotanist(
	ctx context.Context,
	log logr.Logger,
	clientSet kubernetes.Interface,
	gardenClient client.Client,
	gardenReader client.Reader,
	resources gardenadm.Resources,
	runsControlPlane bool,
) (
	*botanistpkg.Botanist,
	error,
) {
	keysAndValues := []any{"cloudProfile", resources.CloudProfile, "project", resources.Project, "shoot", resources.Shoot}
	if clientSet == nil {
		clientSet = newFakeSeedClientSet(resources.Shoot.Spec.Kubernetes.Version)
		log.Info("Initializing gardenadm botanist with fake client set", keysAndValues...) //nolint:logcheck
	} else {
		log.Info("Initializing gardenadm botanist with control plane client set", keysAndValues...) //nolint:logcheck
	}

	gardenletConfig := &gardenletconfigv1alpha1.GardenletConfiguration{}
	gardenletconfigv1alpha1.SetObjectDefaults_GardenletConfiguration(gardenletConfig)

	o, err := operation.Initialize(
		ctx,
		log,
		gardenReader,
		gardenClient,
		clientSet,
		nil, // gardenadm has no ShootClientMap
		gardenletConfig,
		&gardencorev1beta1.Gardener{Name: "gardenadm", Version: version.Get().GitVersion},
		resources.Shoot.Name,
		resources.Shoot,
		resources.Project,
		resources.CloudProfile,
		nil, // no `Seed` in gardenadm
		nil, // no `ExposureClass` in gardenadm
	)
	if err != nil {
		return nil, fmt.Errorf("failed initializing operation: %w", err)
	}

	if !runsControlPlane {
		// In self-hosted shoot clusters, kube-system is used as the control plane namespace.
		// However, when bootstrapping a self-hosted shoot cluster with `gardenadm bootstrap` using a temporary local cluster,
		// we want to avoid conflicts with kube-system components of the bootstrap cluster by placing all shoot-related
		// components in another namespace. In this case, we use the technical ID as the control plane namespace, as usual.
		o.Shoot.ControlPlaneNamespace = resources.Shoot.Status.TechnicalID
	}

	return botanistpkg.New(ctx, o)
}

func initializeFakeGardenResources(
	ctx context.Context,
	gardenClient client.Client,
	resources gardenadm.Resources,
	extensions []Extension,
) error {
	objects := []client.Object{resources.Shoot.DeepCopy()}

	for _, extension := range extensions {
		objects = append(
			objects,
			extension.ControllerRegistration.DeepCopy(),
			extension.ControllerDeployment.DeepCopy(),
			extension.ControllerInstallation.DeepCopy(),
		)
	}

	for _, configMap := range resources.ConfigMaps {
		objects = append(objects, configMap.DeepCopy())
	}
	for _, secret := range resources.Secrets {
		s := secret.DeepCopy()
		// The fake garden client does not run the kube-apiserver's Secret strategy, which merges stringData into data.
		// Do it here so consumers reading secret.Data (e.g. the OCI HelmRegistry reading the CA bundle) behave as they
		// would against a real garden cluster.
		if len(s.StringData) > 0 {
			if s.Data == nil {
				s.Data = make(map[string][]byte, len(s.StringData))
			}
			for k, v := range s.StringData {
				s.Data[k] = []byte(v)
			}
			s.StringData = nil
		}
		objects = append(objects, s)
	}
	for _, workloadIdentity := range resources.WorkloadIdentities {
		objects = append(objects, workloadIdentity.DeepCopy())
	}

	if resources.SecretBinding != nil {
		objects = append(objects, resources.SecretBinding.DeepCopy())
	}
	if resources.CredentialsBinding != nil {
		objects = append(objects, resources.CredentialsBinding.DeepCopy())
	}
	if resources.ShootState != nil {
		objects = append(objects, resources.ShootState.DeepCopy())
	}

	// BackupBucket/BackupEntry are only provided for `gardenadm restore` (exported by `gardenadm discover existing`).
	// `gardenadm init` computes them instead and does not need them.
	if resources.BackupBucket != nil {
		objects = append(objects, importedBackupBucket(resources.BackupBucket))
	}
	if resources.BackupEntry != nil {
		objects = append(objects, importedBackupEntry(resources.BackupEntry, resources.Shoot))
	}

	for _, obj := range objects {
		if err := gardenClient.Create(ctx, obj); client.IgnoreAlreadyExists(err) != nil {
			return fmt.Errorf("failed creating %T %s: %w", obj, obj.GetName(), err)
		}
	}

	return nil
}

// importedBackupBucket prepares the exported BackupBucket for being used in the fake garden client. The object is used as
// is (spec, labels, annotations), except for:
//   - status: it describes the state of the source environment and must not leak into the restore, so that the
//     reconciliation starts as for a new object.
//   - spec.seedName: gardenadm has no Seed, hence the in-process reconciler is responsible for the object (same as
//     `.Deploy()` of the BackupBucket component, which only sets it if a Seed is present).
//   - the `gardener.cloud/operation` and `gardener.cloud/timestamp` annotations: they describe an operation requested in
//     the source environment (e.g. `migrate`) and take precedence over the status when computing the operation type, so
//     they must not leak into the restore.
func importedBackupBucket(in *gardencorev1beta1.BackupBucket) *gardencorev1beta1.BackupBucket {
	out := in.DeepCopy()
	out.Status = gardencorev1beta1.BackupBucketStatus{}
	out.Spec.SeedName = nil
	removeOperationAnnotations(out)
	return out
}

// importedBackupEntry prepares the exported BackupEntry for being used in the fake garden client. Same as for the
// BackupBucket, the status is dropped, spec.seedName is cleared (self-hosted shoots have no seed), and the operation
// annotations are removed. Additionally, the owner reference to the Shoot is re-applied since `gardenadm discover
// existing` drops all owner references, but the BackupEntry reconciler reads the Shoot name from it.
func importedBackupEntry(in *gardencorev1beta1.BackupEntry, shoot *gardencorev1beta1.Shoot) *gardencorev1beta1.BackupEntry {
	out := in.DeepCopy()
	out.Status = gardencorev1beta1.BackupEntryStatus{}
	out.Spec.SeedName = nil
	removeOperationAnnotations(out)

	ownerRef := metav1.NewControllerRef(shoot, gardencorev1beta1.SchemeGroupVersion.WithKind("Shoot"))
	ownerRef.BlockOwnerDeletion = new(false)
	out.OwnerReferences = []metav1.OwnerReference{*ownerRef}

	return out
}

func removeOperationAnnotations(obj client.Object) {
	annotations := obj.GetAnnotations()
	delete(annotations, v1beta1constants.GardenerOperation)
	delete(annotations, v1beta1constants.GardenerTimestamp)
	obj.SetAnnotations(annotations)
}

func newFakeGardenClient() client.Client {
	return fakeclient.
		NewClientBuilder().
		WithScheme(kubernetes.GardenScheme).
		WithStatusSubresource(
			&gardencorev1beta1.BackupBucket{},
			&gardencorev1beta1.BackupEntry{},
			&gardencorev1beta1.ControllerInstallation{},
			&gardencorev1beta1.Shoot{},
		).
		Build()
}

func newFakeSeedClientSet(kubernetesVersion string) kubernetes.Interface {
	return fakekubernetes.
		NewClientSetBuilder().
		WithClient(fakeclient.
			NewClientBuilder().
			WithScheme(kubernetes.SeedScheme).
			Build(),
		).
		WithRESTConfig(&rest.Config{}).
		WithVersion(kubernetesVersion).
		Build()
}

func initializeShootResource(
	ctx context.Context,
	clientSet kubernetes.Interface,
	resources gardenadm.Resources,
	fs afero.Afero,
	runsControlPlane bool,
) error {
	shoot := resources.Shoot
	shoot.Status.TechnicalID = gardenerutils.ComputeTechnicalID(resources.Project.Name, shoot)
	shoot.Status.Gardener = gardencorev1beta1.Gardener{Name: "gardenadm", Version: version.Get().GitVersion}

	if runsControlPlane {
		// The Shoot UID determines the BackupBucket/BackupEntry names and thus the etcd backup location,
		// so it must stay stable across invocations.
		//
		// - `gardenadm restore`: UID comes from the Shoot status exported by `gardenadm discover existing`; preserve it.
		// - `gardenadm init`: no UID on the Shoot, so reuse the one persisted at /var/lib/gardenadm/shoot-uid,
		//   or generate and persist a new one (keeps retries of `gardenadm init` idempotent).
		if shoot.Status.UID == "" {
			uid, err := shootUID(fs)
			if err != nil {
				return fmt.Errorf("failed fetching shoot UID: %w", err)
			}
			shoot.Status.UID = uid
		}

		if resources.ShootState != nil {
			// Instruct the botanist and shoot package to read the ShootState and restore the state of extensions, secrets, etc.
			// For managed infrastructure, this restores the state exported by `gardenadm bootstrap`.
			// For unmanaged infrastructure on retry, this restores the bootstrap secrets persisted by `gardenadm init`.
			shoot.Status.LastOperation = &gardencorev1beta1.LastOperation{
				Type: gardencorev1beta1.LastOperationTypeRestore,
			}
		}
	} else {
		// For `gardenadm bootstrap`, a stable UID is preferred as some infrastructures depend on it. We check the Cluster
		// resource for a previously generated one. If no UID is found we generate a random one instead. Storing it locally
		// is no option as we might run on a client operating system, e.g. macOS or windows.
		if clientSet == nil {
			shoot.Status.UID = types.UID(uuid.New().String())
			return nil
		}

		cluster := &extensionsv1alpha1.Cluster{}
		if err := clientSet.Client().Get(ctx, client.ObjectKey{Name: shoot.Status.TechnicalID}, cluster); meta.IsNoMatchError(err) || apierrors.IsNotFound(err) {
			shoot.Status.UID = types.UID(uuid.New().String())
			return nil
		} else if err != nil {
			return fmt.Errorf("failed fetching cluster resource: %w", err)
		}

		shootFromCluster, err := extensions.ShootFromCluster(cluster)
		if err != nil {
			return fmt.Errorf("failed decoding shoot from cluster: %w", err)
		} else if shootFromCluster == nil {
			return fmt.Errorf("failed decoding shoot from cluster: decoded shoot is nil")
		}
		shoot.Status.UID = shootFromCluster.Status.UID
	}

	return nil
}

// ValidateShootStateForInit validates that a ShootState is present if the shoot has managed infrastructure. This is
// required when initializing the control plane, as the state of the infrastructure is restored from it.
func ValidateShootStateForInit(resources gardenadm.Resources) error {
	if v1beta1helper.HasManagedInfrastructure(resources.Shoot) && resources.ShootState == nil {
		return fmt.Errorf("shoot has managed infrastructure, but ShootState is missing " +
			"(the ShootState is usually exported by `gardenadm bootstrap` and read by `gardenadm init`): " +
			"you should either use `gardenadm bootstrap` to create the self-hosted shoot cluster with managed infrastructure or " +
			"remove the `Shoot.spec.{secret,credentials}BindingName` field to mark the shoot as having unmanaged infrastructure")
	}

	return nil
}

// ValidateBackupResourcesForRestore validates that the BackupBucket and BackupEntry manifests exported by
// `gardenadm discover existing` are present if the Shoot has a backup configuration, and that they are consistent with
// the Shoot. The etcd backup location is derived from the Shoot (`<BackupEntryName>/etcd-main` in the bucket), so
// imported objects with diverging names would point `gardenadm restore` to a different location than the one the
// etcd backup was taken from. Hence, we fail instead of silently using or ignoring them.
func (b *GardenadmBotanist) ValidateBackupResourcesForRestore(ctx context.Context) error {
	backupConfig := v1beta1helper.GetBackupConfigForShoot(b.Shoot.GetInfo(), nil)
	if backupConfig == nil {
		return nil
	}

	backupBucket, backupEntry := b.Resources.BackupBucket, b.Resources.BackupEntry
	if backupBucket == nil || backupEntry == nil {
		return fmt.Errorf("shoot has a backup configuration, but the config directory is missing the exported " +
			"core.gardener.cloud/v1beta1.BackupBucket and/or BackupEntry manifests (they are usually exported by " +
			"`gardenadm discover existing`, make sure both are present)")
	}

	// Same naming rule as for computing the BackupBucket (see `DefaultCoreBackupBucket`): the bucket name from the
	// backup configuration if set, the Shoot status UID otherwise.
	expectedBucketName := string(b.Shoot.GetInfo().Status.UID)
	if backupConfig.BucketName != nil {
		expectedBucketName = *backupConfig.BucketName
	}
	if backupBucket.Name != expectedBucketName {
		return fmt.Errorf("name of the imported BackupBucket (%q) does not match the name derived from the Shoot (%q)", backupBucket.Name, expectedBucketName)
	}
	// The BackupBucket and BackupEntry reconcilers dereference `spec.credentialsRef` without a nil check. A manifest
	// without it (e.g. hand-edited) would make them panic, hence we fail early with a clear error.
	if backupBucket.Spec.CredentialsRef == nil {
		return fmt.Errorf("the imported BackupBucket %q has no spec.credentialsRef", backupBucket.Name)
	}
	// The BackupBucket reconciler reads the credentials referenced by the imported bucket (not by the Shoot, the
	// reference in the Shoot is not propagated to an existing BackupBucket). `gardenadm discover existing` skips objects
	// it doesn't find, and without them the restore would only fail late, after etcd has been restored. Hence, we fail
	// early if they are missing in the config directory.
	if _, err := kubernetesutils.GetCredentialsByObjectReference(ctx, b.GardenClient, *backupBucket.Spec.CredentialsRef); err != nil {
		ref := backupBucket.Spec.CredentialsRef
		if apierrors.IsNotFound(err) {
			return fmt.Errorf("the credentials %s %s/%s referenced by the imported BackupBucket %q are missing in the config directory "+
				"(they are usually exported by `gardenadm discover existing`)", ref.Kind, ref.Namespace, ref.Name, backupBucket.Name)
		}
		return fmt.Errorf("failed reading the credentials referenced by the imported BackupBucket %q: %w", backupBucket.Name, err)
	}
	// The etcd backup configuration takes the provider from the Shoot (see `Botanist.DeployEtcd`), while the extension
	// BackupBucket is reconciled from the imported bucket. Both must agree on the provider.
	if backupBucket.Spec.Provider.Type != backupConfig.Provider {
		return fmt.Errorf("provider type of the imported BackupBucket (%q) does not match the provider of the Shoot's backup configuration (%q)", backupBucket.Spec.Provider.Type, backupConfig.Provider)
	}
	// The region of the extension BackupBucket restored with the etcd data is immutable. A diverging region would only
	// fail late, after etcd has been restored, hence we fail early.
	// The providerConfig is not compared: it can legitimately differ from the Shoot (changes in the Shoot are not
	// propagated to an existing BackupBucket), and the imported bucket reflects the one the backup was taken with.
	if expectedRegion := ptr.Deref(backupConfig.Region, b.Shoot.GetInfo().Spec.Region); backupBucket.Spec.Provider.Region != expectedRegion {
		return fmt.Errorf("region of the imported BackupBucket (%q) does not match the region of the Shoot's backup configuration (%q)", backupBucket.Spec.Provider.Region, expectedRegion)
	}
	if backupEntry.Name != b.Shoot.BackupEntryName {
		return fmt.Errorf("name of the imported BackupEntry (%q) does not match the name derived from the Shoot (%q)", backupEntry.Name, b.Shoot.BackupEntryName)
	}
	if backupEntry.Namespace != b.Shoot.GetInfo().Namespace {
		return fmt.Errorf("namespace of the imported BackupEntry (%q) does not match the Shoot namespace (%q)", backupEntry.Namespace, b.Shoot.GetInfo().Namespace)
	}
	if backupEntry.Spec.BucketName != backupBucket.Name {
		return fmt.Errorf("bucket name of the imported BackupEntry (%q) does not match the name of the imported BackupBucket (%q)", backupEntry.Spec.BucketName, backupBucket.Name)
	}

	return nil
}

func shootUID(fs afero.Afero) (types.UID, error) {
	var (
		path                    = filepath.Join(string(filepath.Separator), GardenadmBaseDir, shootUIDFileName)
		permissions os.FileMode = 0600
	)

	content, err := fs.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return "", fmt.Errorf("failed reading file %q: %w", path, err)
		}

		if err := fs.MkdirAll(filepath.Dir(path), permissions); err != nil {
			return "", fmt.Errorf("failed creating directory %q: %w", filepath.Dir(path), err)
		}

		content = []byte(uuid.New().String())
		if err := fs.WriteFile(path, content, permissions); err != nil {
			return "", fmt.Errorf("failed writing file %q: %w", path, err)
		}
	}

	return types.UID(content), nil
}

// BastionSupported indicates whether any of the given controller registrations supports the bastion resource kind.
// Exposed for testing.
func BastionSupported(providerType string, registrations []*gardencorev1beta1.ControllerRegistration) bool {
	return slices.ContainsFunc(registrations, func(r *gardencorev1beta1.ControllerRegistration) bool {
		return r != nil && slices.ContainsFunc(r.Spec.Resources, func(resource gardencorev1beta1.ControllerResource) bool {
			return resource.Type == providerType && resource.Kind == "Bastion"
		})
	})
}
