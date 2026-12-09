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
	"fmt"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k6tv1 "kubevirt.io/api/core/v1"

	"github.com/kubevirt/kubevirt-observability-controller/pkg/monitoring/metrics"
)

// The guest agent still reports driver-date; the metric ignores it.
func device(name, version string, deviceID int64) string {
	return fmt.Sprintf(
		`{"driver-date":1651363200000000000,"driver-name":%q,"driver-version":%q,`+
			`"id":{"device-id":%d,"vendor-id":6900,"type":"pci"}}`,
		name, version, deviceID)
}

func devicesPayload(devices ...string) string {
	return `{"return":[` + strings.Join(devices, ",") + `]}`
}

var _ = Describe("Guest Metrics", func() {
	var report *VMIReport

	BeforeEach(func() {
		vmi := &k6tv1.VirtualMachineInstance{
			ObjectMeta: metav1.ObjectMeta{Name: "vm1", Namespace: "ns1"},
			Status: k6tv1.VirtualMachineInstanceStatus{
				NodeName:    "node1",
				GuestOSInfo: k6tv1.VirtualMachineInstanceGuestOSInfo{VersionID: "2022"},
			},
		}
		report = NewVMIReport(vmi, &VMStats{})
	})

	It("should return empty when no guest agent data", func() {
		Expect(collectGuestMetrics(report)).To(BeEmpty())
	})

	It("should parse GuestGetHostName", func() {
		report.Stats.GuestGetHostName = `{"return":{"host-name":"myhost"}}`
		results := collectGuestMetrics(report)

		var found bool
		for _, r := range results {
			if r.Metric.GetOpts().Name == "kubevirt_vmi_guest_hostname" {
				found = true
				Expect(r.ConstLabels).To(HaveKeyWithValue("hostname", "myhost"))
			}
		}
		Expect(found).To(BeTrue())
	})

	It("should parse GuestGetTimezone", func() {
		report.Stats.GuestGetTimezone = `{"return":{"zone":"UTC","offset":0}}`
		results := collectGuestMetrics(report)

		var found bool
		for _, r := range results {
			if r.Metric.GetOpts().Name == "kubevirt_vmi_guest_timezone" {
				found = true
				Expect(r.ConstLabels).To(HaveKeyWithValue("timezone", "UTC"))
			}
		}
		Expect(found).To(BeTrue())
	})

	It("should parse GuestGetUsers and count them", func() {
		report.Stats.GuestGetUsers = `{"return":[{"user":"root"},{"user":"testuser"}]}`
		results := collectGuestMetrics(report)

		var found bool
		for _, r := range results {
			if r.Metric.GetOpts().Name == "kubevirt_vmi_guest_user_count" {
				found = true
				Expect(r.Value).To(Equal(2.0))
			}
		}
		Expect(found).To(BeTrue())
	})

	It("should parse GuestGetFsInfo into filesystem metrics", func() {
		report.Stats.GuestGetFsInfo = `{"return":[{"name":"vda1","mountpoint":"/",` +
			`"type":"ext4","used-bytes":123,"total-bytes":456}]}`
		results := collectGuestMetrics(report)

		var gotCapacity, gotUsed bool
		for _, r := range results {
			switch r.Metric.GetOpts().Name {
			case "kubevirt_vmi_filesystem_capacity_bytes":
				gotCapacity = true
				Expect(r.Value).To(Equal(456.0))
				Expect(r.ConstLabels).To(HaveKeyWithValue("disk_name", "vda1"))
				Expect(r.ConstLabels).To(HaveKeyWithValue("mount_point", "/"))
				Expect(r.ConstLabels).To(HaveKeyWithValue("file_system_type", "ext4"))
			case "kubevirt_vmi_filesystem_used_bytes":
				gotUsed = true
				Expect(r.Value).To(Equal(123.0))
			}
		}
		Expect(gotCapacity).To(BeTrue())
		Expect(gotUsed).To(BeTrue())
	})

	It("should parse GuestGetBootTime", func() {
		report.Stats.GuestGetBootTime = `{"return":1765102848}`
		results := collectGuestMetrics(report)

		var found bool
		for _, r := range results {
			if r.Metric.GetOpts().Name == "kubevirt_vmi_guest_boot_time_seconds" {
				found = true
				Expect(r.Value).To(Equal(1765102848.0))
			}
		}
		Expect(found).To(BeTrue())
	})

	It("should not emit guest boot time when the payload is not a number", func() {
		report.Stats.GuestGetBootTime = `{"return":{"btime":"oops"}}`

		var found bool
		for _, r := range collectGuestMetrics(report) {
			if r.Metric.GetOpts().Name == "kubevirt_vmi_guest_boot_time_seconds" {
				found = true
			}
		}
		Expect(found).To(BeFalse())
	})

	It("should parse GuestGetDevices", func() {
		report.Stats.GuestGetDevices = devicesPayload(
			device("Red Hat VirtIO SCSI controller", "100.85.104.20800", 4162),
		)

		results := collectGuestDevices(report)

		Expect(results).To(HaveLen(1))
		Expect(results[0].Value).To(Equal(20800.0))
		labels := results[0].ConstLabels
		Expect(labels).To(HaveKeyWithValue("driver_name", "Red Hat VirtIO SCSI controller"))
		Expect(labels).To(HaveKeyWithValue("driver_version", "100.85.104.20800"))
		Expect(labels).To(HaveKeyWithValue("device_id", "1042"))
		Expect(labels).To(HaveKeyWithValue("guest_os_version_id", "2022"))
		Expect(labels).ToNot(HaveKey("vendor_id"))
		Expect(labels).ToNot(HaveKey("device_type"))
	})

	It("should report a device id the guest did not report as none", func() {
		report.Stats.GuestGetDevices =
			`{"return":[{"driver-name":"VirtIO Balloon Driver","driver-version":"100.85.104.20800"}]}`

		results := collectGuestDevices(report)
		Expect(results).To(HaveLen(1))

		labels := results[0].ConstLabels
		Expect(labels).To(HaveKeyWithValue("driver_name", "VirtIO Balloon Driver"))
		Expect(labels).To(HaveKeyWithValue("device_id", noneLabelValue))
	})

	It("should report a negative device id as none", func() {
		report.Stats.GuestGetDevices = devicesPayload(
			device("VirtIO Balloon Driver", "100.85.104.20800", -1),
		)

		results := collectGuestDevices(report)

		Expect(results).To(HaveLen(1))
		Expect(results[0].ConstLabels).To(HaveKeyWithValue("device_id", noneLabelValue))
	})

	It("should not emit duplicate series for devices reported twice", func() {
		scsi := device("Red Hat VirtIO SCSI controller", "100.103.104.29700", 4162)
		report.Stats.GuestGetDevices = devicesPayload(
			scsi,
			device("Red Hat VirtIO SCSI pass-through", "100.102.104.29500", 4168),
			scsi,
		)

		results := collectGuestDevices(report)

		Expect(results).To(HaveLen(2), "the repeated SCSI controller should be reported once")

		Expect(results[0].Value).To(Equal(29700.0))
		Expect(results[0].ConstLabels).To(HaveKeyWithValue("device_id", "1042"))

		Expect(results[1].Value).To(Equal(29500.0))
		Expect(results[1].ConstLabels).To(HaveKeyWithValue("device_id", "1048"))
	})

	It("should keep distinct devices that differ only by device id", func() {
		report.Stats.GuestGetDevices = devicesPayload(
			device("Red Hat VirtIO SCSI controller", "100.103.104.29700", 4100),
			device("Red Hat VirtIO SCSI controller", "100.103.104.29700", 4162),
		)

		Expect(collectGuestDevices(report)).To(HaveLen(2))
	})

	DescribeTable("should label a device the way the drivers config normalizes the same id",
		func(reported int64, written string) {
			report.Stats.GuestGetDevices = devicesPayload(
				device("Red Hat VirtIO Ethernet Adapter", "100.101.104.28200", reported),
			)

			results := collectGuestDevices(report)
			Expect(results).To(HaveLen(1))

			normalized, err := metrics.NormalizeDeviceID(written)
			Expect(err).ToNot(HaveOccurred())
			Expect(results[0].ConstLabels).To(HaveKeyWithValue("device_id", normalized))
		},
		Entry("all decimal digits", int64(4161), "1041"),
		Entry("hex letters, written lower case", int64(4170), "104a"),
		Entry("hex letters, written upper case", int64(4170), "104A"),
		Entry("written with a 0x prefix", int64(4170), "0x104a"),
		Entry("narrower than four digits", int64(65), "41"),
	)

	It("should keep device ids that collide only when truncated to uint16", func() {
		report.Stats.GuestGetDevices = devicesPayload(
			device("Red Hat VirtIO Ethernet Adapter", "100.101.104.28200", 4161),
			device("Red Hat VirtIO Ethernet Adapter", "100.101.104.28200", 69697),
		)

		results := collectGuestDevices(report)

		Expect(results).To(HaveLen(2))
		Expect(results[0].ConstLabels).To(HaveKeyWithValue("device_id", "1041"))
		Expect(results[1].ConstLabels).To(HaveKeyWithValue("device_id", "11041"))
	})

	It("should skip devices whose driver version has no build number", func() {
		report.Stats.GuestGetDevices = `{"return":[
		 {"driver-name":"VirtIO Input Driver","driver-version":"1","id":{"device-id":4178}},
		 {"driver-name":"VirtIO Balloon Driver","id":{"device-id":4165}},
		 {"driver-name":"VirtIO Serial Driver","driver-version":"100.100.104","id":{"device-id":4163}},
		 {"driver-name":"VirtIO RNG Driver","driver-version":"100.100.104.27100.1","id":{"device-id":4133}},
		 {"driver-name":"VirtIO SCSI Driver","driver-version":"100.100.104.70000","id":{"device-id":4162}}
		]}`

		Expect(collectGuestDevices(report)).To(BeEmpty())
	})

	It("should include GuestGetDevices in the collected guest metrics", func() {
		report.Stats.GuestGetDevices = devicesPayload(
			device("VirtIO Serial Driver", "100.100.104.27100", 4163),
		)

		results := collectGuestMetrics(report)
		names := make([]string, 0, len(results))
		for _, r := range results {
			names = append(names, r.Metric.GetOpts().Name)
		}
		Expect(names).To(ContainElement("kubevirt_vmi_guest_device_driver_build_number"))
	})

	It("should skip malformed GuestGetDevices JSON gracefully", func() {
		report.Stats.GuestGetDevices = `{"return":{"not":"an array"}}`
		Expect(collectGuestDevices(report)).To(BeEmpty())

		report.Stats.GuestGetDevices = `[{invalid json`
		Expect(collectGuestDevices(report)).To(BeEmpty())
	})
})
