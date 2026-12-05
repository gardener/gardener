// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package apiserveravailability

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/client-go/rest"

	. "github.com/gardener/gardener/test/e2e/gardener"
)

const (
	// pollInterval is the interval between two consecutive probes of the API server.
	pollInterval = 5 * time.Second
	// requestTimeout is the per-probe timeout.
	requestTimeout = 2 * time.Second
	// consecutiveFailureTolerance is the number of back-to-back failed probes tolerated before they are considered as
	// downtime.
	consecutiveFailureTolerance = 3
)

// Probe continuously probes the shoot's external API server endpoint (the advertised address whose DNS record is
// repointed from the source to the destination seed during a live control plane migration) via the admin kubeconfig.
// It runs in the test process so that it is independent of which seed currently hosts the control plane and keeps
// probing across the whole migration window.
type Probe struct {
	cancel context.CancelFunc
	done   chan struct{}
	log    logr.Logger

	started time.Time

	mu            sync.Mutex
	total         int
	failures      int
	currentStreak int
	longestStreak int
	lastErr       error
	downSince     time.Time
}

// ItShouldStartProbe starts probing the shoot API server in the background. ItShouldInitializeShootClient must have run
// before so that the admin kubeconfig based client set is available.
func (p *Probe) ItShouldStartProbe(s *ShootContext) {
	GinkgoHelper()

	It("Start continuous probe of the shoot API server external endpoint", func(_ SpecContext) {
		Expect(s.ShootClientSet).NotTo(BeNil(), "ItShouldInitializeShootClient should be called first")

		cfg := s.ShootClientSet.RESTConfig()
		httpClient, err := rest.HTTPClientFor(cfg)
		Expect(err).NotTo(HaveOccurred())
		readyzURL := strings.TrimRight(cfg.Host, "/") + "/readyz"

		ctx, cancel := context.WithCancel(context.Background())
		p.cancel = cancel
		p.done = make(chan struct{})
		p.log = s.Log
		p.started = time.Now()

		p.log.Info("Starting continuous probe of the shoot API server", "url", readyzURL, "pollInterval", pollInterval.String())

		go func() {
			defer GinkgoRecover()
			defer close(p.done)

			ticker := time.NewTicker(pollInterval)
			defer ticker.Stop()

			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					reqCtx, reqCancel := context.WithTimeout(ctx, requestTimeout)
					err := probeReadyz(reqCtx, httpClient, readyzURL)
					reqCancel()

					// Don't count the in-flight probe that was interrupted by the shutdown as a failure.
					if errors.Is(err, context.Canceled) {
						return
					}
					p.record(err)
				}
			}
		}()
	}, SpecTimeout(time.Minute))
}

// ItShouldStopProbeAndEnsureNoDowntime stops the background probe and asserts that the API server did not experience
// sustained downtime during the live migration.
func (p *Probe) ItShouldStopProbeAndEnsureNoDowntime(s *ShootContext) {
	GinkgoHelper()

	It("Stop probe and ensure the shoot API server stayed available during live migration", func(_ SpecContext) {
		Expect(p.cancel).NotTo(BeNil(), "ItShouldStartProbe should be called first")

		p.cancel()
		Eventually(p.done).WithTimeout(time.Minute).Should(BeClosed(), "probe goroutine should terminate")

		p.mu.Lock()
		defer p.mu.Unlock()

		successful := p.total - p.failures
		availability := 100.0
		if p.total > 0 {
			availability = float64(successful) / float64(p.total) * 100
		}

		s.Log.Info("Shoot API server availability probe finished",
			"probeDuration", time.Since(p.started).Round(time.Second).String(),
			"totalProbes", p.total,
			"successfulProbes", successful,
			"failedProbes", p.failures,
			"availabilityPercent", fmt.Sprintf("%.2f", availability),
			"longestConsecutiveFailures", p.longestStreak,
			"approxLongestDowntime", (time.Duration(p.longestStreak) * pollInterval).String(),
			"lastError", p.lastErr,
		)

		Expect(p.total).To(BeNumerically(">", 0), "probe should have run at least once")
		Expect(p.longestStreak).To(BeNumerically("<=", consecutiveFailureTolerance),
			"shoot API server was unavailable for %d consecutive probes (~%s) during the live migration; last error: %v",
			p.longestStreak, time.Duration(p.longestStreak)*pollInterval, p.lastErr,
		)
	}, SpecTimeout(2*time.Minute))
}

func (p *Probe) record(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.total++
	if err != nil {
		p.failures++
		p.currentStreak++
		if p.currentStreak == 1 {
			p.downSince = time.Now()
			p.log.Info("Shoot API server probe FAILED - now unavailable", "error", err.Error())
		}
		if p.currentStreak > p.longestStreak {
			p.longestStreak = p.currentStreak
		}
		p.lastErr = err
		return
	}
	if p.currentStreak > 0 {
		p.log.Info("Shoot API server probe RECOVERED - available again",
			"unavailableFor", time.Since(p.downSince).Round(time.Second).String(),
			"consecutiveFailures", p.currentStreak,
			"lastError", p.lastErr,
		)
	}
	p.currentStreak = 0
}

func probeReadyz(ctx context.Context, httpClient *http.Client, url string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}

	req.Close = true

	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("API server /readyz endpoint returned non-ok status code %d", resp.StatusCode)
	}

	return nil
}
