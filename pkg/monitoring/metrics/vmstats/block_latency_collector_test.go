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
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	k8sv1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/cache"
	k6tv1 "kubevirt.io/api/core/v1"

	"github.com/kubevirt/kubevirt-observability-controller/pkg/monitoring/metrics"
)

var _ = Describe("Block latency collector", func() {
	const (
		namespace                 = "ns1"
		name                      = "vm1"
		drive                     = "vda"
		volumeName                = "rootdisk"
		uaVolumeName              = "ua-data"
		claimName                 = "rootdisk-pvc"
		launcherPodName           = "virt-launcher-vm1-source"
		nodeName                  = "node1"
		vmiUID          types.UID = "vmi-uid"
	)
	var (
		statsCache  *StatsCache
		vmi         *k6tv1.VirtualMachineInstance
		stats       *VMStats
		podIndexer  cache.Indexer
		launcherPod *k8sv1.Pod
	)

	newHistogram := func() *Histogram {
		return &Histogram{
			Count: 6,
			Buckets: []HistogramBucket{
				{UpperBound: 1_000_000, CumulativeCount: 2},
				{UpperBound: 10_000_000, CumulativeCount: 5},
			},
		}
	}

	volumeStatus := func(pvc bool) []k6tv1.VolumeStatus {
		status := k6tv1.VolumeStatus{Name: volumeName, Target: drive}
		if pvc {
			status.PersistentVolumeClaimInfo = &k6tv1.PersistentVolumeClaimInfo{ClaimName: claimName}
		}
		return []k6tv1.VolumeStatus{status}
	}

	BeforeEach(func() {
		statsCache = NewStatsCache()
		vmi = &k6tv1.VirtualMachineInstance{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, UID: vmiUID},
			Status:     k6tv1.VirtualMachineInstanceStatus{NodeName: nodeName, VolumeStatus: volumeStatus(true)},
		}
		stats = &VMStats{DomainStats: DomainStats{Block: []DomainStatsBlock{{
			NameSet: true, Name: drive, Alias: volumeName,
			RdTimesSet: true, RdTimes: 1_000_000_000,
			LatencyHistograms: DomainStatsBlockLatencyHistograms{Read: newHistogram()},
		}}}}
		launcherPod = &k8sv1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name: launcherPodName, Namespace: namespace,
				Labels: map[string]string{k6tv1.CreatedByLabel: string(vmiUID), k6tv1.AppLabel: "virt-launcher"},
			},
			Spec:   k8sv1.PodSpec{NodeName: nodeName},
			Status: k8sv1.PodStatus{Phase: k8sv1.PodRunning},
		}
		podIndexer = cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{
			cache.NamespaceIndex: cache.MetaNamespaceIndexFunc,
		})
		Expect(podIndexer.Add(launcherPod)).To(Succeed())
		metrics.SetStores(nil, &metrics.Indexers{KVPod: podIndexer})
		DeferCleanup(func() { metrics.SetStores(nil, nil) })
	})

	collect := func() []*dto.MetricFamily {
		GinkgoHelper()
		statsCache.Store(namespace+"/"+name, vmi, stats)
		registry := prometheus.NewPedanticRegistry()
		Expect(registry.Register(newBlockLatencyCollector(statsCache))).To(Succeed())
		families, err := registry.Gather()
		Expect(err).ToNot(HaveOccurred())
		return families
	}

	labelsOf := func(metric *dto.Metric) map[string]string {
		labels := make(map[string]string)
		for _, label := range metric.GetLabel() {
			labels[label.GetName()] = label.GetValue()
		}
		return labels
	}

	It("should convert histogram bucket boundaries to seconds", func() {
		Expect(convertLatencyHistogram(newHistogram())).To(Equal(map[float64]uint64{0.001: 2, 0.01: 5}))
		Expect(convertLatencyHistogram(&Histogram{
			Buckets: []HistogramBucket{{UpperBound: 1_000_000_000, CumulativeCount: 4}},
		})).To(Equal(map[float64]uint64{1: 4}))
	})

	DescribeTable("exports the KME label contract and histogram snapshots",
		func(alias string, volumes []k6tv1.VolumeStatus, expectedDisk, expectedPVC string, allOperations bool) {
			block := &stats.DomainStats.Block[0]
			block.Alias = alias
			vmi.Status.VolumeStatus = volumes
			expectedSums := map[string]float64{"read": 1}
			if allOperations {
				block.WrTimesSet, block.WrTimes = true, 2_000_000_000
				block.FlTimesSet, block.FlTimes = true, 3_000_000_000
				block.LatencyHistograms.Write = newHistogram()
				block.LatencyHistograms.Flush = newHistogram()
				expectedSums["write"], expectedSums["flush"] = 2, 3
			}
			families := collect()
			Expect(families).To(HaveLen(1))
			family := families[0]
			Expect(family.GetName()).To(Equal(blockIOLatencyMetricName))
			Expect(family.GetMetric()).To(HaveLen(len(expectedSums)))
			found := map[string]bool{}
			for _, metric := range family.GetMetric() {
				labels := labelsOf(metric)
				Expect(labels).To(HaveLen(7))
				Expect(labels).To(HaveKeyWithValue("namespace", namespace))
				Expect(labels).To(HaveKeyWithValue("name", name))
				Expect(labels).To(HaveKeyWithValue("node", nodeName))
				Expect(labels).To(HaveKeyWithValue("pod", launcherPodName))
				Expect(labels).To(HaveKeyWithValue("disk", expectedDisk))
				Expect(labels).To(HaveKeyWithValue("persistentvolumeclaim", expectedPVC))
				Expect(labels).ToNot(HaveKey("drive"))
				op := labels["operation"]
				Expect(expectedSums).To(HaveKey(op))
				found[op] = true
				histogram := metric.GetHistogram()
				Expect(histogram).ToNot(BeNil())
				Expect(histogram.GetSampleCount()).To(Equal(uint64(6)))
				Expect(histogram.GetSampleSum()).To(Equal(expectedSums[op]))
				Expect(histogram.GetBucket()).To(HaveLen(2))
				Expect(histogram.GetBucket()[0].GetUpperBound()).To(Equal(0.001))
				Expect(histogram.GetBucket()[0].GetCumulativeCount()).To(Equal(uint64(2)))
				Expect(histogram.GetBucket()[1].GetUpperBound()).To(Equal(0.01))
				Expect(histogram.GetBucket()[1].GetCumulativeCount()).To(Equal(uint64(5)))
			}
			for op := range expectedSums {
				Expect(found).To(HaveKey(op))
			}
		},
		Entry("read, write and flush with the volume name as the alias",
			volumeName, volumeStatus(true), volumeName, claimName, true),
		Entry("a volume whose name starts with ua-", uaVolumeName, []k6tv1.VolumeStatus{{
			Name: uaVolumeName, Target: drive,
			PersistentVolumeClaimInfo: &k6tv1.PersistentVolumeClaimInfo{ClaimName: claimName},
		}}, uaVolumeName, claimName, false),
		Entry("an alias takes precedence over a target belonging to another volume",
			uaVolumeName, volumeStatus(true), uaVolumeName, "", false),
		Entry("missing alias resolved through the device target", "", volumeStatus(true), volumeName, claimName, false),
		Entry("a non-PVC disk", volumeName, volumeStatus(false), volumeName, "", false),
		Entry("an alias without volume status", uaVolumeName, nil, uaVolumeName, "", false),
		Entry("a hotplugged volume with a different PVC name", "data", []k6tv1.VolumeStatus{{
			Name: "data", Target: drive,
			PersistentVolumeClaimInfo: &k6tv1.PersistentVolumeClaimInfo{ClaimName: "actual-data-pvc"},
			HotplugVolume:             &k6tv1.HotplugVolumeStatus{},
		}}, "data", "actual-data-pvc", false),
	)

	DescribeTable("uses the virt-launcher pod on the current VMI node during migration",
		func(node, expectedPod string) {
			target := launcherPod.DeepCopy()
			target.Name = "virt-launcher-vm1-target"
			target.Spec.NodeName = "node2"
			Expect(podIndexer.Add(target)).To(Succeed())
			unrelated := launcherPod.DeepCopy()
			unrelated.Name = "virt-launcher-other"
			unrelated.Labels[k6tv1.CreatedByLabel] = "another-vmi"
			Expect(podIndexer.Add(unrelated)).To(Succeed())
			vmi.Status.NodeName = node

			families := collect()
			Expect(families).To(HaveLen(1))
			labels := labelsOf(families[0].GetMetric()[0])
			Expect(labels).To(HaveKeyWithValue("node", node))
			Expect(labels).To(HaveKeyWithValue("pod", expectedPod))
		},
		Entry("before handover", nodeName, launcherPodName),
		Entry("after handover", "node2", "virt-launcher-vm1-target"),
	)

	DescribeTable("exports the histogram with an empty pod label when the launcher is unavailable", func(change func()) {
		change()
		families := collect()
		Expect(families).To(HaveLen(1))
		Expect(families[0].GetName()).To(Equal(blockIOLatencyMetricName))
		Expect(families[0].GetMetric()).To(HaveLen(1))
		metric := families[0].GetMetric()[0]
		labels := labelsOf(metric)
		Expect(labels).To(HaveKeyWithValue("pod", ""))
		Expect(labels).To(HaveKeyWithValue("disk", volumeName))
		Expect(labels).To(HaveKeyWithValue("persistentvolumeclaim", claimName))
		Expect(metric.GetHistogram().GetSampleCount()).To(Equal(uint64(6)))
		Expect(metric.GetHistogram().GetSampleSum()).To(Equal(1.0))
	},
		Entry("informer not initialized", func() { metrics.SetStores(nil, nil) }),
		Entry("launcher pod not cached", func() { Expect(podIndexer.Delete(launcherPod)).To(Succeed()) }),
		Entry("a hotplug attachment pod belongs to the same VMI", func() {
			launcherPod.Labels[k6tv1.AppLabel] = "hotplug"
			Expect(podIndexer.Update(launcherPod)).To(Succeed())
		}),
		Entry("launcher pod has stopped", func() {
			launcherPod.Status.Phase = k8sv1.PodSucceeded
			Expect(podIndexer.Update(launcherPod)).To(Succeed())
		}),
		Entry("launcher pod belongs to another VMI", func() {
			launcherPod.Labels[k6tv1.CreatedByLabel] = "another-vmi"
			Expect(podIndexer.Update(launcherPod)).To(Succeed())
		}),
	)

	DescribeTable("should skip histograms with missing data", func(change func(*DomainStatsBlock)) {
		change(&stats.DomainStats.Block[0])
		Expect(collect()).To(BeEmpty())
	},
		Entry("volume metadata unavailable", func(block *DomainStatsBlock) {
			block.Alias = ""
			vmi.Status.VolumeStatus = nil
		}),
		Entry("missing alias and no matching device target", func(block *DomainStatsBlock) {
			block.Alias = ""
			block.Name = "vdb"
		}),
		Entry("histogram without a matching total time", func(block *DomainStatsBlock) {
			block.RdTimesSet = false
		}),
		Entry("total time without a histogram", func(block *DomainStatsBlock) {
			block.LatencyHistograms.Read = nil
		}),
	)
})
