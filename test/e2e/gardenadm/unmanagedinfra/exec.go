// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package unmanagedinfra

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"
	"github.com/onsi/gomega/gexec"
)

// RunInMachine executes a command inside a machine container identified by its ordinal.
func RunInMachine(ctx context.Context, ordinal int, command ...string) (*gbytes.Buffer, *gbytes.Buffer, error) {
	return dockerCommand(ctx, append([]string{"exec", machineContainerName(ordinal)}, command...)...)
}

// RunInNode executes a command inside a node container identified by its name.
func RunInNode(ctx context.Context, nodeName string, command ...string) (*gbytes.Buffer, *gbytes.Buffer, error) {
	return dockerCommand(ctx, append([]string{"exec", nodeName}, command...)...)
}

func dockerCommand(ctx context.Context, args ...string) (*gbytes.Buffer, *gbytes.Buffer, error) {
	var stdOutBuffer, stdErrBuffer = gbytes.NewBuffer(), gbytes.NewBuffer()

	cmd := exec.CommandContext(ctx, "docker", args...) // #nosec G204 -- Used for e2e tests only.
	cmd.Stdout = io.MultiWriter(stdOutBuffer, gexec.NewPrefixedWriter("[out] ", GinkgoWriter))
	cmd.Stderr = io.MultiWriter(stdErrBuffer, gexec.NewPrefixedWriter("[err] ", GinkgoWriter))

	return stdOutBuffer, stdErrBuffer, cmd.Run()
}

// connectSelfHostedShoot generates a bootstrap token via 'gardenadm token create --print-connect-command' on the machine
// identified by its ordinal, runs the printed connect command there and asserts that the self-hosted shoot was connected
// to Gardener successfully. gardenKubeconfigPathOnMachine must point to a garden cluster kubeconfig that was copied to the
// machine beforehand.
func connectSelfHostedShoot(ctx context.Context, ordinal int, gardenKubeconfigPathOnMachine, shootNamespace, shootName string) {
	GinkgoHelper()

	stdOut, _, err := RunInMachine(ctx, ordinal, "sh", "-c", fmt.Sprintf("KUBECONFIG=%s gardenadm token create --print-connect-command --shoot-namespace=%s --shoot-name=%s", gardenKubeconfigPathOnMachine, shootNamespace, shootName))
	Expect(err).NotTo(HaveOccurred())
	connectCommand := strings.Split(strings.ReplaceAll(string(stdOut.Contents()), `"`, ``), " ")

	stdOut, _, err = RunInMachine(ctx, ordinal, append(connectCommand, "--log-level=debug")...)
	Expect(err).NotTo(HaveOccurred())

	Eventually(ctx, stdOut).Should(gbytes.Say("Your self-hosted shoot cluster has successfully been connected to Gardener!"))
}

func machineContainerName(ordinal int) string {
	return "gind-machine-" + strconv.Itoa(ordinal)
}
