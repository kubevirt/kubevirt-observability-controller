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
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k6tv1 "kubevirt.io/api/core/v1"
)

var _ = Describe("VM Restart Status Collector", func() {
	newVM := func(conditions []k6tv1.VirtualMachineCondition) *k6tv1.VirtualMachine {
		return &k6tv1.VirtualMachine{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "test-vm",
				Namespace: "ns-1",
			},
			Status: k6tv1.VirtualMachineStatus{
				Conditions: conditions,
			},
		}
	}

	It("should emit no series when there are no VMs", func() {
		Expect(reportVMRestartStatus(nil)).To(BeEmpty())
		Expect(reportVMRestartStatus([]*k6tv1.VirtualMachine{})).To(BeEmpty())
	})

	It("should emit 1 when RestartRequired condition is True", func() {
		vm := newVM([]k6tv1.VirtualMachineCondition{
			{
				Type:   k6tv1.VirtualMachineRestartRequired,
				Status: corev1.ConditionTrue,
			},
		})

		results := reportVMRestartStatus([]*k6tv1.VirtualMachine{vm})
		Expect(results).To(HaveLen(1))
		Expect(results[0].Metric.GetOpts().Name).To(Equal("kubevirt_vm_restart_required"))
		Expect(results[0].Labels).To(Equal([]string{"ns-1", "test-vm"}))
		Expect(results[0].Value).To(Equal(1.0))
	})

	It("should emit 0 when RestartRequired condition is False", func() {
		vm := newVM([]k6tv1.VirtualMachineCondition{
			{
				Type:   k6tv1.VirtualMachineRestartRequired,
				Status: corev1.ConditionFalse,
			},
		})

		results := reportVMRestartStatus([]*k6tv1.VirtualMachine{vm})
		Expect(results).To(HaveLen(1))
		Expect(results[0].Labels).To(Equal([]string{"ns-1", "test-vm"}))
		Expect(results[0].Value).To(Equal(0.0))
	})

	It("should emit 0 when RestartRequired condition is absent", func() {
		vm := newVM([]k6tv1.VirtualMachineCondition{})

		results := reportVMRestartStatus([]*k6tv1.VirtualMachine{vm})
		Expect(results).To(HaveLen(1))
		Expect(results[0].Labels).To(Equal([]string{"ns-1", "test-vm"}))
		Expect(results[0].Value).To(Equal(0.0))
	})

	It("should emit one result per VM with correct values", func() {
		vm1 := newVM([]k6tv1.VirtualMachineCondition{
			{Type: k6tv1.VirtualMachineRestartRequired, Status: corev1.ConditionTrue},
		})
		vm1.Name = "vm-1"

		vm2 := newVM([]k6tv1.VirtualMachineCondition{})
		vm2.Name = "vm-2"

		results := reportVMRestartStatus([]*k6tv1.VirtualMachine{vm1, vm2})
		Expect(results).To(HaveLen(2))
		Expect(results[0].Labels).To(Equal([]string{"ns-1", "vm-1"}))
		Expect(results[0].Value).To(Equal(1.0))
		Expect(results[1].Labels).To(Equal([]string{"ns-1", "vm-2"}))
		Expect(results[1].Value).To(Equal(0.0))
	})
})
