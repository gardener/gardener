// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package botanist_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing/fstest"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/afero"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	securityv1alpha1 "github.com/gardener/gardener/pkg/apis/security/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/gardenadm"
	. "github.com/gardener/gardener/pkg/gardenadm/botanist"
	"github.com/gardener/gardener/pkg/gardenlet/operation"
	botanistpkg "github.com/gardener/gardener/pkg/gardenlet/operation/botanist"
	shootpkg "github.com/gardener/gardener/pkg/gardenlet/operation/shoot"
	"github.com/gardener/gardener/pkg/utils/test"
)

var _ = Describe("GardenadmBotanist", func() {
	const configDir = "manifests"

	var (
		ctx = context.Background()
		log = logr.Discard()

		fsys fstest.MapFS
	)

	BeforeEach(func() {
		fsys = fstest.MapFS{}
		createManifests(fsys, configDir)

		DeferCleanup(test.WithVars(
			&DirFS, func(dir string) fs.FS {
				sub, err := fs.Sub(fsys, dir)
				Expect(err).ToNot(HaveOccurred())
				return sub
			},
			&NewFs, afero.NewMemMapFs,
		))
	})

	readResources := func() gardenadm.Resources {
		resources, err := gardenadm.ReadManifests(log, DirFS(configDir))
		Expect(err).NotTo(HaveOccurred())
		return resources
	}

	Describe("#NewGardenadmBotanistFromManifests", func() {
		It("should fail if the directory does not exist", func() {
			_, err := NewGardenadmBotanistFromManifests(ctx, log, nil, "does/not/exist", true)
			Expect(err).To(MatchError(ContainSubstring("failed reading Kubernetes resources")))
		})

		It("should run the admission chain and propagate its rejection", func() {
			// The CloudProfile fixture does not contain the Shoot's Kubernetes version, so the admission chain rejects it.
			_, err := NewGardenadmBotanistFromManifests(ctx, log, nil, configDir, true)
			Expect(err).To(MatchError(ContainSubstring("admission chain rejected the configuration")))
		})
	})

	Describe("#NewGardenadmBotanistFromResources", func() {
		It("should fail if the directory does not exist", func() {
			Expect(gardenadm.ReadManifests(log, DirFS("does/not/exist"))).Error().To(MatchError(fs.ErrNotExist))
		})

		When("running the control plane (acting on the self-hosted shoot cluster)", func() {
			Context("with unmanaged infrastructure", func() {
				It("should create a new Self-Hosted Botanist", func() {
					b, err := NewGardenadmBotanistFromResources(ctx, log, nil, readResources(), true)
					Expect(err).NotTo(HaveOccurred())

					Expect(b.Shoot.CloudProfile.Name).To(Equal("stackit"))
					Expect(b.Shoot.GetInfo().Name).To(Equal("gardenadm"))
					Expect(b.Garden.Project.Name).To(Equal("gardenadm"))
					Expect(b.Extensions).To(ConsistOf(
						HaveField("ControllerRegistration.Name", "provider-stackit"),
						HaveField("ControllerRegistration.Name", "networking-cilium"),
					))
					Expect(b.Seed).To(BeNil())
				})

				It("should set the LastOperation to Restore when a bootstrap ShootState exists", func() {
					fsys[configDir+"/bootstrap-shootstate.yaml"] = &fstest.MapFile{Data: []byte(`apiVersion: core.gardener.cloud/v1beta1
kind: ShootState
metadata:
  name: gardenadm
`)}

					b, err := NewGardenadmBotanistFromResources(ctx, log, nil, readResources(), true)
					Expect(err).NotTo(HaveOccurred())

					Expect(b.Shoot.GetInfo().Status.LastOperation).NotTo(BeNil())
					Expect(b.Shoot.GetInfo().Status.LastOperation.Type).To(Equal(gardencorev1beta1.LastOperationTypeRestore))
					Expect(b.Shoot.IsRestorePhase()).To(BeTrue())
				})
			})

			Context("with managed infrastructure", func() {
				BeforeEach(func() {
					shootFile := fsys[configDir+"/shoot.yaml"]
					shootFile.Data = append(shootFile.Data, []byte("\n  credentialsBindingName: provider-account\n")...)

					fsys[configDir+"/shootstate.yaml"] = &fstest.MapFile{Data: []byte(`apiVersion: core.gardener.cloud/v1beta1
kind: ShootState
metadata:
  name: gardenadm
`)}
				})

				It("should not fail if the ShootState is missing (validated separately by ValidateShootStateForInit)", func() {
					delete(fsys, configDir+"/shootstate.yaml")
					b, err := NewGardenadmBotanistFromResources(ctx, log, nil, readResources(), true)
					Expect(err).NotTo(HaveOccurred())
					Expect(b.Shoot.GetInfo().Status.LastOperation).To(BeNil())
				})

				It("should set the LastOperation to Restore and fetch the ShootState", func() {
					b, err := NewGardenadmBotanistFromResources(ctx, log, nil, readResources(), true)
					Expect(err).NotTo(HaveOccurred())

					Expect(b.Shoot.GetInfo().Status.LastOperation.Type).To(Equal(gardencorev1beta1.LastOperationTypeRestore))
					Expect(b.Shoot.GetShootState().Name).To(Equal("gardenadm"))
					Expect(b.Shoot.IsRestorePhase()).To(BeTrue())
				})
			})

			It("should use kube-system as the control plane namespace", func() {
				b, err := NewGardenadmBotanistFromResources(ctx, log, nil, readResources(), true)
				Expect(err).NotTo(HaveOccurred())
				Expect(b.Shoot.ControlPlaneNamespace).To(Equal("kube-system"))
			})

			When("the Shoot does not have status UID set", func() {
				It("should generate a UID for the shoot and write it to the host", func() {
					fs := afero.NewMemMapFs()
					DeferCleanup(test.WithVar(&NewFs, func() afero.Fs { return fs }))

					By("Generate new shoot UID and write it to the host")
					b, err := NewGardenadmBotanistFromResources(ctx, log, nil, readResources(), true)
					Expect(err).NotTo(HaveOccurred())

					uid := b.Shoot.GetInfo().Status.UID
					Expect(uid).NotTo(BeEmpty())

					path := filepath.Join(string(filepath.Separator), "var", "lib", "gardenadm", "shoot-uid")
					content, err := b.FS.ReadFile(path)
					Expect(err).NotTo(HaveOccurred())

					Expect(string(content)).To(Equal(string(uid)))

					By("Do not regenerate shoot UID when file is present on host")
					b, err = NewGardenadmBotanistFromResources(ctx, log, nil, readResources(), true)
					Expect(err).NotTo(HaveOccurred())

					Expect(b.Shoot.GetInfo().Status.UID).To(Equal(uid))
					content, err = b.FS.ReadFile(path)
					Expect(err).NotTo(HaveOccurred())
					Expect(string(content)).To(Equal(string(uid)))
				})
			})

			When("the Shoot has status UID set", func() {
				It("should not overwrite the already set UID", func() {
					const uid = "some-uid"
					shootFile := fsys[configDir+"/shoot.yaml"]
					shootFile.Data = append(shootFile.Data, []byte(`status:
  uid: `+uid+`
`)...)

					fs := afero.NewMemMapFs()
					DeferCleanup(test.WithVar(&NewFs, func() afero.Fs { return fs }))

					By("Ensure the shoot UID is preserved")
					b, err := NewGardenadmBotanistFromResources(ctx, log, nil, readResources(), true)
					Expect(err).NotTo(HaveOccurred())

					Expect(string(b.Shoot.GetInfo().Status.UID)).To(Equal(uid))

					path := filepath.Join(string(filepath.Separator), "var", "lib", "gardenadm", "shoot-uid")
					Expect(b.FS.ReadFile(path)).Error().To(MatchError(os.IsNotExist, "IsNotExist"))
				})
			})
		})

		When("not running the control plane (acting on the bootstrap cluster)", func() {
			It("should create a new Self-Hosted Botanist", func() {
				b, err := NewGardenadmBotanistFromResources(ctx, log, nil, readResources(), false)
				Expect(err).NotTo(HaveOccurred())

				Expect(b.Shoot.CloudProfile.Name).To(Equal("stackit"))
				Expect(b.Shoot.GetInfo().Name).To(Equal("gardenadm"))
				Expect(b.Garden.Project.Name).To(Equal("gardenadm"))
				Expect(b.Extensions).To(ConsistOf(
					HaveField("ControllerRegistration.Name", "provider-stackit"),
				))
				Expect(b.Seed).To(BeNil())
			})

			It("should use the technical ID as the control plane namespace", func() {
				b, err := NewGardenadmBotanistFromResources(ctx, log, nil, readResources(), false)
				Expect(err).NotTo(HaveOccurred())
				Expect(b.Shoot.ControlPlaneNamespace).To(Equal("shoot--gardenadm--gardenadm"))
			})

			It("should generate a UID for the shoot but not write it to the host", func() {
				fs := afero.NewMemMapFs()
				DeferCleanup(test.WithVar(&NewFs, func() afero.Fs { return fs }))

				b, err := NewGardenadmBotanistFromResources(ctx, log, nil, readResources(), false)
				Expect(err).NotTo(HaveOccurred())

				uid := b.Shoot.GetInfo().Status.UID
				Expect(uid).NotTo(BeEmpty())

				path := filepath.Join(string(filepath.Separator), "var", "lib", "gardenadm", "shoot-uid")
				Expect(b.FS.ReadFile(path)).Error().To(MatchError(os.IsNotExist, "IsNotExist"))
			})
		})

		It("should create the secrets with the fake garden client", func() {
			b, err := NewGardenadmBotanistFromResources(ctx, log, nil, readResources(), false)
			Expect(err).NotTo(HaveOccurred())

			Expect(b.GardenClient.Get(ctx, client.ObjectKey{Name: "secret1"}, &corev1.Secret{})).To(Succeed())
			Expect(b.GardenClient.Get(ctx, client.ObjectKey{Name: "secret2"}, &corev1.Secret{})).To(Succeed())
			Expect(b.GardenClient.Get(ctx, client.ObjectKey{Name: "secret-dns"}, &corev1.Secret{})).To(Succeed())
		})

		It("should create the secret binding and credentials binding", func() {
			b, err := NewGardenadmBotanistFromResources(ctx, log, nil, readResources(), true)
			Expect(err).NotTo(HaveOccurred())

			Expect(b.GardenClient.Get(ctx, client.ObjectKey{Name: "provider-account"}, &corev1.Secret{})).To(Succeed())
			Expect(b.GardenClient.Get(ctx, client.ObjectKey{Name: "provider-account"}, &gardencorev1beta1.SecretBinding{})).To(Succeed())
			Expect(b.GardenClient.Get(ctx, client.ObjectKey{Name: "provider-account"}, &securityv1alpha1.CredentialsBinding{})).To(Succeed())
		})

		Context("BackupBucket and BackupEntry", func() {
			BeforeEach(func() {
				fsys[configDir+"/backupbucket-uid.yaml"] = &fstest.MapFile{Data: []byte(`apiVersion: core.gardener.cloud/v1beta1
kind: BackupBucket
metadata:
  name: some-uid
  annotations:
    custom: annotation
    gardener.cloud/operation: migrate
    gardener.cloud/timestamp: "2025-01-01T00:00:00Z"
spec:
  seedName: some-seed
  provider:
    type: local
    region: eu
  providerConfig:
    custom: config
  credentialsRef:
    apiVersion: v1
    kind: Secret
    name: backup-creds
    namespace: garden
status:
  observedGeneration: 5
  lastOperation:
    type: Reconcile
    state: Succeeded
    progress: 100
    description: done
    lastUpdateTime: "2025-01-01T00:00:00Z"
`)}
				fsys[configDir+"/backupentry-name.yaml"] = &fstest.MapFile{Data: []byte(`apiVersion: core.gardener.cloud/v1beta1
kind: BackupEntry
metadata:
  name: kube-system--some-uid
  namespace: garden-gardenadm
  annotations:
    custom: annotation
    gardener.cloud/operation: migrate
    gardener.cloud/timestamp: "2025-01-01T00:00:00Z"
spec:
  bucketName: some-uid
  seedName: some-seed
status:
  seedName: some-seed
  observedGeneration: 5
`)}
			})

			It("should not create them if the manifests were not provided", func() {
				delete(fsys, configDir+"/backupbucket-uid.yaml")
				delete(fsys, configDir+"/backupentry-name.yaml")

				b, err := NewGardenadmBotanistFromResources(ctx, log, nil, readResources(), true)
				Expect(err).NotTo(HaveOccurred())

				bucketList := &gardencorev1beta1.BackupBucketList{}
				Expect(b.GardenClient.List(ctx, bucketList)).To(Succeed())
				Expect(bucketList.Items).To(BeEmpty())
				entryList := &gardencorev1beta1.BackupEntryList{}
				Expect(b.GardenClient.List(ctx, entryList)).To(Succeed())
				Expect(entryList.Items).To(BeEmpty())
			})

			It("should create the provided objects as is, except for status, seed name, operation annotations, and owner references", func() {
				b, err := NewGardenadmBotanistFromResources(ctx, log, nil, readResources(), true)
				Expect(err).NotTo(HaveOccurred())

				backupBucket := &gardencorev1beta1.BackupBucket{}
				Expect(b.GardenClient.Get(ctx, client.ObjectKey{Name: "some-uid"}, backupBucket)).To(Succeed())
				Expect(backupBucket.Annotations).To(Equal(map[string]string{"custom": "annotation"}))
				Expect(backupBucket.Spec.Provider).To(Equal(gardencorev1beta1.BackupBucketProvider{Type: "local", Region: "eu"}))
				Expect(backupBucket.Spec.ProviderConfig).NotTo(BeNil())
				Expect(backupBucket.Spec.ProviderConfig.Raw).To(MatchJSON(`{"custom":"config"}`))
				Expect(backupBucket.Spec.CredentialsRef).To(Equal(&corev1.ObjectReference{APIVersion: "v1", Kind: "Secret", Name: "backup-creds", Namespace: "garden"}))
				Expect(backupBucket.Spec.SeedName).To(BeNil())
				Expect(backupBucket.Status).To(Equal(gardencorev1beta1.BackupBucketStatus{}))

				backupEntry := &gardencorev1beta1.BackupEntry{}
				Expect(b.GardenClient.Get(ctx, client.ObjectKey{Name: "kube-system--some-uid", Namespace: "garden-gardenadm"}, backupEntry)).To(Succeed())
				Expect(backupEntry.Annotations).To(Equal(map[string]string{"custom": "annotation"}))
				Expect(backupEntry.Spec.BucketName).To(Equal("some-uid"))
				Expect(backupEntry.Spec.SeedName).To(BeNil())
				Expect(backupEntry.Status).To(Equal(gardencorev1beta1.BackupEntryStatus{}))
				Expect(backupEntry.OwnerReferences).To(ConsistOf(HaveField("Kind", "Shoot")))
				Expect(backupEntry.OwnerReferences[0].Name).To(Equal(b.Shoot.GetInfo().Name))
				Expect(backupEntry.OwnerReferences[0].APIVersion).To(Equal(gardencorev1beta1.SchemeGroupVersion.String()))
				Expect(backupEntry.OwnerReferences[0].Controller).To(Equal(new(true)))

				By("Verifying that the botanist's resources are not mutated")
				Expect(b.Resources.BackupBucket.Spec.SeedName).To(Equal(new("some-seed")))
				Expect(b.Resources.BackupBucket.Status.ObservedGeneration).To(Equal(int64(5)))
			})
		})

		It("should create the workload identity", func() {
			b, err := NewGardenadmBotanistFromResources(ctx, log, nil, readResources(), true)
			Expect(err).NotTo(HaveOccurred())

			Expect(b.GardenClient.Get(ctx, client.ObjectKey{Name: "local"}, &securityv1alpha1.WorkloadIdentity{})).To(Succeed())
		})
	})

	Describe("#ValidateBackupResourcesForRestore", func() {
		const (
			shootUID    = "some-uid"
			namespace   = "garden-gardenadm"
			backupEntry = "kube-system--some-uid"
		)

		var (
			b            *GardenadmBotanist
			gardenClient client.Client
		)

		BeforeEach(func() {
			gardenClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.GardenScheme).WithObjects(
				&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "backup-creds", Namespace: "garden"}},
			).Build()

			shoot := &gardencorev1beta1.Shoot{
				ObjectMeta: metav1.ObjectMeta{Name: "gardenadm", Namespace: namespace},
				Spec: gardencorev1beta1.ShootSpec{
					Provider: gardencorev1beta1.Provider{
						Workers: []gardencorev1beta1.Worker{{
							Name:         "control-plane",
							ControlPlane: &gardencorev1beta1.WorkerControlPlane{Backup: &gardencorev1beta1.Backup{Provider: "local"}},
						}},
					},
				},
				Status: gardencorev1beta1.ShootStatus{UID: shootUID},
			}

			s := &shootpkg.Shoot{BackupEntryName: backupEntry}
			s.SetInfo(shoot)

			b = &GardenadmBotanist{
				Botanist: &botanistpkg.Botanist{Operation: &operation.Operation{Shoot: s, GardenClient: gardenClient}},
				Resources: gardenadm.Resources{
					BackupBucket: &gardencorev1beta1.BackupBucket{
						ObjectMeta: metav1.ObjectMeta{Name: shootUID},
						Spec: gardencorev1beta1.BackupBucketSpec{
							Provider:       gardencorev1beta1.BackupBucketProvider{Type: "local"},
							CredentialsRef: &corev1.ObjectReference{APIVersion: "v1", Kind: "Secret", Name: "backup-creds", Namespace: "garden"},
						},
					},
					BackupEntry: &gardencorev1beta1.BackupEntry{
						ObjectMeta: metav1.ObjectMeta{Name: backupEntry, Namespace: namespace},
						Spec:       gardencorev1beta1.BackupEntrySpec{BucketName: shootUID},
					},
				},
			}
		})

		It("should succeed if both objects are present and consistent", func() {
			Expect(b.ValidateBackupResourcesForRestore(ctx)).To(Succeed())
		})

		It("should succeed without objects if the shoot has no backup configuration", func() {
			shoot := b.Shoot.GetInfo().DeepCopy()
			shoot.Spec.Provider.Workers[0].ControlPlane.Backup = nil
			b.Shoot.SetInfo(shoot)
			b.Resources.BackupBucket = nil
			b.Resources.BackupEntry = nil

			Expect(b.ValidateBackupResourcesForRestore(ctx)).To(Succeed())
		})

		It("should fail if the BackupBucket is missing", func() {
			b.Resources.BackupBucket = nil
			Expect(b.ValidateBackupResourcesForRestore(ctx)).To(MatchError(ContainSubstring("missing the exported")))
		})

		It("should fail if the BackupEntry is missing", func() {
			b.Resources.BackupEntry = nil
			Expect(b.ValidateBackupResourcesForRestore(ctx)).To(MatchError(ContainSubstring("missing the exported")))
		})

		It("should fail if the BackupBucket name does not match the shoot status UID", func() {
			b.Resources.BackupBucket.Name = "other"
			Expect(b.ValidateBackupResourcesForRestore(ctx)).To(MatchError(ContainSubstring("name of the imported BackupBucket")))
		})

		When("the backup configuration specifies a bucket name", func() {
			const bucketName = "relocated-bucket"

			BeforeEach(func() {
				shoot := b.Shoot.GetInfo().DeepCopy()
				shoot.Spec.Provider.Workers[0].ControlPlane.Backup.BucketName = new(bucketName)
				b.Shoot.SetInfo(shoot)
			})

			It("should succeed if the objects use the configured bucket name", func() {
				b.Resources.BackupBucket.Name = bucketName
				b.Resources.BackupEntry.Spec.BucketName = bucketName
				Expect(b.ValidateBackupResourcesForRestore(ctx)).To(Succeed())
			})

			It("should fail if the BackupBucket is named after the shoot status UID", func() {
				Expect(b.ValidateBackupResourcesForRestore(ctx)).To(MatchError(ContainSubstring(`name of the imported BackupBucket ("some-uid") does not match the name derived from the Shoot ("relocated-bucket")`)))
			})
		})

		It("should fail if the BackupBucket has no credentialsRef", func() {
			b.Resources.BackupBucket.Spec.CredentialsRef = nil
			Expect(b.ValidateBackupResourcesForRestore(ctx)).To(MatchError(ContainSubstring("has no spec.credentialsRef")))
		})

		It("should fail if the Secret referenced by the BackupBucket is missing in the config directory", func() {
			b.Resources.BackupBucket.Spec.CredentialsRef.Name = "other-creds"
			Expect(b.ValidateBackupResourcesForRestore(ctx)).To(MatchError(ContainSubstring(`the credentials Secret garden/other-creds referenced by the imported BackupBucket "some-uid" are missing in the config directory`)))
		})

		It("should succeed if the Secret referenced by the BackupBucket is present", func() {
			Expect(gardenClient.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "other-creds", Namespace: "garden"}})).To(Succeed())
			b.Resources.BackupBucket.Spec.CredentialsRef.Name = "other-creds"

			Expect(b.ValidateBackupResourcesForRestore(ctx)).To(Succeed())
		})

		It("should fail if the BackupBucket references an unsupported credentials kind", func() {
			b.Resources.BackupBucket.Spec.CredentialsRef = &corev1.ObjectReference{APIVersion: "v1", Kind: "ConfigMap", Name: "backup-creds", Namespace: "garden"}

			Expect(b.ValidateBackupResourcesForRestore(ctx)).To(MatchError(ContainSubstring("unsupported credentials reference")))
		})

		It("should fail if the BackupBucket provider type does not match the Shoot's backup configuration", func() {
			b.Resources.BackupBucket.Spec.Provider.Type = "other"
			Expect(b.ValidateBackupResourcesForRestore(ctx)).To(MatchError(ContainSubstring(`provider type of the imported BackupBucket ("other") does not match the provider of the Shoot's backup configuration ("local")`)))
		})

		It("should succeed if the BackupBucket region matches the Shoot region", func() {
			shoot := b.Shoot.GetInfo().DeepCopy()
			shoot.Spec.Region = "eu"
			b.Shoot.SetInfo(shoot)
			b.Resources.BackupBucket.Spec.Provider.Region = "eu"

			Expect(b.ValidateBackupResourcesForRestore(ctx)).To(Succeed())
		})

		It("should succeed if the BackupBucket region matches the region of the Shoot's backup configuration", func() {
			shoot := b.Shoot.GetInfo().DeepCopy()
			shoot.Spec.Region = "eu"
			shoot.Spec.Provider.Workers[0].ControlPlane.Backup.Region = new("us")
			b.Shoot.SetInfo(shoot)
			b.Resources.BackupBucket.Spec.Provider.Region = "us"

			Expect(b.ValidateBackupResourcesForRestore(ctx)).To(Succeed())
		})

		It("should fail if the BackupBucket region does not match the Shoot's backup configuration", func() {
			shoot := b.Shoot.GetInfo().DeepCopy()
			shoot.Spec.Region = "eu"
			b.Shoot.SetInfo(shoot)
			b.Resources.BackupBucket.Spec.Provider.Region = "us"

			Expect(b.ValidateBackupResourcesForRestore(ctx)).To(MatchError(ContainSubstring(`region of the imported BackupBucket ("us") does not match the region of the Shoot's backup configuration ("eu")`)))
		})

		It("should fail if the BackupEntry name does not match the shoot", func() {
			b.Resources.BackupEntry.Name = "other"
			Expect(b.ValidateBackupResourcesForRestore(ctx)).To(MatchError(ContainSubstring("name of the imported BackupEntry")))
		})

		It("should fail if the BackupEntry namespace does not match the shoot", func() {
			b.Resources.BackupEntry.Namespace = "other"
			Expect(b.ValidateBackupResourcesForRestore(ctx)).To(MatchError(ContainSubstring("namespace of the imported BackupEntry")))
		})

		It("should fail if the BackupEntry references a different bucket", func() {
			b.Resources.BackupEntry.Spec.BucketName = "other"
			Expect(b.ValidateBackupResourcesForRestore(ctx)).To(MatchError(ContainSubstring("bucket name of the imported BackupEntry")))
		})
	})

	Describe("#ValidateShootStateForInit", func() {
		var resources gardenadm.Resources

		BeforeEach(func() {
			resources = gardenadm.Resources{Shoot: &gardencorev1beta1.Shoot{}}
		})

		It("should succeed for unmanaged infrastructure without ShootState", func() {
			Expect(ValidateShootStateForInit(resources)).To(Succeed())
		})

		It("should succeed for managed infrastructure with ShootState", func() {
			resources.Shoot.Spec.CredentialsBindingName = new("provider-account")
			resources.ShootState = &gardencorev1beta1.ShootState{}
			Expect(ValidateShootStateForInit(resources)).To(Succeed())
		})

		It("should fail for managed infrastructure without ShootState", func() {
			resources.Shoot.Spec.CredentialsBindingName = new("provider-account")
			Expect(ValidateShootStateForInit(resources)).To(MatchError(ContainSubstring("ShootState is missing")))
		})
	})

	DescribeTable("#BastionSupported",
		func(providerType string, registrations []*gardencorev1beta1.ControllerRegistration, result bool) {
			Expect(BastionSupported(providerType, registrations)).To(Equal(result))
		},

		Entry("should return false for empty slice", "", []*gardencorev1beta1.ControllerRegistration{}, false),
		Entry("should return false if slice contains nil entry", "", []*gardencorev1beta1.ControllerRegistration{nil}, false),
		Entry("should return false if no entry supports bastion", "provider", []*gardencorev1beta1.ControllerRegistration{
			{
				Spec: gardencorev1beta1.ControllerRegistrationSpec{
					Resources: []gardencorev1beta1.ControllerResource{
						{
							Kind: "Worker",
							Type: "provider",
						},
					},
				},
			},
			{
				Spec: gardencorev1beta1.ControllerRegistrationSpec{
					Resources: []gardencorev1beta1.ControllerResource{
						{
							Kind: "DNSRecord",
							Type: "provider",
						},
						{
							Kind: "Infrastructure",
							Type: "provider",
						},
					},
				},
			},
		}, false),
		Entry("should return false if an entry supports bastion, but the provider type is incorrect", "provider", []*gardencorev1beta1.ControllerRegistration{
			{
				Spec: gardencorev1beta1.ControllerRegistrationSpec{
					Resources: []gardencorev1beta1.ControllerResource{
						{
							Kind: "Worker",
							Type: "provider",
						},
					},
				},
			},
			{
				Spec: gardencorev1beta1.ControllerRegistrationSpec{
					Resources: []gardencorev1beta1.ControllerResource{
						{
							Kind: "DNSRecord",
							Type: "provider",
						},
						{
							Kind: "Bastion",
							Type: "other-provider",
						},
					},
				},
			},
		}, false),
		Entry("should return true if an entry supports bastion", "provider", []*gardencorev1beta1.ControllerRegistration{
			{
				Spec: gardencorev1beta1.ControllerRegistrationSpec{
					Resources: []gardencorev1beta1.ControllerResource{
						{
							Kind: "Worker",
							Type: "provider",
						},
					},
				},
			},
			{
				Spec: gardencorev1beta1.ControllerRegistrationSpec{
					Resources: []gardencorev1beta1.ControllerResource{
						{
							Kind: "DNSRecord",
							Type: "provider",
						},
						{
							Kind: "Bastion",
							Type: "provider",
						},
					},
				},
			},
		}, true),
	)
})

func createManifests(fsys fstest.MapFS, dir string) {
	fsys[dir+"/cloudprofile.yaml"] = &fstest.MapFile{Data: []byte(`apiVersion: core.gardener.cloud/v1beta1
kind: CloudProfile
metadata:
  name: stackit
`)}

	fsys[dir+"/project.yaml"] = &fstest.MapFile{Data: []byte(`apiVersion: core.gardener.cloud/v1beta1
kind: Project
metadata:
  name: gardenadm
`)}

	fsys[dir+"/shoot.yaml"] = &fstest.MapFile{Data: []byte(`apiVersion: core.gardener.cloud/v1beta1
kind: Shoot
metadata:
  name: gardenadm
spec:
  kubernetes:
    version: "1.33"
  provider:
    type: stackit
    workers:
    - name: control-plane
      controlPlane: {}
  dns:
    domain: api.gardenadm.local.gardener.cloud
    providers:
    - type: local
      primary: true
      secretName: secret-dns
  networking:
    type: cilium
    nodes: 10.1.0.0/16
    pods: 10.3.0.0/16
    services: 10.4.0.0/16
`)}

	fsys[dir+"/extensions.yaml"] = &fstest.MapFile{Data: []byte(`---
apiVersion: core.gardener.cloud/v1beta1
kind: ControllerRegistration
metadata:
  name: provider-stackit
spec:
  resources:
  - kind: ControlPlane
    type: stackit
  - kind: Infrastructure
    type: stackit
  - kind: Worker
    type: stackit
  deployment:
    deploymentRefs:
    - name: provider-stackit
---
apiVersion: core.gardener.cloud/v1
kind: ControllerDeployment
metadata:
  name: provider-stackit
---
apiVersion: core.gardener.cloud/v1beta1
kind: ControllerRegistration
metadata:
  name: networking-cilium
spec:
  resources:
  - kind: Network
    type: cilium
  deployment:
    deploymentRefs:
    - name: networking-cilium
---
apiVersion: core.gardener.cloud/v1
kind: ControllerDeployment
metadata:
  name: networking-cilium
---
apiVersion: core.gardener.cloud/v1beta1
kind: ControllerRegistration
metadata:
  name: dns-local
spec:
  resources:
  - kind: DNSRecord
    type: local
  deployment:
    deploymentRefs:
    - name: dns-local
---
apiVersion: core.gardener.cloud/v1
kind: ControllerDeployment
metadata:
  name: dns-local
---
apiVersion: core.gardener.cloud/v1beta1
kind: ControllerRegistration
metadata:
  name: unused
spec:
  resources:
  - kind: Network
    type: unused
  deployment:
    deploymentRefs:
    - name: unused
---
apiVersion: core.gardener.cloud/v1
kind: ControllerDeployment
metadata:
  name: unused
`)}

	fsys[dir+"/secrets.yaml"] = &fstest.MapFile{Data: []byte(`---
apiVersion: v1
kind: Secret
metadata:
  name: secret1
---
apiVersion: v1
kind: Secret
metadata:
  name: secret2
---
apiVersion: v1
kind: Secret
metadata:
  name: secret-dns
---
apiVersion: v1
kind: Secret
metadata:
  name: provider-account
`)}

	fsys[dir+"/secretbinding.yaml"] = &fstest.MapFile{Data: []byte(`---
apiVersion: core.gardener.cloud/v1beta1
kind: SecretBinding
metadata:
  name: provider-account
provider:
  type: local
secretRef:
  name: provider-account
quotas: []
`)}

	fsys[dir+"/credentialsbinding.yaml"] = &fstest.MapFile{Data: []byte(`---
apiVersion: security.gardener.cloud/v1alpha1
kind: CredentialsBinding
metadata:
  name: provider-account
provider:
  type: local
credentialsRef:
  apiVersion: v1
  kind: Secret
  name: provider-account
quotas: []
`)}
	fsys[dir+"/workloadidentity.yaml"] = &fstest.MapFile{Data: []byte(`---
apiVersion: security.gardener.cloud/v1alpha1
kind: WorkloadIdentity
metadata:
  name: local
spec:
  audiences:
    - audience1
  targetSystem:
    providerConfig: config
    type: local
`)}
}
