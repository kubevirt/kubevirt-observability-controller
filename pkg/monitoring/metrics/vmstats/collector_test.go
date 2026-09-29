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

package vmstats

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/rhobs/operator-observability-toolkit/pkg/operatormetrics"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k6tv1 "kubevirt.io/api/core/v1"

	"github.com/kubevirt/kubevirt-observability-controller/pkg/monitoring/metrics"
)

var _ = Describe("Collector", func() {
	BeforeEach(func() {
		Expect(operatormetrics.CleanRegistry()).To(Succeed())
		DeferCleanup(func() { Expect(operatormetrics.CleanRegistry()).To(Succeed()) })
	})

	It("should register and collect metrics from cache", func() {
		cache := NewStatsCache()
		err := RegisterCollector(cache, nil)
		Expect(err).ToNot(HaveOccurred())

		vmi := &k6tv1.VirtualMachineInstance{
			ObjectMeta: metav1.ObjectMeta{Name: "vm1", Namespace: "ns1"},
			Status:     k6tv1.VirtualMachineInstanceStatus{NodeName: "node1"},
		}
		stats := &VMStats{
			DomainStats: DomainStats{
				Cpu: &DomainStatsCPU{TimeSet: true, Time: 1_000_000_000},
			},
		}
		cache.Store("ns1/vm1", vmi, stats)

		collector := vmStatsCollector(cache)
		results := collector.CollectCallback()
		Expect(results).ToNot(BeEmpty())

		var cpuFound bool
		for _, r := range results {
			if r.Metric.GetOpts().Name == "kubevirt_vmi_cpu_usage_seconds_total" {
				cpuFound = true
				Expect(r.Value).To(Equal(1.0))
				Expect(r.ConstLabels).To(HaveKeyWithValue("name", "vm1"))
			}
		}
		Expect(cpuFound).To(BeTrue())
	})

	It("should return empty results when cache is empty", func() {
		cache := NewStatsCache()
		collector := vmStatsCollector(cache)
		results := collector.CollectCallback()
		Expect(results).To(BeEmpty())
	})

	DescribeTable("makes the histogram discoverable after registration", func(allowlist map[string]bool) {
		Expect(RegisterCollector(NewStatsCache(), allowlist)).To(Succeed())
		var found []operatormetrics.Metric
		for _, metric := range metrics.ListMetrics() {
			if metric.GetOpts().Name == blockIOLatencyMetricName {
				found = append(found, metric)
			}
		}
		Expect(found).To(HaveLen(1))
		Expect(found[0].GetOpts().Help).To(Equal(blockIOLatencyMetricHelp))
		Expect(found[0].GetType()).To(Equal(operatormetrics.HistogramType))
		Expect(found[0].GetBaseType()).To(Equal(operatormetrics.HistogramType))
	},
		Entry("all metrics allowed", nil),
		Entry("only the histogram allowed", map[string]bool{blockIOLatencyMetricName: true}),
	)
})
