// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package cloudprofile_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apiserverfeatures "github.com/gardener/gardener/pkg/apiserver/features"
)

func TestCloudProfile(t *testing.T) {
	apiserverfeatures.RegisterFeatureGates()
	RegisterFailHandler(Fail)
	RunSpecs(t, "APIServer Registry Core CloudProfile Suite")
}
