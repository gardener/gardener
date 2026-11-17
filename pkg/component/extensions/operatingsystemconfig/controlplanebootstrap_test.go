// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package operatingsystemconfig_test

import (
	"context"
	"fmt"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/clock"
	"k8s.io/utils/clock/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	. "github.com/gardener/gardener/pkg/component/extensions/operatingsystemconfig"
	"github.com/gardener/gardener/pkg/component/extensions/operatingsystemconfig/nodeinit"
	"github.com/gardener/gardener/pkg/utils"
	secretsmanager "github.com/gardener/gardener/pkg/utils/secrets/manager"
	fakesecretsmanager "github.com/gardener/gardener/pkg/utils/secrets/manager/fake"
	"github.com/gardener/gardener/pkg/utils/test"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("controlPlaneBootstrap", func() {
	const (
		namespace    = "test-namespace"
		sshPublicKey = "ssh-rsa foobar"
	)

	var (
		ctx      context.Context
		c        client.Client
		sm       secretsmanager.Interface
		values   *ControlPlaneBootstrapValues
		worker   *gardencorev1beta1.Worker
		deployer Interface
		clk      *testing.FakePassiveClock
	)

	BeforeEach(func() {
		ctx = context.Background()
		c = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).Build()
		sm = fakesecretsmanager.New(c, namespace)
		clk = testing.NewFakePassiveClock(time.Now())

		DeferCleanup(test.WithVars(
			&TimeNow, clk.Now,
		))

		By("Create secrets managed outside of this function for which secretsmanager.Get() will be called")
		sshKeypairSecret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "ssh-keypair", Namespace: namespace},
			Data: map[string][]byte{
				"id_rsa.pub": []byte(sshPublicKey),
			},
		}
		Expect(c.Create(ctx, sshKeypairSecret)).To(Succeed())

		worker = &gardencorev1beta1.Worker{
			Name: "control-plane",
			Machine: gardencorev1beta1.Machine{
				Architecture: new(v1beta1constants.ArchitectureAMD64),
				Image: &gardencorev1beta1.ShootMachineImage{
					Name:    "type1",
					Version: new("12.34"),
					ProviderConfig: &runtime.RawExtension{
						Raw: []byte(`{"foo":"bar"}`),
					},
				},
			},
			ControlPlane: &gardencorev1beta1.WorkerControlPlane{},
		}

		values = &ControlPlaneBootstrapValues{
			Values: &Values{
				Namespace:         namespace,
				KubernetesVersion: semver.MustParse("1.34.0"),
			},
			Worker: worker,
		}
		deployer = NewControlPlaneBootstrap(logr.Discard(), c, sm, values, time.Millisecond, 250*time.Millisecond, 500*time.Millisecond)
	})

	Describe("#Deploy", func() {
		It("Should correctly deploy the OSC", func() {
			Expect(deployer.Deploy(ctx)).To(Succeed())
			actual := &extensionsv1alpha1.OperatingSystemConfig{}
			Expect(c.Get(ctx, client.ObjectKey{Name: oscName(worker), Namespace: namespace}, actual)).To(Succeed())

			Expect(actual.Annotations).To(And(
				HaveKeyWithValue(v1beta1constants.GardenerOperation, v1beta1constants.GardenerOperationReconcile),
				HaveKeyWithValue(v1beta1constants.GardenerTimestamp, TimeNow().UTC().Format(time.RFC3339Nano)),
			))

			Expect(actual.Spec.Purpose).To(Equal(extensionsv1alpha1.OperatingSystemConfigPurposeProvision))
			// The content of units/files is not tested here, because it is tested in the nodeinit package
			Expect(actual.Spec.Units).To(ConsistOf(
				HaveField("Name", "gardener-user.service"),
				HaveField("Name", "gardener-user.path"),
				HaveField("Name", "sshd-ensurer.service"),
				HaveField("Name", "restart-sshd.service"),
			))
			Expect(actual.Spec.Files).To(ConsistOf(
				HaveField("Path", "/var/lib/gardener-user/run.sh"),
				And(
					HaveField("Path", "/var/lib/gardener-user-authorized-keys"),
					HaveField("Content.Inline.Data", utils.EncodeBase64([]byte(sshPublicKey))),
				),
				HaveField("Path", "/var/lib/sshd-ensurer/run.sh"),
				And(
					HaveField("Path", nodeinit.GardenadmPathDownloadScript),
					HaveField("Permissions", new(int32(0755))),
					HaveField("Content.Inline.Encoding", "b64"),
					HaveField("Content.Inline.Data", Not(BeEmpty())),
				),
				And(
					HaveField("Path", "/var/lib/gardener-node-agent/machine-name"),
					HaveField("Content.Inline.Data", "<<MACHINE_NAME>>"),
					HaveField("Content.TransmitUnencoded", HaveValue(BeTrue())),
				),
				And(
					HaveField("Path", "/etc/ssh/ssh_host_rsa_key"),
					HaveField("Permissions", new(int32(0600))),
					HaveField("Content.Inline.Encoding", "b64"),
					HaveField("Content.Inline.Data", Not(BeEmpty())),
				),
			))

			Expect(actual.Spec.Type).To(Equal("type1"))
			Expect(actual.Spec.ProviderConfig).To(Equal(worker.Machine.Image.ProviderConfig))
		})
	})

	Describe("#Wait", func() {
		var osc *extensionsv1alpha1.OperatingSystemConfig

		BeforeEach(func() {
			Expect(deployer.Deploy(ctx)).To(Succeed())
			osc = &extensionsv1alpha1.OperatingSystemConfig{}
			Expect(c.Get(ctx, client.ObjectKey{Name: oscName(worker), Namespace: namespace}, osc)).To(Succeed())
		})

		It("Should wait for the OSC to be ready", func() {
			Expect(deployer.Wait(ctx)).To(MatchError(ContainSubstring("is not yet picked up by controller")))

			By("updating the OSC to fake a reconciliation")
			ccSecret := fakeOSCReconcile(ctx, clk, c, osc)

			Expect(deployer.Wait(ctx)).To(BeNotFoundError(), "expected deployer to check if the cloud-config secret exists")

			By("creating the cloud-config secret")
			Expect(c.Create(ctx, ccSecret)).To(Succeed())

			Expect(deployer.Wait(ctx)).To(Succeed())
		})
	})

	Describe("#WorkerPoolNameToOperatingSystemConfigsMap", func() {
		var (
			osc      *extensionsv1alpha1.OperatingSystemConfig
			ccSecret *corev1.Secret
		)

		BeforeEach(func() {
			Expect(deployer.Deploy(ctx)).To(Succeed())
			osc = &extensionsv1alpha1.OperatingSystemConfig{}
			Expect(c.Get(ctx, client.ObjectKey{Name: oscName(worker), Namespace: namespace}, osc)).To(Succeed())
			ccSecret = fakeOSCReconcile(ctx, clk, c, osc)
			Expect(c.Create(ctx, ccSecret)).To(Succeed())
			Expect(deployer.Wait(ctx)).To(Succeed())
		})

		It("should return the correct result from the Deploy and Wait operations", func() {
			Expect(deployer.WorkerPoolNameToOperatingSystemConfigsMap()).To(
				HaveKeyWithValue(worker.Name, HaveField("Init", And(
					HaveField("SecretName", new(ccSecret.Name)),
					HaveField("GardenerNodeAgentSecretName", "gardener-node-agent-control-plane-afd64c60da0e2d2d"),
				))),
			)
		})
	})
})

func oscName(worker *gardencorev1beta1.Worker) string {
	return fmt.Sprintf("gardenadm-%s", worker.Name)
}

func fakeOSCReconcile(ctx context.Context, clk clock.PassiveClock, c client.Client, osc *extensionsv1alpha1.OperatingSystemConfig) *corev1.Secret {
	GinkgoHelper()
	ccSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "cc-" + osc.Name,
			Namespace: osc.Namespace,
		},
	}
	patch := client.MergeFrom(osc.DeepCopy())
	delete(osc.Annotations, v1beta1constants.GardenerOperation)
	osc.Status.LastOperation = &gardencorev1beta1.LastOperation{
		State:          gardencorev1beta1.LastOperationStateSucceeded,
		LastUpdateTime: metav1.Time{Time: clk.Now().UTC().Add(time.Second)},
	}
	osc.Status.CloudConfig = &extensionsv1alpha1.CloudConfig{
		SecretRef: corev1.SecretReference{
			Name:      ccSecret.Name,
			Namespace: ccSecret.Namespace,
		},
	}
	Expect(c.Patch(ctx, osc, patch)).To(Succeed())
	return ccSecret
}
