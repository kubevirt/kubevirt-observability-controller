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
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/rhobs/operator-observability-toolkit/pkg/operatormetrics"
)

// CustomCollector combines metric metadata with a Prometheus collector that
// supplies pre-aggregated samples instead of the metadata metric's collector.
type CustomCollector struct {
	operatormetrics.Metric
	Collector prometheus.Collector
}

var _ operatormetrics.Metric = CustomCollector{}

// GetCollector returns the collector supplying the metric's samples.
func (c CustomCollector) GetCollector() prometheus.Collector {
	return c.Collector
}

// RegisterCustomCollectors registers custom collectors and their metadata with
// the toolkit while respecting the metrics allowlist. A nil allowlist enables
// all collectors. An empty non-nil allowlist disables all collectors.
func RegisterCustomCollectors(allowlist map[string]bool, collectors ...CustomCollector) error {
	for _, collector := range collectors {
		if collector.Metric == nil {
			return fmt.Errorf("custom collector metric metadata cannot be nil")
		}
		name := collector.GetOpts().Name
		if name == "" {
			return fmt.Errorf("custom collector metric name cannot be empty")
		}
		if collector.Collector == nil {
			return fmt.Errorf("custom collector for metric %q is nil", name)
		}

		metricList := []operatormetrics.Metric{collector}
		if allowlist != nil && !allowlist[name] {
			if err := operatormetrics.UnregisterMetrics(metricList); err != nil {
				return fmt.Errorf("unregistering custom collector for metric %q: %w", name, err)
			}
			continue
		}

		if err := operatormetrics.RegisterMetrics(metricList); err != nil {
			return fmt.Errorf("registering custom collector for metric %q: %w", name, err)
		}
	}
	return nil
}
