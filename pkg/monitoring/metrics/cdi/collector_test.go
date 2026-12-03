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
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	k8sv1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
)

var _ = Describe("CDI PVC Stats Collector", func() {
	const testNamespace = "ns-1"

	newPVC := func(name, uid string) *k8sv1.PersistentVolumeClaim {
		return &k8sv1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{
				Name:        name,
				Namespace:   testNamespace,
				UID:         types.UID(uid),
				Annotations: map[string]string{},
				Labels:      map[string]string{},
			},
			Spec: k8sv1.PersistentVolumeClaimSpec{
				StorageClassName: ptr.To("sc-1"),
			},
		}
	}

	// CDI stamps its installer labels on the claims it manages itself.
	stampCDILabels := func(pvc *k8sv1.PersistentVolumeClaim) {
		pvc.Labels[veleroExcludeLabel] = "true"
		pvc.Labels[managedByLabel] = cdiControllerValue
	}

	controllerRef := func(kind, name, uid string) metav1.OwnerReference {
		controller := true
		return metav1.OwnerReference{
			APIVersion: "v1",
			Kind:       kind,
			Name:       name,
			UID:        types.UID(uid),
			Controller: &controller,
		}
	}

	It("should emit no series when there are no claims", func() {
		Expect(reportPVCStats(nil)).To(BeEmpty())
		Expect(reportPVCStats([]*k8sv1.PersistentVolumeClaim{})).To(BeEmpty())
	})

	It("should emit one series per sizing source", func() {
		pvc := newPVC("pvc-1", "uid-1")
		pvc.Annotations[annOriginalRequestedSizeBytes] = "1073741824"
		pvc.Annotations[annFsOverheadBytes] = "214748365"
		pvc.Status.Capacity = k8sv1.ResourceList{
			k8sv1.ResourceStorage: resource.MustParse("2Gi"),
		}

		results := reportPVCStats([]*k8sv1.PersistentVolumeClaim{pvc})
		Expect(results).To(HaveLen(3))
		Expect(results[0].Metric.GetOpts().Name).To(Equal("kubevirt_cdi_pvc_original_requested_size_bytes"))
		Expect(results[0].Value).To(Equal(1073741824.0))
		Expect(results[1].Metric.GetOpts().Name).To(Equal("kubevirt_cdi_pvc_filesystem_overhead_bytes"))
		Expect(results[1].Value).To(Equal(214748365.0))
		Expect(results[2].Metric.GetOpts().Name).To(Equal("kubevirt_cdi_pvc_allocated_size_bytes"))
		Expect(results[2].Value).To(Equal(2147483648.0))
		for _, r := range results {
			Expect(r.Labels).To(Equal([]string{testNamespace, "pvc-1", "uid-1", "sc-1"}))
		}
	})

	It("should skip claims without the sizing annotations", func() {
		pvc := newPVC("pvc-1", "uid-1")
		pvc.Status.Capacity = k8sv1.ResourceList{
			k8sv1.ResourceStorage: resource.MustParse("2Gi"),
		}

		Expect(reportPVCStats([]*k8sv1.PersistentVolumeClaim{pvc})).To(BeEmpty())
	})

	It("should emit an empty storageclass label for claims without one", func() {
		pvc := newPVC("pvc-1", "uid-1")
		pvc.Spec.StorageClassName = nil
		pvc.Annotations[annOriginalRequestedSizeBytes] = "100"

		results := reportPVCStats([]*k8sv1.PersistentVolumeClaim{pvc})
		Expect(results).To(HaveLen(1))
		Expect(results[0].Labels).To(Equal([]string{testNamespace, "pvc-1", "uid-1", ""}))
	})

	It("should emit the overhead series as zero for block mode claims", func() {
		pvc := newPVC("pvc-1", "uid-1")
		pvc.Annotations[annOriginalRequestedSizeBytes] = "1073741824"
		pvc.Annotations[annFsOverheadBytes] = "0"

		results := reportPVCStats([]*k8sv1.PersistentVolumeClaim{pvc})
		Expect(results).To(HaveLen(2))
		Expect(results[1].Metric.GetOpts().Name).To(Equal("kubevirt_cdi_pvc_filesystem_overhead_bytes"))
		Expect(results[1].Value).To(Equal(0.0))
	})

	It("should skip a malformed annotation but keep the parseable ones", func() {
		pvc := newPVC("pvc-1", "uid-1")
		pvc.Annotations[annOriginalRequestedSizeBytes] = "not-a-number"
		pvc.Annotations[annFsOverheadBytes] = "214748365"

		results := reportPVCStats([]*k8sv1.PersistentVolumeClaim{pvc})
		Expect(results).To(HaveLen(1))
		Expect(results[0].Metric.GetOpts().Name).To(Equal("kubevirt_cdi_pvc_filesystem_overhead_bytes"))
	})

	It("should keep the allocated series when a sizing annotation is malformed", func() {
		pvc := newPVC("pvc-1", "uid-1")
		pvc.Annotations[annOriginalRequestedSizeBytes] = "not-a-number"
		pvc.Status.Capacity = k8sv1.ResourceList{
			k8sv1.ResourceStorage: resource.MustParse("2Gi"),
		}

		results := reportPVCStats([]*k8sv1.PersistentVolumeClaim{pvc})
		Expect(results).To(HaveLen(1))
		Expect(results[0].Metric.GetOpts().Name).To(Equal("kubevirt_cdi_pvc_allocated_size_bytes"))
		Expect(results[0].Value).To(Equal(2147483648.0))
	})

	It("should skip the allocated series while the claim has no capacity", func() {
		pvc := newPVC("pvc-1", "uid-1")
		pvc.Annotations[annOriginalRequestedSizeBytes] = "1073741824"

		results := reportPVCStats([]*k8sv1.PersistentVolumeClaim{pvc})
		Expect(results).To(HaveLen(1))
		Expect(results[0].Metric.GetOpts().Name).To(Equal("kubevirt_cdi_pvc_original_requested_size_bytes"))
	})

	DescribeTable("should skip CDI intermediate claims",
		func(pvc *k8sv1.PersistentVolumeClaim) {
			pvc.Annotations[annOriginalRequestedSizeBytes] = "1073741824"
			pvc.Annotations[annFsOverheadBytes] = "214748365"

			Expect(reportPVCStats([]*k8sv1.PersistentVolumeClaim{pvc})).To(BeEmpty())
		},
		Entry("smart-clone staging claim",
			func() *k8sv1.PersistentVolumeClaim {
				pvc := newPVC("tmp-pvc-uid-1", "uid-tmp")
				pvc.Annotations[annPopulatorKind] = volumeCloneSource
				return pvc
			}()),
		Entry("smart-clone source staging claim",
			func() *k8sv1.PersistentVolumeClaim {
				pvc := newPVC("tmp-source-pvc-uid-1", "uid-tmp")
				pvc.Annotations[annPopulatorKind] = volumeCloneSource
				return pvc
			}()),
		Entry("snapshot host-assisted fallback claim",
			func() *k8sv1.PersistentVolumeClaim {
				pvc := newPVC("uid-1-host-assisted-source-pvc", "uid-fallback")
				pvc.Labels[cdiComponentLabel] = cloneFallbackValue
				return pvc
			}()),
		Entry("populator prime claim",
			func() *k8sv1.PersistentVolumeClaim {
				pvc := newPVC("prime-uid-target", "uid-prime")
				stampCDILabels(pvc)
				pvc.OwnerReferences = []metav1.OwnerReference{
					controllerRef("PersistentVolumeClaim", "pvc-target", "uid-target"),
				}
				return pvc
			}()),
		Entry("scratch claim owned by an importer pod",
			func() *k8sv1.PersistentVolumeClaim {
				pvc := newPVC("pvc-1-scratch", "uid-scratch")
				stampCDILabels(pvc)
				pvc.OwnerReferences = []metav1.OwnerReference{
					controllerRef("Pod", "importer-pvc-1", "uid-pod"),
				}
				return pvc
			}()),
		Entry("scratch claim owned by an upload pod",
			func() *k8sv1.PersistentVolumeClaim {
				pvc := newPVC("pvc-1-scratch", "uid-scratch")
				stampCDILabels(pvc)
				pvc.OwnerReferences = []metav1.OwnerReference{
					controllerRef("Pod", "cd-upload-pvc-1", "uid-pod"),
				}
				return pvc
			}()),
	)

	DescribeTable("should keep claims that only look like CDI intermediates",
		func(pvc *k8sv1.PersistentVolumeClaim, wantLen int) {
			pvc.Annotations[annOriginalRequestedSizeBytes] = "1073741824"

			results := reportPVCStats([]*k8sv1.PersistentVolumeClaim{pvc})
			Expect(results).To(HaveLen(wantLen))
			Expect(results[0].Labels).To(ContainElement(pvc.Name))
		},
		Entry("backup-excluded claim owned by a user deployment",
			func() *k8sv1.PersistentVolumeClaim {
				pvc := newPVC("pvc-1", "uid-1")
				stampCDILabels(pvc)
				pvc.OwnerReferences = []metav1.OwnerReference{
					controllerRef("Deployment", "user-app", "uid-app"),
				}
				return pvc
			}(), 1),
		Entry("prime-named claim whose owner UID does not match",
			func() *k8sv1.PersistentVolumeClaim {
				pvc := newPVC("prime-uid-other", "uid-1")
				stampCDILabels(pvc)
				pvc.OwnerReferences = []metav1.OwnerReference{
					controllerRef("PersistentVolumeClaim", "pvc-target", "uid-target"),
				}
				return pvc
			}(), 1),
		Entry("scratch-suffixed claim owned by an unrelated pod",
			func() *k8sv1.PersistentVolumeClaim {
				pvc := newPVC("pvc-1-scratch", "uid-1")
				stampCDILabels(pvc)
				pvc.OwnerReferences = []metav1.OwnerReference{
					controllerRef("Pod", "user-pod", "uid-pod"),
				}
				return pvc
			}(), 1),
	)
})
