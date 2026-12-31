/*
This file is part of the KubeVirt project

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.

Copyright The KubeVirt Authors.
*/

package metrics

import (
	"errors"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/rhobs/operator-observability-toolkit/pkg/operatormetrics"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Custom collectors", func() {
	const (
		testMetricName  = "test_custom_metric"
		testMetricHelp  = "A custom metric used for testing."
		testMetricValue = 42
	)
	var registry *prometheus.Registry

	BeforeEach(func() {
		Expect(operatormetrics.CleanRegistry()).To(Succeed())
		registry = prometheus.NewRegistry()
		originalRegister := operatormetrics.Register
		originalUnregister := operatormetrics.Unregister
		operatormetrics.Register = registry.Register
		operatormetrics.Unregister = registry.Unregister
		DeferCleanup(func() {
			Expect(operatormetrics.CleanRegistry()).To(Succeed())
			operatormetrics.Register = originalRegister
			operatormetrics.Unregister = originalUnregister
		})
	})

	newCollector := func() CustomCollector {
		metric := operatormetrics.NewGauge(operatormetrics.MetricOpts{
			Name: testMetricName,
			Help: testMetricHelp,
		})
		snapshot := prometheus.NewGauge(prometheus.GaugeOpts{Name: testMetricName, Help: testMetricHelp})
		snapshot.Set(testMetricValue)
		return CustomCollector{Metric: metric, Collector: snapshot}
	}

	DescribeTable("keeps exported samples and discovery metadata consistent with the allowlist",
		func(allowlist map[string]bool, registerFirst, expected bool) {
			if registerFirst {
				Expect(RegisterCustomCollectors(nil, newCollector())).To(Succeed())
			}
			Expect(RegisterCustomCollectors(allowlist, newCollector())).To(Succeed())

			families, err := registry.Gather()
			Expect(err).ToNot(HaveOccurred())
			registered := ListMetrics()
			if !expected {
				Expect(families).To(BeEmpty())
				Expect(registered).To(BeEmpty())
				return
			}
			Expect(families).To(HaveLen(1))
			Expect(families[0].GetName()).To(Equal(testMetricName))
			Expect(families[0].GetMetric()).To(HaveLen(1))
			Expect(families[0].GetMetric()[0].GetGauge().GetValue()).To(Equal(float64(testMetricValue)))
			Expect(registered).To(HaveLen(1))
			Expect(registered[0].GetOpts().Name).To(Equal(testMetricName))
			Expect(registered[0].GetOpts().Help).To(Equal(testMetricHelp))
			Expect(registered[0].GetType()).To(Equal(operatormetrics.GaugeType))
			Expect(registered[0].GetBaseType()).To(Equal(operatormetrics.GaugeType))
		},
		Entry("all metrics allowed", nil, false, true),
		Entry("explicitly allowed", map[string]bool{testMetricName: true}, false, true),
		Entry("empty allowlist", map[string]bool{}, false, false),
		Entry("explicitly disabled", map[string]bool{testMetricName: false}, false, false),
		Entry("re-registering replaces the collector and metadata", nil, true, true),
		Entry("disallowing unregisters samples and metadata", map[string]bool{}, true, false),
	)

	DescribeTable("rejects invalid custom collectors", func(change func(*CustomCollector), expected string) {
		collector := newCollector()
		change(&collector)
		Expect(RegisterCustomCollectors(nil, collector)).To(MatchError(expected))
		Expect(ListMetrics()).To(BeEmpty())
	},
		Entry("missing metadata", func(c *CustomCollector) { c.Metric = nil },
			"custom collector metric metadata cannot be nil"),
		Entry("missing metric name", func(c *CustomCollector) {
			c.Metric = operatormetrics.NewGauge(operatormetrics.MetricOpts{Help: testMetricHelp})
		}, "custom collector metric name cannot be empty"),
		Entry("missing Prometheus collector", func(c *CustomCollector) { c.Collector = nil },
			`custom collector for metric "test_custom_metric" is nil`),
	)

	It("should propagate collector registration errors without publishing metadata", func() {
		expectedErr := errors.New("registration failed")
		operatormetrics.Register = func(prometheus.Collector) error { return expectedErr }

		err := RegisterCustomCollectors(nil, newCollector())
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring(`registering custom collector for metric "test_custom_metric"`))
		Expect(errors.Is(err, expectedErr)).To(BeTrue())
		Expect(ListMetrics()).To(BeEmpty())
	})
})
