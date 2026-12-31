// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package serviceaccountexternalidentity_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestServiceAccountExternalIdentity(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Operator Controller TokenRequestor ServiceAccountExternalIdentity Suite")
}
