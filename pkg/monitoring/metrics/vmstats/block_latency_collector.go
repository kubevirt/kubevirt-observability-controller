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
	"github.com/rhobs/operator-observability-toolkit/pkg/operatormetrics"
	k6tv1 "kubevirt.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/kubevirt/kubevirt-observability-controller/pkg/monitoring/groups"
	"github.com/kubevirt/kubevirt-observability-controller/pkg/monitoring/metrics"
)

type latencyOperation struct {
	name         string
	histogram    *Histogram
	totalTimeSet bool
	totalTime    uint64
}

const (
	blockIOLatencyMetricName = "kubevirt_vmi_storage_io_latency_seconds"
	blockIOLatencyMetricHelp = "I/O latency distribution for block devices."
	readOperation            = "read"
	writeOperation           = "write"
	flushOperation           = "flush"
)

var (
	blockLatencyLog = ctrl.Log.WithName("vmstats-block-latency")

	blockIOLatencyMetric = operatormetrics.NewHistogram(operatormetrics.MetricOpts{
		Name:        blockIOLatencyMetricName,
		ExtraFields: groups.Tag(groups.VMIStorageLatency),
		Help:        blockIOLatencyMetricHelp,
	}, prometheus.HistogramOpts{})

	blockIOLatencyDesc = prometheus.NewDesc(
		blockIOLatencyMetricName,
		blockIOLatencyMetricHelp,
		[]string{"namespace", "name", "node", "pod", "disk", "persistentvolumeclaim", "operation"},
		nil,
	)
)

type blockLatencyCollector struct {
	cache *StatsCache
}

var _ prometheus.Collector = &blockLatencyCollector{}

func newBlockLatencyCollector(cache *StatsCache) *blockLatencyCollector {
	return &blockLatencyCollector{
		cache: cache,
	}
}

func (c *blockLatencyCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- blockIOLatencyDesc
}

func (c *blockLatencyCollector) Collect(ch chan<- prometheus.Metric) {
	if c.cache == nil {
		return
	}

	for _, entry := range c.cache.List() {
		if entry == nil || entry.VMI == nil || entry.Stats == nil {
			continue
		}

		report := NewVMIReport(entry.VMI, entry.Stats)
		collectBlockLatencyHistograms(report, ch)
	}
}

func collectBlockLatencyHistograms(
	report *VMIReport,
	ch chan<- prometheus.Metric,
) {
	if report == nil || report.VMI == nil || report.Stats == nil {
		return
	}

	pod := metrics.GetVMIPod(report.VMI)

	for _, block := range report.Stats.DomainStats.Block {
		if !block.NameSet {
			continue
		}

		disk, pvc := blockLatencyDiskLabels(report.VMI, &block)
		if disk == "" {
			continue
		}

		operations := getLatencyOperations(&block)

		for _, operation := range operations {
			if operation.histogram == nil ||
				!operation.totalTimeSet {
				continue
			}

			buckets := convertLatencyHistogram(operation.histogram)

			metric, err := prometheus.NewConstHistogram(
				blockIOLatencyDesc,
				operation.histogram.Count,
				nanosecondsToSeconds(operation.totalTime),
				buckets,
				report.VMI.Namespace,
				report.VMI.Name,
				report.VMI.Status.NodeName,
				pod,
				disk,
				pvc,
				operation.name,
			)

			if err != nil {
				blockLatencyLog.Error(
					err,
					"failed to create block I/O latency histogram",
					"namespace", report.VMI.Namespace,
					"name", report.VMI.Name,
					"disk", disk,
					"operation", operation.name,
				)
				continue
			}

			ch <- metric
		}
	}
}

// virt-launcher reports the volume name as the block alias. Use the device
// target only when the alias is missing. Volume status supplies the PVC name.
func blockLatencyDiskLabels(vmi *k6tv1.VirtualMachineInstance, block *DomainStatsBlock) (string, string) {
	for _, volume := range vmi.Status.VolumeStatus {
		if block.Alias != "" && volume.Name != block.Alias {
			continue
		}
		if block.Alias == "" && volume.Target != block.Name {
			continue
		}
		pvc := ""
		if volume.PersistentVolumeClaimInfo != nil {
			pvc = volume.PersistentVolumeClaimInfo.ClaimName
		}
		return volume.Name, pvc
	}
	return block.Alias, ""
}

func getLatencyOperations(block *DomainStatsBlock) []latencyOperation {
	return []latencyOperation{
		{
			name:         readOperation,
			histogram:    block.LatencyHistograms.Read,
			totalTimeSet: block.RdTimesSet,
			totalTime:    block.RdTimes,
		},
		{
			name:         writeOperation,
			histogram:    block.LatencyHistograms.Write,
			totalTimeSet: block.WrTimesSet,
			totalTime:    block.WrTimes,
		},
		{
			name:         flushOperation,
			histogram:    block.LatencyHistograms.Flush,
			totalTimeSet: block.FlTimesSet,
			totalTime:    block.FlTimes,
		},
	}
}

func convertLatencyHistogram(
	histogram *Histogram,
) map[float64]uint64 {
	buckets := make(map[float64]uint64, len(histogram.Buckets))

	for _, bucket := range histogram.Buckets {
		buckets[nanosecondsToSeconds(bucket.UpperBound)] = bucket.CumulativeCount
	}

	return buckets
}
