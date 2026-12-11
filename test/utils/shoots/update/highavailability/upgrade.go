// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package highavailability

import (
	"context"
	"strconv"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	kubeapiserverconstants "github.com/gardener/gardener/pkg/component/kubernetes/apiserver/constants"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
)

const defaultPollInterval = 10 * time.Second

// ZeroDownTimeValidatorJobOptions configures optional behaviour of DeployZeroDownTimeValidatorJob.
type ZeroDownTimeValidatorJobOptions struct {
	// ExternalURL, when non-empty, makes the job probe the shoot's external DNS endpoint instead of the
	// seed-local kube-apiserver service. The DNS record is re-pointed during live migration, so this
	// validates availability across the DNS cut-over. Deploy the job into a namespace that persists through
	// the migration (e.g. the runtime cluster's default namespace), not into the shoot's technical namespace.
	ExternalURL string
	// PollInterval is the sleep duration between consecutive health checks. Defaults to 10s when zero.
	// Use a shorter interval (e.g. 5s) for live migration tests to match a tighter downtime tolerance.
	PollInterval time.Duration
}

func (o ZeroDownTimeValidatorJobOptions) pollIntervalSeconds() int {
	if o.PollInterval <= 0 {
		return int(defaultPollInterval.Seconds())
	}
	return int(o.PollInterval.Seconds())
}

// DeployZeroDownTimeValidatorJob deploys a Job that ensures zero downtime by continuously checking the
// kube-apiserver's health.
//
// When opts.ExternalURL is non-empty, the job hits the shoot's external DNS endpoint using the provided
// bearer token. When token is non-empty (and ExternalURL is empty), the job targets the seed-local
// kube-apiserver service directly. When token is empty, the job runs inside the shoot cluster using the
// mounted ServiceAccount token against kubernetes.default.svc.
//
// In all cases the job fails once the health check fails consecutively, causing its pod to end up in error status.
func DeployZeroDownTimeValidatorJob(ctx context.Context, c client.Client, testName, namespace, token string, opts ...ZeroDownTimeValidatorJobOptions) (*batchv1.Job, error) {
	var (
		o      ZeroDownTimeValidatorJobOptions
		labels map[string]string
		script string
	)
	if len(opts) > 0 {
		o = opts[0]
	}

	switch {
	case o.ExternalURL != "":
		// No network-policy labels needed: the job is deployed outside the shoot's technical namespace
		// where Gardener does not install restrictive egress policies.
		curlCmd := "curl -m 2 -k " + o.ExternalURL + "/healthz -H 'Authorization: " + token + "'"
		script = buildZeroDownTimeScript(curlCmd, o.pollIntervalSeconds())
	case token != "":
		labels = map[string]string{
			v1beta1constants.LabelNetworkPolicyToDNS: v1beta1constants.LabelNetworkPolicyAllowed,
			gardenerutils.NetworkPolicyLabel(v1beta1constants.DeploymentNameKubeAPIServer, kubeapiserverconstants.Port): v1beta1constants.LabelNetworkPolicyAllowed,
		}
		curlCmd := "curl -m 2 -k https://kube-apiserver/healthz -H 'Authorization: " + token + "'"
		script = buildZeroDownTimeScript(curlCmd, o.pollIntervalSeconds())
	default:
		// Reach the kube-apiserver via the in-cluster endpoint using the mounted ServiceAccount token.
		// This endpoint is stable across a control plane migration between seeds.
		curlCmd := "curl -m 2 --cacert $sa/ca.crt https://kubernetes.default.svc/healthz -H \"Authorization: Bearer $(cat $sa/token)\""
		script = "sa=/var/run/secrets/kubernetes.io/serviceaccount; " + buildZeroDownTimeScript(curlCmd, o.pollIntervalSeconds())
	}

	job := EmptyZeroDownTimeValidatorJob(testName, namespace)
	job.Spec = batchv1.JobSpec{
		Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: namespace,
				Labels:    labels,
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{
					{
						Name:    "validator",
						Image:   "quay.io/curl/curl",
						Command: []string{"/bin/sh", "-ec", script},
					},
				},
				RestartPolicy: corev1.RestartPolicyNever,
			},
		},
		BackoffLimit: new(int32(0)),
	}
	return job, c.Create(ctx, job)
}

// EmptyZeroDownTimeValidatorJob returns a Job object with only metadata set.
func EmptyZeroDownTimeValidatorJob(name, namespace string) *batchv1.Job {
	return &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: "zero-down-time-validator-" + name, Namespace: namespace}}
}

// buildZeroDownTimeScript wraps the given curl command in a retry loop that treats three consecutive
// failures as downtime. pollIntervalSeconds controls the sleep between probes.
func buildZeroDownTimeScript(curlCmd string, pollIntervalSeconds int) string {
	sleep := strconv.Itoa(pollIntervalSeconds)
	return "failed=0; threshold=3; " +
		"while [ $failed -lt $threshold ]; do " +
		"if " + curlCmd + " -s -f -o /dev/null ; then " +
		"echo $(date +'%Y-%m-%dT%H:%M:%S.%3N%z') INFO: kube-apiserver is healthy.; failed=0; " +
		"else failed=$((failed+1)); " +
		"echo $(date +'%Y-%m-%dT%H:%M:%S.%3N%z') ERROR: kube-apiserver is unhealthy and retrying.; " +
		"fi; " +
		"sleep " + sleep + "; " +
		"done; " +
		"echo $(date +'%Y-%m-%dT%H:%M:%S.%3N%z') ERROR: kube-apiserver is still unhealthy after $failed attempts. Considered as downtime.; " +
		"exit 1; "
}
