// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package rotation

import (
	"context"
	"fmt"
	"io"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	"github.com/gardener/gardener/pkg/provider-local/controller/infrastructure"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	. "github.com/gardener/gardener/test/e2e/gardener"
)

// SSHKeypairVerifier verifies the ssh keypair rotation.
type SSHKeypairVerifier struct {
	*ShootContext

	oldKeypairData  map[string][]byte
	old2KeypairData map[string][]byte
	newKeypairData  map[string][]byte
}

// Before is called before the rotation is started.
func (v *SSHKeypairVerifier) Before(_ context.Context) {
	It("Verify current ssh-keypair secret is present", func(ctx SpecContext) {
		Eventually(ctx, func(g Gomega) {
			secret := &corev1.Secret{}
			g.Expect(v.GardenClient.Get(ctx, client.ObjectKey{Namespace: v.Shoot.Namespace, Name: gardenerutils.ComputeShootProjectResourceName(v.Shoot.Name, "ssh-keypair")}, secret)).To(Succeed())
			g.Expect(secret.Data).To(And(
				HaveKeyWithValue("id_rsa", Not(BeEmpty())),
				HaveKeyWithValue("id_rsa.pub", Not(BeEmpty())),
			))
			v.oldKeypairData = secret.Data
		}).Should(Succeed(), "current ssh-keypair secret should be present")
	}, SpecTimeout(time.Minute))

	It("Verify old ssh-keypair secret is gone", func(ctx SpecContext) {
		Eventually(ctx, func(g Gomega) {
			secret := &corev1.Secret{}
			err := v.GardenClient.Get(ctx, client.ObjectKey{Namespace: v.Shoot.Namespace, Name: gardenerutils.ComputeShootProjectResourceName(v.Shoot.Name, "ssh-keypair.old")}, secret)
			if apierrors.IsNotFound(err) {
				return
			}
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(secret.Data).To(And(
				HaveKeyWithValue("id_rsa", Not(Equal(v.oldKeypairData["id_rsa"]))),
				HaveKeyWithValue("id_rsa.pub", Not(Equal(v.oldKeypairData["id_rsa.pub"]))),
			))
			v.old2KeypairData = secret.Data
		}).Should(Succeed(), "old ssh-keypair secret should not be present or different from current")
	}, SpecTimeout(time.Minute))

	It("Verify that old SSH key(s) are accepted", func(ctx SpecContext) {
		Eventually(ctx, func(_ Gomega) {
			allAuthorizedKeys, err := v.readAuthorizedKeysFile(ctx)
			Expect(err).NotTo(HaveOccurred())

			for _, authorizedKeys := range allAuthorizedKeys {
				Expect(authorizedKeys).To(ContainSubstring(string(v.oldKeypairData["id_rsa.pub"])))
				if v.old2KeypairData != nil {
					Expect(authorizedKeys).To(ContainSubstring(string(v.old2KeypairData["id_rsa.pub"])))
				}
			}
		}).Should(Succeed())
	}, SpecTimeout(time.Minute))
}

// ExpectPreparingStatus is called while waiting for the Preparing status.
func (v *SSHKeypairVerifier) ExpectPreparingStatus(g Gomega) {
	g.Expect(v.Shoot.Status.Credentials.Rotation.SSHKeypair.Phase).To(PointTo(Equal(gardencorev1beta1.RotationPreparing)))
	g.Expect(time.Now().UTC().Sub(v.Shoot.Status.Credentials.Rotation.SSHKeypair.LastInitiationTime.Time.UTC())).To(BeNumerically("<=", time.Minute))
}

// ExpectPreparingWithoutWorkersRolloutStatus is called while waiting for the PreparingWithoutWorkersRollout status.
func (v *SSHKeypairVerifier) ExpectPreparingWithoutWorkersRolloutStatus(_ Gomega) {}

// ExpectWaitingForWorkersRolloutStatus is called while waiting for the WaitingForWorkersRollout status.
func (v *SSHKeypairVerifier) ExpectWaitingForWorkersRolloutStatus(_ Gomega) {}

// AfterPrepared is called when the Shoot is in Prepared status.
func (v *SSHKeypairVerifier) AfterPrepared(_ context.Context) {
	It("rotation should be prepared", func() {
		sshKeypairRotation := v.Shoot.Status.Credentials.Rotation.SSHKeypair
		Expect(sshKeypairRotation.Phase).To(PointTo(Equal(gardencorev1beta1.RotationPrepared)))
		Expect(sshKeypairRotation.LastInitiationFinishedTime.Time.UTC().After(sshKeypairRotation.LastInitiationTime.Time.UTC())).To(BeTrue())
	})

	secret := &corev1.Secret{}
	It("Verify new ssh-keypair secret", func(ctx SpecContext) {
		Eventually(ctx, func(g Gomega) {
			g.Expect(v.GardenClient.Get(ctx, client.ObjectKey{Namespace: v.Shoot.Namespace, Name: gardenerutils.ComputeShootProjectResourceName(v.Shoot.Name, "ssh-keypair")}, secret)).To(Succeed())
			g.Expect(secret.Data).To(And(
				HaveKeyWithValue("id_rsa", Not(Equal(v.oldKeypairData["id_rsa"]))),
				HaveKeyWithValue("id_rsa.pub", Not(Equal(v.oldKeypairData["id_rsa.pub"]))),
			))

			v.newKeypairData = secret.Data
			g.Expect(v.GardenClient.Get(ctx, client.ObjectKey{Namespace: v.Shoot.Namespace, Name: gardenerutils.ComputeShootProjectResourceName(v.Shoot.Name, "ssh-keypair.old")}, secret)).To(Succeed())
			g.Expect(secret.Data).To(Equal(v.oldKeypairData))
		}).Should(Succeed(), "ssh-keypair secret should have been rotated")
	}, SpecTimeout(time.Minute))

	It("Verify that new SSH keys are accepted", func(ctx SpecContext) {
		Eventually(ctx, func(_ Gomega) {
			allAuthorizedKeys, err := v.readAuthorizedKeysFile(ctx)
			Expect(err).NotTo(HaveOccurred())

			for _, authorizedKeys := range allAuthorizedKeys {
				Expect(authorizedKeys).To(ContainSubstring(string(v.newKeypairData["id_rsa.pub"])))
				Expect(authorizedKeys).To(ContainSubstring(string(v.oldKeypairData["id_rsa.pub"])))
				if v.old2KeypairData != nil {
					Expect(authorizedKeys).NotTo(ContainSubstring(string(v.old2KeypairData["id_rsa.pub"])))
				}
			}
		}).Should(Succeed())
	}, SpecTimeout(time.Minute))
}

// ExpectCompletingStatus is called while waiting for the Completing status.
func (v *SSHKeypairVerifier) ExpectCompletingStatus(g Gomega) {
	g.Expect(v.Shoot.Status.Credentials.Rotation.SSHKeypair.Phase).To(PointTo(Equal(gardencorev1beta1.RotationCompleting)))
}

// AfterCompleted is called when the Shoot is in Completed status.
func (v *SSHKeypairVerifier) AfterCompleted(_ context.Context) {
	It("Verify SSH rotation completed without generating another keypair", func(ctx SpecContext) {
		Expect(v.Shoot.Status.Credentials.Rotation.SSHKeypair.Phase).To(PointTo(Equal(gardencorev1beta1.RotationCompleted)))
		Eventually(ctx, func(g Gomega) {
			secret := &corev1.Secret{}
			g.Expect(v.GardenClient.Get(ctx, client.ObjectKey{Namespace: v.Shoot.Namespace, Name: gardenerutils.ComputeShootProjectResourceName(v.Shoot.Name, "ssh-keypair")}, secret)).To(Succeed())
			g.Expect(secret.Data).To(Equal(v.newKeypairData))
			g.Expect(apierrors.IsNotFound(v.GardenClient.Get(ctx, client.ObjectKey{Namespace: v.Shoot.Namespace, Name: gardenerutils.ComputeShootProjectResourceName(v.Shoot.Name, "ssh-keypair.old")}, secret))).To(BeTrue())

			allAuthorizedKeys, err := v.readAuthorizedKeysFile(ctx)
			g.Expect(err).NotTo(HaveOccurred())
			for _, authorizedKeys := range allAuthorizedKeys {
				g.Expect(authorizedKeys).To(ContainSubstring(string(v.newKeypairData["id_rsa.pub"])))
				g.Expect(authorizedKeys).NotTo(ContainSubstring(string(v.oldKeypairData["id_rsa.pub"])))
			}
		}).Should(Succeed())
	}, SpecTimeout(time.Minute))
}

// Since we can't (and do not want ;-)) trying to really SSH into the machine pods from our test environment, we can
// only check whether the `.ssh/authorized_keys` file on the worker nodes has the expected content.
func (v *SSHKeypairVerifier) readAuthorizedKeysFile(ctx context.Context) ([]string, error) {
	podList := &corev1.PodList{}
	if err := v.SeedClient.List(ctx, podList, client.InNamespace(infrastructure.NamespaceName(v.Shoot.Status.TechnicalID)), client.MatchingLabels{
		"app":              "machine",
		"machine-provider": "local",
	}); err != nil {
		return nil, err
	}

	if len(podList.Items) == 0 {
		return nil, fmt.Errorf("no machine pods found in namespace %s", v.Shoot.Status.TechnicalID)
	}

	var results []string
	for _, pod := range podList.Items {
		stdout, _, err := v.SeedClientSet.PodExecutor().Execute(
			ctx,
			infrastructure.NamespaceName(v.Shoot.Status.TechnicalID),
			pod.Name,
			"node",
			"cat", "/home/gardener/.ssh/authorized_keys",
		)
		if err != nil {
			return nil, err
		}

		result, err := io.ReadAll(stdout)
		if err != nil {
			return nil, err
		}

		results = append(results, string(result))
	}

	return results, nil
}
