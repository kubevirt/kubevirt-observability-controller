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

package cdi

import (
	"strconv"
	"strings"

	"github.com/rhobs/operator-observability-toolkit/pkg/operatormetrics"
	k8sv1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/cache"
	"k8s.io/utils/ptr"

	"github.com/kubevirt/kubevirt-observability-controller/pkg/monitoring/groups"
	"github.com/kubevirt/kubevirt-observability-controller/pkg/monitoring/metrics/internal/inventory"
)

// CDI records how it sized a claim in byte-count annotations (see the
// containerized-data-importer PVC mutation webhook and DataVolume
// controller); this collector turns them into gauges for the claims CDI
// manages.
const (
	annOriginalRequestedSizeBytes = "cdi.kubevirt.io/originalRequestedSizeBytes"
	annFsOverheadBytes            = "cdi.kubevirt.io/fsOverheadBytes"
)

// Markers CDI puts on claims that exist only while it populates another
// claim. They are inlined rather than imported from CDI's API, which is only
// an indirect dependency here.
const (
	annPopulatorKind   = "cdi.kubevirt.io/storage.populator.kind"
	volumeCloneSource  = "volume-clone-source-ref"
	cdiComponentLabel  = "cdi.kubevirt.io"
	cloneFallbackValue = "cdi-clone-from-snapshot-source-host-assisted-fallback-pvc"

	veleroExcludeLabel = "velero.io/exclude-from-backup"
	managedByLabel     = "app.kubernetes.io/managed-by"
	cdiControllerValue = "cdi-controller"

	primePrefix       = "prime-"
	scratchSuffix     = "-scratch"
	importerPodPrefix = "importer-"
	uploadPodPrefix   = "cd-upload-"
)

// NewPVCStatsCollector collects CDI PVC sizing metrics from the current
// informer store.
func NewPVCStatsCollector(getStore func() cache.Store) operatormetrics.Collector {
	return inventory.NewCollector([]operatormetrics.Metric{
		pvcOriginalRequestedSize,
		pvcFilesystemOverhead,
		pvcAllocatedSize,
	}, getStore, reportPVCStats)
}

var (
	pvcLabels = []string{"namespace", "persistentvolumeclaim", "uid", "storageclass"}

	pvcOriginalRequestedSize = operatormetrics.NewGaugeVec(
		operatormetrics.MetricOpts{
			Name:        "kubevirt_cdi_pvc_original_requested_size_bytes",
			ExtraFields: groups.Tag(groups.CDIStorage),
			Help: "Storage requested for the PVC before CDI applied its sizing, in bytes " +
				"(cdi.kubevirt.io/originalRequestedSizeBytes).",
		},
		pvcLabels,
	)

	pvcFilesystemOverhead = operatormetrics.NewGaugeVec(
		operatormetrics.MetricOpts{
			Name:        "kubevirt_cdi_pvc_filesystem_overhead_bytes",
			ExtraFields: groups.Tag(groups.CDIStorage),
			Help: "Filesystem overhead CDI added on top of the request, in bytes " +
				"(cdi.kubevirt.io/fsOverheadBytes). Zero for block mode claims.",
		},
		pvcLabels,
	)

	pvcAllocatedSize = operatormetrics.NewGaugeVec(
		operatormetrics.MetricOpts{
			Name:        "kubevirt_cdi_pvc_allocated_size_bytes",
			ExtraFields: groups.Tag(groups.CDIStorage),
			Help:        "Storage allocated to the PVC according to its status, in bytes.",
		},
		pvcLabels,
	)
)

func reportPVCStats(pvcs []*k8sv1.PersistentVolumeClaim) []operatormetrics.CollectorResult {
	results := make([]operatormetrics.CollectorResult, 0, len(pvcs))
	for _, pvc := range pvcs {
		results = appendPVCStats(results, pvc)
	}
	return results
}

// appendPVCStats appends one series per sizing source the claim carries.
// Only claims CDI sized carry the annotations, so everything else is skipped.
// A malformed value only drops its own series; the allocated size is read
// from the claim status and does not depend on the annotations.
func appendPVCStats(
	results []operatormetrics.CollectorResult, pvc *k8sv1.PersistentVolumeClaim,
) []operatormetrics.CollectorResult {
	rawRequested, hasRequested := pvc.Annotations[annOriginalRequestedSizeBytes]
	rawOverhead, hasOverhead := pvc.Annotations[annFsOverheadBytes]
	if !hasRequested && !hasOverhead {
		return results
	}
	if isCDIIntermediateClaim(pvc) {
		return results
	}

	labels := []string{
		pvc.Namespace,
		pvc.Name,
		string(pvc.UID),
		ptr.Deref(pvc.Spec.StorageClassName, ""),
	}

	if requested, ok := parseSize(rawRequested); hasRequested && ok {
		results = append(results, operatormetrics.CollectorResult{
			Metric: pvcOriginalRequestedSize, Value: requested, Labels: labels,
		})
	}
	if overhead, ok := parseSize(rawOverhead); hasOverhead && ok {
		results = append(results, operatormetrics.CollectorResult{
			Metric: pvcFilesystemOverhead, Value: overhead, Labels: labels,
		})
	}
	if capacity, ok := pvc.Status.Capacity[k8sv1.ResourceStorage]; ok && capacity.Sign() >= 0 {
		results = append(results, operatormetrics.CollectorResult{
			Metric: pvcAllocatedSize, Value: capacity.AsApproximateFloat64(), Labels: labels,
		})
	}
	return results
}

// parseSize parses a CDI byte-count annotation value. CDI writes plain
// non-negative decimal counts, not Kubernetes quantities; a value that does
// not parse means that series cannot be trusted, so it is skipped rather
// than clamped.
func parseSize(raw string) (float64, bool) {
	value, err := strconv.ParseUint(raw, 10, 63)
	if err != nil {
		return 0, false
	}
	return float64(value), true
}

// isCDIIntermediateClaim reports whether CDI created the claim as scratch
// space or as staging while populating another claim, rather than as a user
// workload's volume.
//
// Smart-clone staging claims are copies of the target claim, so they carry
// the sizing annotations too and are filtered out by their markers: CDI marks
// them, and the clone primes, with the clone populator kind, and marks
// host-assisted fallback sources restored from snapshots with the
// cdi.kubevirt.io component label.
//
// Prime and scratch claims do not copy the sizing annotations today. Their
// shape is checked anyway, so the filter keeps working if CDI ever starts
// propagating them: both are marked for backup exclusion and stamped with
// CDI's installer labels, which a user claim is unlikely to combine.
func isCDIIntermediateClaim(pvc *k8sv1.PersistentVolumeClaim) bool {
	if pvc.Annotations[annPopulatorKind] == volumeCloneSource {
		return true
	}
	if pvc.Labels[cdiComponentLabel] == cloneFallbackValue {
		return true
	}

	if pvc.Labels[veleroExcludeLabel] != "true" || pvc.Labels[managedByLabel] != cdiControllerValue {
		return false
	}
	owner := metav1.GetControllerOf(pvc)
	if owner == nil || owner.APIVersion != "v1" {
		return false
	}
	switch owner.Kind {
	case "PersistentVolumeClaim":
		// Populator prime claim, named after the target it belongs to.
		return pvc.Name == primePrefix+string(owner.UID)
	case "Pod":
		// Scratch claim, named after the claim it serves and owned by the
		// transfer pod.
		return strings.HasSuffix(pvc.Name, scratchSuffix) &&
			(strings.HasPrefix(owner.Name, importerPodPrefix) ||
				strings.HasPrefix(owner.Name, uploadPodPrefix))
	}
	return false
}
