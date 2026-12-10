// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package v1beta1_test

import (
	"encoding/json"
	"reflect"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	. "github.com/gardener/gardener/pkg/apis/core/v1beta1"
)

var _ = Describe("Shoot", func() {
	DescribeTable("ShootSSHKeypairRotation preserves the optional phase",
		func(phase *CredentialsRotationPhase, expectedJSON string) {
			rotation := &ShootSSHKeypairRotation{Phase: phase}
			data, err := json.Marshal(rotation)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(data)).To(Equal(expectedJSON))

			decoded := &ShootSSHKeypairRotation{}
			Expect(json.Unmarshal(data, decoded)).To(Succeed())
			Expect(decoded).To(Equal(rotation))

			data, err = rotation.Marshal()
			Expect(err).NotTo(HaveOccurred())
			decoded = &ShootSSHKeypairRotation{}
			Expect(decoded.Unmarshal(data)).To(Succeed())
			Expect(decoded).To(Equal(rotation))

			copied := rotation.DeepCopy()
			Expect(copied).To(Equal(rotation))
			if phase != nil {
				Expect(copied.Phase).NotTo(BeIdenticalTo(rotation.Phase))
			}
		},
		Entry("unset", (*CredentialsRotationPhase)(nil), `{}`),
		Entry("empty", new(CredentialsRotationPhase("")), `{"phase":""}`),
		Entry("prepared", new(RotationPrepared), `{"phase":"Prepared"}`),
	)

	Describe("ServiceAccountConfig", func() {
		It("should not allow to reuse protobuf numbers of already removed fields", func() {
			obj := reflect.ValueOf(ServiceAccountConfig{}).Type()
			for i := 0; i < obj.NumField(); i++ {
				f := obj.Field(i)

				protobufNum := strings.Split(f.Tag.Get("protobuf"), ",")[1]
				if protobufNum == "2" {
					Fail("protobuf 2 in ServiceAccountConfig is reserved for removed signingKeySecret field")
				}
			}
		})
	})

	Describe("Kubernetes", func() {
		It("should not allow to reuse protobuf numbers of already removed fields", func() {
			obj := reflect.ValueOf(Kubernetes{}).Type()
			for i := 0; i < obj.NumField(); i++ {
				f := obj.Field(i)

				protobufNum := strings.Split(f.Tag.Get("protobuf"), ",")[1]
				if protobufNum == "1" {
					Fail("protobuf 1 in Kubernetes is reserved for removed allowPrivilegedContainers field")
				}
			}
		})

		It("should not allow to reuse protobuf numbers of already removed fields", func() {
			obj := reflect.ValueOf(Kubernetes{}).Type()
			for i := 0; i < obj.NumField(); i++ {
				f := obj.Field(i)

				protobufNum := strings.Split(f.Tag.Get("protobuf"), ",")[1]
				if protobufNum == "10" {
					Fail("protobuf 10 in Kubernetes is reserved for removed enableStaticTokenKubeconfig field")
				}
			}
		})
	})

	Describe("KubeAPIServerConfig", func() {
		It("should not allow to reuse protobuf numbers of already removed fields", func() {
			obj := reflect.ValueOf(KubeAPIServerConfig{}).Type()
			for i := 0; i < obj.NumField(); i++ {
				f := obj.Field(i)

				protobufNum := strings.Split(f.Tag.Get("protobuf"), ",")[1]
				if protobufNum == "5" {
					Fail("protobuf 5 in KubeAPIServerConfig is reserved for removed enableBasicAuthentication field")
				}
				if protobufNum == "6" {
					Fail("protobuf 6 in KubeAPIServerConfig is reserved for removed oidcConfig field")
				}
			}
		})
	})

	Describe("ClusterAutoscaler", func() {
		It("should not allow to reuse protobuf numbers of already removed fields", func() {
			obj := reflect.ValueOf(ClusterAutoscaler{}).Type()
			for i := 0; i < obj.NumField(); i++ {
				f := obj.Field(i)

				protobufNum := strings.Split(f.Tag.Get("protobuf"), ",")[1]
				if protobufNum == "12" {
					Fail("protobuf 12 in ClusterAutoscaler is reserved for removed maxEmptyBulkDelete field")
				}
			}
		})
	})

	Describe("KubeControllerManagerConfig", func() {
		It("should not allow to reuse protobuf numbers of already removed fields", func() {
			obj := reflect.ValueOf(KubeControllerManagerConfig{}).Type()
			for i := 0; i < obj.NumField(); i++ {
				f := obj.Field(i)

				protobufNum := strings.Split(f.Tag.Get("protobuf"), ",")[1]
				if protobufNum == "4" {
					Fail("protobuf 4 in KubeControllerManagerConfig is reserved for removed podEvictionTimeout field")
				}
			}
		})
	})

	Describe("KubeletConfig", func() {
		It("should not allow to reuse protobuf numbers of already removed fields", func() {
			obj := reflect.ValueOf(KubeletConfig{}).Type()
			for i := 0; i < obj.NumField(); i++ {
				f := obj.Field(i)

				protobufNum := strings.Split(f.Tag.Get("protobuf"), ",")[1]
				if protobufNum == "12" {
					Fail("protobuf 12 in KubeletConfig is reserved for removed imagePullProgressDeadline field")
				}
			}
		})

		It("should not allow to reuse protobuf numbers of already removed fields", func() {
			obj := reflect.ValueOf(KubeletConfig{}).Type()
			for i := 0; i < obj.NumField(); i++ {
				f := obj.Field(i)

				protobufNum := strings.Split(f.Tag.Get("protobuf"), ",")[1]
				if protobufNum == "15" {
					Fail("protobuf 15 in KubeletConfig is reserved for removed systemReserved field")
				}
			}
		})
	})

	Describe("ShootCredentialsRotation", func() {
		It("should not allow to reuse protobuf numbers of already removed fields", func() {
			obj := reflect.ValueOf(ShootCredentialsRotation{}).Type()
			for i := 0; i < obj.NumField(); i++ {
				f := obj.Field(i)

				protobufNum := strings.Split(f.Tag.Get("protobuf"), ",")[1]
				if protobufNum == "2" {
					Fail("protobuf 2 in ShootCredentialsRotation is reserved for removed kubeconfig field")
				}
			}
		})
	})

	Describe("ShootStatus", func() {
		It("should not allow to reuse protobuf numbers of already removed fields", func() {
			obj := reflect.ValueOf(ShootStatus{}).Type()
			for i := 0; i < obj.NumField(); i++ {
				f := obj.Field(i)

				protobufNum := strings.Split(f.Tag.Get("protobuf"), ",")[1]
				if protobufNum == "18" {
					Fail("protobuf 18 in ShootStatus is reserved for removed encryptedResources field")
				}
			}
		})
	})

	Describe("Addons", func() {
		It("should not allow to reuse protobuf numbers of already removed fields", func() {
			obj := reflect.ValueOf(Addons{}).Type()
			for i := 0; i < obj.NumField(); i++ {
				f := obj.Field(i)

				protobufNum := strings.Split(f.Tag.Get("protobuf"), ",")[1]
				if protobufNum == "2" {
					Fail("protobuf 2 in Addons is reserved for removed nginxIngress field")
				}
			}
		})
	})
})
