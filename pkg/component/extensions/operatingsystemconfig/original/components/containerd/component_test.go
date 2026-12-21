// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package containerd_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	"github.com/gardener/gardener/pkg/component/extensions/operatingsystemconfig/original/components"
	. "github.com/gardener/gardener/pkg/component/extensions/operatingsystemconfig/original/components/containerd"
)

var _ = Describe("Component", func() {
	Describe("#Config", func() {
		var component components.Component

		BeforeEach(func() {
			component = New()
		})

		It("should return the expected units and files", func() {
			units, files, err := component.Config(components.Context{})

			Expect(err).NotTo(HaveOccurred())

			containerdUnit := extensionsv1alpha1.Unit{
				Name: "containerd.service",
				FilePaths: []string{
					"/var/lib/ca-certificates-local/ROOTcerts.crt",
				},
			}

			logrotateUnit := extensionsv1alpha1.Unit{
				Name:   "containerd-logrotate.service",
				Enable: new(true),
				Content: new(`[Unit]
Description=Rotate and Compress System Logs
StartLimitBurst=5
StartLimitIntervalSec=30
[Service]
ExecStart=/usr/sbin/logrotate -s /var/lib/containerd-logrotate.status /etc/systemd/containerd.conf
ExecStartPost=/bin/sh -c 'find /var/log/pods -name "*.log.*" -mtime +14 -delete 2>&1 || [ ! -d /var/log/pods ]'
Restart=on-failure
RestartSec=5
[Install]
WantedBy=multi-user.target`),
				FilePaths: []string{"/etc/systemd/containerd.conf"},
			}

			logrotateTimerUnit := extensionsv1alpha1.Unit{
				Name:    "containerd-logrotate.timer",
				Command: new(extensionsv1alpha1.CommandStart),
				Enable:  new(true),
				Content: new(`[Unit]
Description=Log Rotation once a day
[Timer]
OnCalendar=daily
AccuracySec=1min
RandomizedDelaySec=4h
Persistent=true
[Install]
WantedBy=multi-user.target`),
			}

			logrotateConfigFile := extensionsv1alpha1.File{
				Path:        "/etc/systemd/containerd.conf",
				Permissions: new(uint32(0644)),
				Content: extensionsv1alpha1.FileContent{
					Inline: &extensionsv1alpha1.FileContentInline{
						Data: logRotateData,
					},
				},
			}

			Expect(units).To(ConsistOf(containerdUnit, logrotateUnit, logrotateTimerUnit))
			Expect(files).To(ConsistOf(logrotateConfigFile))
		})

		It("should additionally reference the registry CA file if a registry CA bundle is configured", func() {
			units, _, err := component.Config(components.Context{RegistryCABundle: new("registry-ca-bundle")})

			Expect(err).NotTo(HaveOccurred())
			Expect(units).To(ContainElement(extensionsv1alpha1.Unit{
				Name: "containerd.service",
				FilePaths: []string{
					"/var/lib/ca-certificates-local/ROOTcerts.crt",
					"/var/lib/ca-certificates-local/registry-ca.crt",
				},
			}))
		})
	})
})

const logRotateData = `/var/log/pods/*/*/*.log {
    rotate 14
    copytruncate
    missingok
    compress
    daily
    dateext
    dateformat -%Y%m%d-%s
    create 0644 root root
}
`
