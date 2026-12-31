// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package mutator

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/Masterminds/semver/v3"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/utils/ptr"

	"github.com/gardener/gardener/pkg/api"
	"github.com/gardener/gardener/pkg/api/core/helper"
	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	"github.com/gardener/gardener/pkg/apis/core"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	admissioninitializer "github.com/gardener/gardener/pkg/apiserver/admission/initializer"
	gardencoreinformers "github.com/gardener/gardener/pkg/client/core/informers/externalversions"
	gardencorev1beta1listers "github.com/gardener/gardener/pkg/client/core/listers/core/v1beta1"
	"github.com/gardener/gardener/pkg/controllerutils"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	versionutils "github.com/gardener/gardener/pkg/utils/version"
	plugin "github.com/gardener/gardener/plugin/pkg"
)

// Register registers a plugin.
func Register(plugins *admission.Plugins) {
	plugins.Register(plugin.PluginNameShootMutator, func(_ io.Reader) (admission.Interface, error) {
		return New(), nil
	})
}

// MutateShoot is an implementation of admission.Interface.
type MutateShoot struct {
	*admission.Handler

	cloudProfileLister           gardencorev1beta1listers.CloudProfileLister
	namespacedCloudProfileLister gardencorev1beta1listers.NamespacedCloudProfileLister
	seedLister                   gardencorev1beta1listers.SeedLister
	extensionProfileLister       gardencorev1beta1listers.ExtensionProfileLister
	readyFunc                    admission.ReadyFunc
}

var (
	_ = admissioninitializer.WantsCoreInformerFactory(&MutateShoot{})

	readyFuncs []admission.ReadyFunc
)

// New creates a new MutateShoot admission plugin.
func New() *MutateShoot {
	return &MutateShoot{
		Handler: admission.NewHandler(admission.Create, admission.Update),
	}
}

// AssignReadyFunc assigns the ready function to the admission handler.
func (m *MutateShoot) AssignReadyFunc(f admission.ReadyFunc) {
	m.readyFunc = f
	m.SetReadyFunc(f)
}

// SetCoreInformerFactory gets Lister from SharedInformerFactory.
func (m *MutateShoot) SetCoreInformerFactory(f gardencoreinformers.SharedInformerFactory) {
	cloudProfileInformer := f.Core().V1beta1().CloudProfiles()
	m.cloudProfileLister = cloudProfileInformer.Lister()

	namespacedCloudProfileInformer := f.Core().V1beta1().NamespacedCloudProfiles()
	m.namespacedCloudProfileLister = namespacedCloudProfileInformer.Lister()

	seedInformer := f.Core().V1beta1().Seeds()
	m.seedLister = seedInformer.Lister()

	extensionProfileInformer := f.Core().V1beta1().ExtensionProfiles()
	m.extensionProfileLister = extensionProfileInformer.Lister()

	readyFuncs = append(
		readyFuncs,
		cloudProfileInformer.Informer().HasSynced,
		namespacedCloudProfileInformer.Informer().HasSynced,
		seedInformer.Informer().HasSynced,
		extensionProfileInformer.Informer().HasSynced,
	)
}

// ValidateInitialization checks whether the plugin was correctly initialized.
func (m *MutateShoot) ValidateInitialization() error {
	if m.cloudProfileLister == nil {
		return errors.New("missing cloudProfile lister")
	}
	if m.namespacedCloudProfileLister == nil {
		return errors.New("missing namespacedCloudProfile lister")
	}
	if m.seedLister == nil {
		return errors.New("missing seed lister")
	}
	if m.extensionProfileLister == nil {
		return errors.New("missing extensionProfile lister")
	}
	return nil
}

var _ admission.MutationInterface = (*MutateShoot)(nil)

// Admit mutates the Shoot.
func (m *MutateShoot) Admit(_ context.Context, a admission.Attributes, _ admission.ObjectInterfaces) error {
	// Wait until the caches have been synced
	if m.readyFunc == nil {
		m.AssignReadyFunc(func() bool {
			for _, readyFunc := range readyFuncs {
				if !readyFunc() {
					return false
				}
			}
			return true
		})
	}
	if !m.WaitForReady() {
		return admission.NewForbidden(a, errors.New("not yet ready to handle request"))
	}

	// Ignore all kinds other than Shoot
	if a.GetKind().GroupKind() != core.Kind("Shoot") {
		return nil
	}

	var (
		shoot    *core.Shoot
		oldShoot = &core.Shoot{}

		allErrs field.ErrorList
	)

	shoot, ok := a.GetObject().(*core.Shoot)
	if !ok {
		return apierrors.NewBadRequest("could not convert object to Shoot")
	}

	if a.GetOperation() == admission.Update {
		oldShoot, ok = a.GetOldObject().(*core.Shoot)
		if !ok {
			return apierrors.NewBadRequest("could not convert old object to Shoot")
		}
	}

	// Conceptually, the below validation belongs to the `ShootValidator` admission plugin.
	// However it cannot be put there because:
	// - `shootStrategy.PrepareForCreate` syncs the `.spec.cloudProfileName` and `.spec.cloudProfile` fields.
	// - `PrepareForCreate` of a strategy implementation is executed before the validating admission plugins.
	// Hence, a validating admission plugin such as `ShootValidator` always receives an object with both of the fields populated
	// and the validation always fails. That's why the validation is moved to the `ShootMutator`.
	if a.GetOperation() == admission.Create {
		if len(ptr.Deref(shoot.Spec.CloudProfileName, "")) > 0 && shoot.Spec.CloudProfile != nil {
			return fmt.Errorf("new shoot can only specify either cloudProfileName or cloudProfile reference")
		}
	}

	cloudProfileSpec, err := gardenerutils.GetCloudProfileSpec(m.cloudProfileLister, m.namespacedCloudProfileLister, shoot)
	if err != nil {
		return apierrors.NewInternalError(fmt.Errorf("could not find referenced cloud profile: %w", err))
	}
	if cloudProfileSpec == nil {
		return nil
	}

	var seed *gardencorev1beta1.Seed
	if shoot.Spec.SeedName != nil {
		seed, err = m.seedLister.Get(*shoot.Spec.SeedName)
		if err != nil {
			return apierrors.NewInternalError(fmt.Errorf("could not find referenced seed %q: %w", *shoot.Spec.SeedName, err))
		}
	}

	mutationContext := &mutationContext{
		cloudProfileSpec: cloudProfileSpec,
		seed:             seed,
		shoot:            shoot,
		oldShoot:         oldShoot,
	}

	if a.GetOperation() == admission.Create {
		addCreatedByAnnotation(shoot, a.GetUserInfo().GetName())
	}

	mutationContext.defaultMaintenanceWindow(a)
	mutationContext.defaultShootNetworks(helper.IsWorkerless(shoot))
	allErrs = append(allErrs, mutationContext.defaultKubernetes()...)
	allErrs = append(allErrs, mutationContext.defaultKubernetesVersionForWorkers()...)
	mutationContext.defaultWorkerArchitectures()
	allErrs = append(allErrs, mutationContext.ensureMachineImages()...)
	mutationContext.defaultSSHAccess()

	allErrs = append(allErrs, m.resolveExtensionComponentVersions(shoot)...)

	// Metadata annotations are maintained after all mutations so that they are based on the defaulted Shoot.
	mutationContext.addMetadataAnnotations(a)

	if len(allErrs) > 0 {
		return admission.NewForbidden(a, allErrs.ToAggregate())
	}

	return nil
}

type mutationContext struct {
	cloudProfileSpec *gardencorev1beta1.CloudProfileSpec
	seed             *gardencorev1beta1.Seed
	shoot            *core.Shoot
	oldShoot         *core.Shoot
}

func addCreatedByAnnotation(shoot *core.Shoot, userName string) {
	metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, v1beta1constants.GardenCreatedBy, userName)
}

func (c *mutationContext) defaultShootNetworks(workerless bool) {
	if c.seed == nil {
		return
	}

	c.defaultPodsNetwork(workerless)
	c.defaultServicesNetwork(workerless)
}

func (c *mutationContext) defaultPodsNetwork(workerless bool) {
	if c.shoot.Spec.Networking.Pods != nil || workerless {
		return
	}

	defaults := c.seed.Spec.Networks.ShootDefaults
	if defaults == nil || defaults.Pods == nil {
		return
	}

	if cidrMatchesIPFamily(*defaults.Pods, c.shoot.Spec.Networking.IPFamilies) {
		c.shoot.Spec.Networking.Pods = defaults.Pods
	}
}

func (c *mutationContext) defaultServicesNetwork(workerless bool) {
	if c.shoot.Spec.Networking.Services != nil {
		return
	}

	defaults := c.seed.Spec.Networks.ShootDefaults
	if defaults != nil && defaults.Services != nil &&
		cidrMatchesIPFamily(*defaults.Services, c.shoot.Spec.Networking.IPFamilies) {
		c.shoot.Spec.Networking.Services = defaults.Services
		return
	}

	if workerless && slices.Contains(c.shoot.Spec.Networking.IPFamilies, core.IPFamilyIPv6) {
		ulaCIDR := generateULAServicesCIDR()
		c.shoot.Spec.Networking.Services = &ulaCIDR
	}
}

func cidrMatchesIPFamily(cidr string, ipfamilies []core.IPFamily) bool {
	ip, _, _ := net.ParseCIDR(cidr)
	return ip != nil && (ip.To4() != nil && slices.Contains(ipfamilies, core.IPFamilyIPv4) || ip.To4() == nil && slices.Contains(ipfamilies, core.IPFamilyIPv6))
}

// generateULAServicesCIDR generates a /112 ULA (Unique Local Address) CIDR for IPv6 services.
func generateULAServicesCIDR() string {
	// Generate a random 40-bit Global ID (5 bytes) for the ULA
	// ULA format: fd + 40-bit Global ID + 16-bit Subnet-ID + 64-bit Interface ID
	// For services, we use a /112 which leaves 16 bits for service IPs

	var globalID [5]byte
	if _, err := rand.Read(globalID[:]); err != nil {
		// Fallback to a deterministic value if random generation fails
		return "fd00:10:2::/112"
	}

	// Format as fd + 5 bytes of Global ID + 2 bytes of Subnet ID (using 0000 for services)
	return fmt.Sprintf("fd%02x:%02x%02x:%02x%02x::/112",
		globalID[0], globalID[1], globalID[2], globalID[3], globalID[4])
}

func (c *mutationContext) defaultKubernetes() field.ErrorList {
	var path = field.NewPath("spec", "kubernetes")

	defaultVersion, errList := defaultKubernetesVersion(c.cloudProfileSpec.Kubernetes.Versions, c.shoot.Spec.Kubernetes.Version, path.Child("version"))
	if len(errList) > 0 {
		return errList
	}

	if defaultVersion != nil {
		c.shoot.Spec.Kubernetes.Version = *defaultVersion
	}

	return nil
}

// defaultMaintenanceWindow defaults auto-rotation settings for newly created shoots.
func (c *mutationContext) defaultMaintenanceWindow(a admission.Attributes) {
	if a.GetOperation() != admission.Create {
		return
	}

	if c.shoot.Spec.Maintenance == nil {
		c.shoot.Spec.Maintenance = &core.Maintenance{}
	}
	if c.shoot.Spec.Maintenance.AutoRotation == nil {
		c.shoot.Spec.Maintenance.AutoRotation = &core.MaintenanceAutoRotation{}
	}
	if c.shoot.Spec.Maintenance.AutoRotation.Credentials == nil {
		c.shoot.Spec.Maintenance.AutoRotation.Credentials = &core.MaintenanceCredentialsAutoRotation{}
	}
	if c.shoot.Spec.Maintenance.AutoRotation.Credentials.ETCDEncryptionKey == nil {
		c.shoot.Spec.Maintenance.AutoRotation.Credentials.ETCDEncryptionKey = &core.MaintenanceRotationConfig{
			RotationPeriod: &metav1.Duration{Duration: v1beta1constants.ETCDEncryptionKeyAutoRotationPeriod},
		}
	}
}

func defaultKubernetesVersion(constraints []gardencorev1beta1.ExpirableVersion, shootVersion string, fldPath *field.Path) (*string, field.ErrorList) {
	var (
		allErrs           = field.ErrorList{}
		shootVersionMajor *uint64
		shootVersionMinor *uint64
		versionParts      = strings.Split(shootVersion, ".")
	)

	if len(versionParts) == 3 {
		return nil, allErrs
	}
	if len(versionParts) == 2 && len(versionParts[1]) > 0 {
		v, err := strconv.ParseUint(versionParts[1], 10, 0)
		if err != nil {
			allErrs = append(allErrs, field.Invalid(fldPath, versionParts[1], "must be a semantic version"))
			return nil, allErrs
		}
		shootVersionMinor = new(v)
	}
	if len(versionParts) >= 1 && len(versionParts[0]) > 0 {
		v, err := strconv.ParseUint(versionParts[0], 10, 0)
		if err != nil {
			allErrs = append(allErrs, field.Invalid(fldPath, versionParts[0], "must be a semantic version"))
			return nil, allErrs
		}
		shootVersionMajor = new(v)
	}

	if latestVersion := findLatestSupportedVersion(constraints, shootVersionMajor, shootVersionMinor); latestVersion != nil {
		return new(latestVersion.String()), nil
	}

	allErrs = append(allErrs, field.Invalid(fldPath, shootVersion, fmt.Sprintf("couldn't find a suitable version for %s. Suitable versions have a non-expired expiration date and are no 'preview' versions. 'Preview'-classified versions have to be selected explicitly", shootVersion)))
	return nil, allErrs
}

func findLatestSupportedVersion(constraints []gardencorev1beta1.ExpirableVersion, major, minor *uint64) *semver.Version {
	var latestVersion *semver.Version
	for _, versionConstraint := range constraints {
		if !v1beta1helper.VersionIsSupported(versionConstraint) {
			continue
		}

		// CloudProfile cannot contain invalid semVer shootVersion
		cpVersion := semver.MustParse(versionConstraint.Version)

		// defaulting on patch level: version has to have the same major and minor kubernetes version
		if major != nil && cpVersion.Major() != *major {
			continue
		}

		if minor != nil && cpVersion.Minor() != *minor {
			continue
		}

		if latestVersion == nil || cpVersion.GreaterThan(latestVersion) {
			latestVersion = cpVersion
		}
	}

	return latestVersion
}

func (c *mutationContext) defaultKubernetesVersionForWorkers() field.ErrorList {
	var path = field.NewPath("spec", "provider")

	for i, worker := range c.shoot.Spec.Provider.Workers {
		idxPath := path.Child("workers").Index(i)

		if worker.Kubernetes != nil {
			if errList := c.defaultKubernetesVersionForWorker(idxPath, worker); len(errList) > 0 {
				return errList
			}
		}
	}

	return nil
}

func (c *mutationContext) defaultKubernetesVersionForWorker(idxPath *field.Path, worker core.Worker) field.ErrorList {
	if worker.Kubernetes.Version == nil {
		return nil
	}

	defaultVersion, errList := defaultKubernetesVersion(c.cloudProfileSpec.Kubernetes.Versions, *worker.Kubernetes.Version, idxPath.Child("kubernetes", "version"))
	if len(errList) > 0 {
		return errList
	}

	if defaultVersion != nil {
		worker.Kubernetes.Version = defaultVersion
	}
	return nil
}

// defaultWorkerArchitectures sets the architecture for workers that have none specified.
// It infers the architecture from the machine type in the cloud profile when the machine type
// supports exactly one architecture; otherwise it falls back to amd64.
func (c *mutationContext) defaultWorkerArchitectures() {
	for i, worker := range c.shoot.Spec.Provider.Workers {
		if worker.Machine.Architecture != nil {
			continue
		}

		arch := v1beta1constants.ArchitectureAMD64

		if machineType := v1beta1helper.FindMachineTypeByName(c.cloudProfileSpec.MachineTypes, worker.Machine.Type); machineType != nil {
			if inferredArch := machineType.GetArchitecture(c.cloudProfileSpec.MachineCapabilities); inferredArch != "" {
				arch = inferredArch
			}
		}

		c.shoot.Spec.Provider.Workers[i].Machine.Architecture = &arch
	}
}

func (c *mutationContext) ensureMachineImages() field.ErrorList {
	allErrs := field.ErrorList{}

	if c.shoot.DeletionTimestamp == nil {
		for idx, worker := range c.shoot.Spec.Provider.Workers {
			fldPath := field.NewPath("spec", "provider", "workers").Index(idx)

			image, err := c.ensureMachineImage(c.oldShoot.Spec.Provider.Workers, worker, fldPath)
			if err != nil {
				allErrs = append(allErrs, err)
				continue
			}
			c.shoot.Spec.Provider.Workers[idx].Machine.Image = image
		}
	}

	return allErrs
}

func (c *mutationContext) ensureMachineImage(oldWorkers []core.Worker, worker core.Worker, fldPath *field.Path) (*core.ShootMachineImage, *field.Error) {
	// General approach with machine image defaulting in this code: Try to keep the machine image
	// from the old shoot object to not accidentally update it to the default machine image.
	// This should only happen in the maintenance time window of shoots and is performed by the
	// shoot maintenance controller.

	// For unmanaged infrastructure shoots, the OS is not managed by the shoot, do not default
	// Machine.Image.Version from the CloudProfile.
	if helper.IsShootSelfHosted(c.shoot.Spec.Provider.Workers) && !helper.HasManagedInfrastructure(c.shoot) {
		return worker.Machine.Image, nil
	}

	machineType := v1beta1helper.FindMachineTypeByName(c.cloudProfileSpec.MachineTypes, worker.Machine.Type)

	oldWorker := helper.FindWorkerByName(oldWorkers, worker.Name)
	if oldWorker != nil && oldWorker.Machine.Image != nil {
		// worker is already existing -> keep the machine image if name/version is unspecified
		if worker.Machine.Image == nil {
			// machine image completely unspecified in new worker -> keep the old one
			return oldWorker.Machine.Image, nil
		}

		if oldWorker.Machine.Image.Name == worker.Machine.Image.Name {
			// image name was not changed
			if len(worker.Machine.Image.Version) == 0 || worker.Machine.Image.Version == oldWorker.Machine.Image.Version {
				// if the version from the new worker is not specified, or it is equal to the old worker image version -> keep the old one
				image := oldWorker.Machine.Image.DeepCopy()
				// ensure provider config is updated
				image.ProviderConfig = worker.Machine.Image.ProviderConfig
				return image, nil
			}
		}
	}

	return getDefaultMachineImage(c.cloudProfileSpec.MachineImages, worker.Machine.Image, worker.Machine.Architecture, machineType, c.cloudProfileSpec.MachineCapabilities, helper.IsUpdateStrategyInPlace(worker.UpdateStrategy), fldPath)
}

// getDefaultMachineImage determines the default machine image version for a shoot.
// It selects the latest non-preview version from the first machine image in the CloudProfile
// that supports the desired architecture and capabilities of the machine type.
func getDefaultMachineImage(
	machineImages []gardencorev1beta1.MachineImage,
	image *core.ShootMachineImage,
	arch *string,
	machineType *gardencorev1beta1.MachineType,
	capabilityDefinitions []gardencorev1beta1.CapabilityDefinition,
	isUpdateStrategyInPlace bool,
	fldPath *field.Path,
) (*core.ShootMachineImage, *field.Error) {
	var imageReference string
	if image != nil {
		imageReference = fmt.Sprintf("%s@%s", image.Name, image.Version)
	}

	if len(machineImages) == 0 {
		return nil, field.Invalid(fldPath, imageReference, "the cloud profile does not contain any machine image - cannot create shoot cluster")
	}

	var defaultImage *gardencorev1beta1.MachineImage

	if image != nil && len(image.Name) != 0 {
		for _, mi := range machineImages {
			machineImage := mi
			if machineImage.Name == image.Name {
				defaultImage = &machineImage
				break
			}
		}

		if defaultImage == nil {
			return nil, field.Invalid(fldPath, image.Name, "image is not supported")
		}

		// check for an exact image version match. In that case, do no apply version defaulting.
		if slices.ContainsFunc(defaultImage.Versions, func(version gardencorev1beta1.MachineImageVersion) bool {
			return version.Version == image.Version
		}) {
			return image, nil
		}
	} else {
		// select the first image which supports the required architecture type
		for _, mi := range machineImages {
			machineImage := mi
			for _, version := range machineImage.Versions {
				if !v1beta1helper.VersionIsActive(version.ExpirableVersion) {
					continue
				}
				if v1beta1helper.ArchitectureSupportedByImageVersion(version, *arch, capabilityDefinitions) {
					defaultImage = &machineImage
					break
				}
				// skip capabilities check if machineType was not found in the cloud profile
				if machineType != nil && v1beta1helper.AreCapabilitiesSupportedByImageFlavors(machineType.Capabilities, version.CapabilityFlavors, capabilityDefinitions) {
					defaultImage = &machineImage
					break
				}
			}
			if defaultImage != nil {
				break
			}
		}
		if defaultImage == nil {
			return nil, field.Invalid(fldPath, imageReference, fmt.Sprintf("no valid machine image found that supports architecture `%s`", *arch))
		}
	}

	var (
		machineImageVersionMajor *uint64
		machineImageVersionMinor *uint64
	)

	if image != nil {
		var err error
		versionParts := strings.Split(strings.TrimPrefix(image.Version, "v"), ".")
		if len(versionParts) == 3 {
			return image, nil
		}
		if len(versionParts) == 2 && len(versionParts[1]) > 0 {
			if machineImageVersionMinor, err = parseSemanticVersionPart(versionParts[1]); err != nil {
				return nil, field.Invalid(fldPath, image.Version, err.Error())
			}
		}
		if len(versionParts) >= 1 && len(versionParts[0]) > 0 {
			if machineImageVersionMajor, err = parseSemanticVersionPart(versionParts[0]); err != nil {
				return nil, field.Invalid(fldPath, image.Version, err.Error())
			}
		}
	}

	var validVersions []core.MachineImageVersion

	for _, version := range defaultImage.Versions {
		if !v1beta1helper.VersionIsActive(version.ExpirableVersion) {
			continue
		}

		if !v1beta1helper.ArchitectureSupportedByImageVersion(version, *arch, capabilityDefinitions) {
			continue
		}

		// skip capabilities check if machineType was not found in the cloud profile
		if machineType != nil && !v1beta1helper.AreCapabilitiesSupportedByImageFlavors(machineType.Capabilities, version.CapabilityFlavors, capabilityDefinitions) {
			continue
		}

		// if InPlace update is true, only consider versions that support in-place updates
		if isUpdateStrategyInPlace && (version.InPlaceUpdates == nil || !version.InPlaceUpdates.Supported) {
			continue
		}

		// CloudProfile cannot contain invalid semVer machine image version
		parsedVersion := semver.MustParse(version.Version)
		if machineImageVersionMajor != nil && parsedVersion.Major() != *machineImageVersionMajor ||
			machineImageVersionMinor != nil && parsedVersion.Minor() != *machineImageVersionMinor {
			continue
		}

		var coreVersion core.MachineImageVersion
		if err := api.Scheme.Convert(&version, &coreVersion, nil); err != nil {
			return nil, field.InternalError(fldPath, fmt.Errorf("failed to convert machine image from cloud profile: %s", err.Error()))
		}
		validVersions = append(validVersions, coreVersion)
	}

	latestMachineImageVersion, err := helper.DetermineLatestMachineImageVersion(validVersions, true)
	if err != nil {
		return nil, field.Invalid(fldPath, imageReference, fmt.Sprintf("failed to determine latest machine image from cloud profile: %s", err.Error()))
	}
	var providerConfig *runtime.RawExtension
	if image != nil {
		providerConfig = image.ProviderConfig
	}
	return &core.ShootMachineImage{Name: defaultImage.Name, ProviderConfig: providerConfig, Version: latestMachineImageVersion.Version}, nil
}

func parseSemanticVersionPart(part string) (*uint64, error) {
	v, err := strconv.ParseUint(part, 10, 0)
	if err != nil {
		return nil, fmt.Errorf("%s must be a semantic version: %w", part, err)
	}
	return new(v), nil
}

// resolveExtensionComponentVersions resolves each pinned, partial extension component version to the
// highest matching supported version offered by the component's ExtensionProfile, and persists it on
// the shoot spec. A pin that is already a concrete offered version is left unchanged; a pin for an
// extension type without a matching profile, or without a resolvable version, is reported as an error.
func (m *MutateShoot) resolveExtensionComponentVersions(shoot *core.Shoot) field.ErrorList {
	allErrs := field.ErrorList{}
	extensionsPath := field.NewPath("spec", "extensions")

	for i := range shoot.Spec.Extensions {
		extension := &shoot.Spec.Extensions[i]

		// The profile only depends on the extension type, so it is fetched once per extension that pins
		// at least one component version (and not at all for extensions without any pinned component).
		if !helper.ExtensionPinsAnyComponentVersion(*extension) {
			continue
		}

		typePath := extensionsPath.Index(i).Child("type")
		profile, err := m.extensionProfileLister.Get(extension.Type)
		if err != nil {
			if apierrors.IsNotFound(err) {
				allErrs = append(allErrs, field.Invalid(typePath, extension.Type, fmt.Sprintf("no ExtensionProfile found for extension type %q", extension.Type)))
			} else {
				allErrs = append(allErrs, field.InternalError(typePath, fmt.Errorf("could not get ExtensionProfile %q: %w", extension.Type, err)))
			}
			continue
		}

		for j := range extension.Components {
			component := &extension.Components[j]
			// A nil version means the component is not pinned; validation already rejects an empty string.
			if component.Version == nil {
				continue
			}

			versionPath := extensionsPath.Index(i).Child("components").Index(j).Child("version")

			resolved, err := resolveComponentVersion(profile, component.Name, *component.Version)
			if err != nil {
				allErrs = append(allErrs, field.Invalid(versionPath, *component.Version, err.Error()))
				continue
			}
			component.Version = &resolved
		}
	}

	return allErrs
}

// defaultSSHAccess defaults .spec.provider.workersSettings.sshAccess.enabled when it is not set. It must be called after
// the Kubernetes version has been defaulted. Starting with Kubernetes 1.38, SSH access to the worker nodes is disabled
// by default. Self-hosted Shoots with managed infrastructure are excluded because `gardenadm bootstrap` requires SSH
// access to the control plane machines.
func (c *mutationContext) defaultSSHAccess() {
	if helper.IsWorkerless(c.shoot) || c.shoot.DeletionTimestamp != nil {
		return
	}

	if c.shoot.Spec.Provider.WorkersSettings == nil {
		c.shoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{}
	}

	if c.shoot.Spec.Provider.WorkersSettings.SSHAccess != nil {
		return
	}

	// TODO(ialidzhikov): Drop the Kubernetes version check and move this defaulting back to SetDefaults_Shoot after
	// support for Kubernetes v1.37 is dropped.
	enabled := versionutils.ConstraintK8sLess138.CheckVersion(c.shoot.Spec.Kubernetes.Version) ||
		(helper.IsShootSelfHosted(c.shoot.Spec.Provider.Workers) && helper.HasManagedInfrastructure(c.shoot))
	c.shoot.Spec.Provider.WorkersSettings.SSHAccess = &core.SSHAccess{Enabled: enabled}
}

// resolveComponentVersion returns the highest supported version of the given component in the profile
// that matches the requested version. A concrete version that is offered is returned as-is; otherwise the
// requested value is interpreted as a semver constraint (e.g. "3.1", "3.1.x", "~3.1", "^3") and resolved to
// the highest supported offered version satisfying it.
func resolveComponentVersion(profile *gardencorev1beta1.ExtensionProfile, componentName, requested string) (string, error) {
	var versions []gardencorev1beta1.ExtensionVersion
	componentFound := false
	for _, component := range profile.Spec.Components {
		if component.Name == componentName {
			versions = component.Versions
			componentFound = true
			break
		}
	}
	if !componentFound {
		return "", fmt.Errorf("ExtensionProfile %q does not offer a component %q", profile.Name, componentName)
	}

	// Exact match that is offered: keep it (classification is checked by the ExtensionProfileValidator).
	for _, version := range versions {
		if version.Version == requested {
			return requested, nil
		}
	}

	// Otherwise interpret the request as a semver constraint. A bare "3.1" means ">=3.1.0 <3.2.0", so it
	// matches 3.1.x but not 3.10.x; "3.1.x", "~3.1" and "^3" are supported too. An unparsable value is
	// rejected with a clear error rather than silently matching nothing.
	constraint, err := semver.NewConstraint(requested)
	if err != nil {
		return "", fmt.Errorf("version %q of component %q is neither an offered version nor a valid version constraint: %w", requested, componentName, err)
	}

	// Only supported versions are resolution targets: preview is explicit-pin-only (never auto-selected),
	// and deprecated/expired versions must not be introduced by a fresh resolution. An exact pin of a
	// non-supported version is still honoured by the exact-match branch above.
	var (
		best    *semver.Version
		bestRaw string
	)
	for _, version := range versions {
		parsed, err := semver.NewVersion(version.Version)
		if err != nil || !constraint.Check(parsed) {
			continue
		}
		if v1beta1helper.CurrentLifecycleClassification(gardencorev1beta1.ExpirableVersion{Lifecycle: version.Lifecycle}) != gardencorev1beta1.ClassificationSupported {
			continue
		}
		if best == nil || parsed.GreaterThan(best) {
			best = parsed
			bestRaw = version.Version
		}
	}

	if best == nil {
		return "", fmt.Errorf("no supported version of component %q matches %q", componentName, requested)
	}
	return bestRaw, nil
}

func (c *mutationContext) addMetadataAnnotations(a admission.Attributes) {
	if a.GetOperation() == admission.Create {
		addInfrastructureDeploymentTask(c.shoot)
		addDNSRecordDeploymentTasks(c.shoot)
		return
	}

	var (
		oldIsHibernated = c.oldShoot.Spec.Hibernation != nil && c.oldShoot.Spec.Hibernation.Enabled != nil && *c.oldShoot.Spec.Hibernation.Enabled
		newIsHibernated = c.shoot.Spec.Hibernation != nil && c.shoot.Spec.Hibernation.Enabled != nil && *c.shoot.Spec.Hibernation.Enabled
	)

	if !newIsHibernated && oldIsHibernated {
		addInfrastructureDeploymentTask(c.shoot)
		addDNSRecordDeploymentTasks(c.shoot)
	}

	if !reflect.DeepEqual(c.oldShoot.Spec.Provider.InfrastructureConfig, c.shoot.Spec.Provider.InfrastructureConfig) ||
		c.oldShoot.Spec.Networking != nil && c.oldShoot.Spec.Networking.IPFamilies != nil && len(c.oldShoot.Spec.Networking.IPFamilies) < len(c.shoot.Spec.Networking.IPFamilies) {
		addInfrastructureDeploymentTask(c.shoot)
	}

	// Toggling SSH access to the worker nodes requires an infrastructure reconciliation so that the
	// SSH public key is added to / removed from the provider. ShootEnablesSSHAccess is nil-safe.
	if helper.ShootEnablesSSHAccess(c.oldShoot) != helper.ShootEnablesSSHAccess(c.shoot) {
		addInfrastructureDeploymentTask(c.shoot)
	}

	if !reflect.DeepEqual(c.oldShoot.Spec.DNS, c.shoot.Spec.DNS) {
		addDNSRecordDeploymentTasks(c.shoot)
	}

	if sets.New(
		v1beta1constants.ShootOperationRotateSSHKeypair,
		v1beta1constants.OperationRotateSSHKeypairStart,
		v1beta1constants.OperationRotateCredentialsStart,
		v1beta1constants.OperationRotateCredentialsStartWithoutWorkersRollout,
	).HasAny(v1beta1helper.GetShootGardenerOperations(c.shoot.Annotations)...) {
		addInfrastructureDeploymentTask(c.shoot)
	}

	if c.shoot.Spec.Maintenance != nil &&
		ptr.Deref(c.shoot.Spec.Maintenance.ConfineSpecUpdateRollout, false) &&
		!apiequality.Semantic.DeepEqual(c.oldShoot.Spec, c.shoot.Spec) &&
		c.shoot.Status.LastOperation != nil &&
		c.shoot.Status.LastOperation.State == core.LastOperationStateFailed {
		metav1.SetMetaDataAnnotation(&c.shoot.ObjectMeta, v1beta1constants.FailedShootNeedsRetryOperation, "true")
	}
}

func addInfrastructureDeploymentTask(shoot *core.Shoot) {
	if helper.IsShootSelfHosted(shoot.Spec.Provider.Workers) && !helper.HasManagedInfrastructure(shoot) {
		return
	}

	addDeploymentTasks(shoot, v1beta1constants.ShootTaskDeployInfrastructure)
}

func addDNSRecordDeploymentTasks(shoot *core.Shoot) {
	if helper.IsShootSelfHosted(shoot.Spec.Provider.Workers) {
		return
	}

	addDeploymentTasks(shoot,
		v1beta1constants.ShootTaskDeployDNSRecordInternal,
		v1beta1constants.ShootTaskDeployDNSRecordExternal,
	)
}

func addDeploymentTasks(shoot *core.Shoot, tasks ...string) {
	if shoot.Annotations == nil {
		shoot.Annotations = make(map[string]string)
	}
	controllerutils.AddTasks(shoot.Annotations, tasks...)
}
