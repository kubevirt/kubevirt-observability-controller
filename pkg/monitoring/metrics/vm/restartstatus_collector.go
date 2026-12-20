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

package vm

import (
	"github.com/rhobs/operator-observability-toolkit/pkg/operatormetrics"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/tools/cache"
	k6tv1 "kubevirt.io/api/core/v1"

	"github.com/kubevirt/kubevirt-observability-controller/pkg/monitoring/groups"
	"github.com/kubevirt/kubevirt-observability-controller/pkg/monitoring/metrics/internal/inventory"
)

// NewVMRestartStatusCollector collects VM restart-required metrics from the current informer store.
func NewVMRestartStatusCollector(getStore func() cache.Store) operatormetrics.Collector {
	return inventory.NewCollector([]operatormetrics.Metric{
		vmRestartRequired,
	}, getStore, reportVMRestartStatus)
}

var vmRestartRequired = operatormetrics.NewGaugeVec(
	operatormetrics.MetricOpts{
		Name:        "kubevirt_vm_restart_required",
		ExtraFields: groups.Tag(groups.VMConditions),
		Help:        "Indicates whether a VirtualMachine requires a restart to apply pending configuration changes.",
	},
	[]string{"namespace", "name"},
)

func reportVMRestartStatus(vms []*k6tv1.VirtualMachine) []operatormetrics.CollectorResult {
	results := make([]operatormetrics.CollectorResult, 0, len(vms))
	for _, vm := range vms {
		results = append(results, operatormetrics.CollectorResult{
			Metric: vmRestartRequired,
			Labels: []string{vm.Namespace, vm.Name},
			Value:  inventory.BoolGaugeValue(isRestartRequired(vm)),
		})
	}
	return results
}

func isRestartRequired(vm *k6tv1.VirtualMachine) bool {
	for _, c := range vm.Status.Conditions {
		if c.Type == k6tv1.VirtualMachineRestartRequired {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}
