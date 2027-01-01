// Copyright 2015 The Prometheus Authors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

//go:build !nomdadm

package collector

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/prometheus/procfs/sysfs"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/procfs"
)

type mdadmCollector struct {
	config *NodeCollectorConfig
	logger *slog.Logger
}

func init() {
	registerCollector("mdadm", defaultEnabled, NewMdadmCollector)
}

// NewMdadmCollector returns a new Collector exposing raid statistics.
func NewMdadmCollector(config *NodeCollectorConfig, logger *slog.Logger) (Collector, error) {
	return &mdadmCollector{
		config: config,
		logger: logger,
	}, nil
}

var (
	activeDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "md", "state"),
		"Indicates the state of md-device.",
		[]string{"device"},
		prometheus.Labels{"state": "active"},
	)
	inActiveDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "md", "state"),
		"Indicates the state of md-device.",
		[]string{"device"},
		prometheus.Labels{"state": "inactive"},
	)
	recoveringDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "md", "state"),
		"Indicates the state of md-device.",
		[]string{"device"},
		prometheus.Labels{"state": "recovering"},
	)
	resyncDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "md", "state"),
		"Indicates the state of md-device.",
		[]string{"device"},
		prometheus.Labels{"state": "resync"},
	)
	checkDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "md", "state"),
		"Indicates the state of md-device.",
		[]string{"device"},
		prometheus.Labels{"state": "check"},
	)

	disksDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "md", "disks"),
		"Number of active/failed/spare disks of device.",
		[]string{"device", "state"},
		nil,
	)

	disksTotalDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "md", "disks_required"),
		"Total number of disks of device.",
		[]string{"device"},
		nil,
	)

	blocksTotalDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "md", "blocks"),
		"Total number of blocks on device.",
		[]string{"device"},
		nil,
	)

	blocksSyncedDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "md", "blocks_synced"),
		"Number of blocks synced on device.",
		[]string{"device"},
		nil,
	)

	mdraidDisks = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "md", "raid_disks"),
		"Number of raid disks on device.",
		[]string{"device"},
		nil,
	)

	mdraidDegradedDisksDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "md", "degraded"),
		"Number of degraded disks on device.",
		[]string{"device"},
		nil,
	)

	mdraidMismatchSectorsDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "md", "mismatch_sectors"),
		"Number of mismatched sectors found by the last sync action. Restarts at 0 with each new scrub.",
		[]string{"device"},
		nil,
	)

	mdraidLastSyncActionDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "md", "last_sync_action"),
		"Indicates the last sync action of md-device, the one that produced node_md_mismatch_sectors.",
		[]string{"device", "action"},
		nil,
	)

	mdraidComponentCorrectedReadErrorsDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "md", "component_corrected_read_errors_total"),
		"Approximate number of read errors that did not evict the component from the array.",
		[]string{"device", "component"},
		nil,
	)

	mdraidComponentBadBlockRangesDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "md", "component_bad_block_ranges"),
		"Number of known bad block ranges on the component. A minimum for long lists, which the kernel truncates. 0 can also mean that the bad block log is disabled.",
		[]string{"device", "component"},
		nil,
	)

	mdraidComponentBadBlockSectorsDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "md", "component_bad_block_sectors"),
		"Number of sectors in the known bad block ranges on the component. A minimum for long lists, which the kernel truncates. 0 can also mean that the bad block log is disabled.",
		[]string{"device", "component"},
		nil,
	)

	mdraidComponentStateDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "md", "component_state"),
		"Indicates the state flags of the component.",
		[]string{"device", "component", "state"},
		nil,
	)

	// Sync actions that the kernel reports in last_sync_action.
	mdraidSyncActions = []string{"resync", "recover", "check", "repair", "reshape", "frozen", "idle"}

	// Component state flags to export. The kernel documentation spells write_mostly as
	// writemostly, but the state file contains write_mostly.
	mdraidComponentStates = []string{
		"faulty", "in_sync", "write_mostly", "blocked", "spare", "write_error", "want_replacement", "replacement",
	}
)

func (c *mdadmCollector) Update(ch chan<- prometheus.Metric) error {
	procFS, err := procfs.NewFS(*c.config.Path.ProcPath)
	if err != nil {
		return fmt.Errorf("failed to open procfs: %w", err)
	}

	mdStats, err := procFS.MDStat()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c.logger.Debug("Not collecting mdstat, file does not exist", "file", *c.config.Path.ProcPath)
			return ErrNoData
		}

		return fmt.Errorf("error parsing mdstatus: %w", err)
	}

	for _, mdStat := range mdStats {
		c.logger.Debug("collecting metrics for device", "device", mdStat.Name)

		stateVals := make(map[string]float64)
		stateVals[mdStat.ActivityState] = 1

		ch <- prometheus.MustNewConstMetric(
			disksTotalDesc,
			prometheus.GaugeValue,
			float64(mdStat.DisksTotal),
			mdStat.Name,
		)

		ch <- prometheus.MustNewConstMetric(
			disksDesc,
			prometheus.GaugeValue,
			float64(mdStat.DisksActive),
			mdStat.Name,
			"active",
		)
		ch <- prometheus.MustNewConstMetric(
			disksDesc,
			prometheus.GaugeValue,
			float64(mdStat.DisksFailed),
			mdStat.Name,
			"failed",
		)
		ch <- prometheus.MustNewConstMetric(
			disksDesc,
			prometheus.GaugeValue,
			float64(mdStat.DisksSpare),
			mdStat.Name,
			"spare",
		)
		ch <- prometheus.MustNewConstMetric(
			activeDesc,
			prometheus.GaugeValue,
			stateVals["active"],
			mdStat.Name,
		)

		ch <- prometheus.MustNewConstMetric(
			inActiveDesc,
			prometheus.GaugeValue,
			stateVals["inactive"],
			mdStat.Name,
		)

		ch <- prometheus.MustNewConstMetric(
			recoveringDesc,
			prometheus.GaugeValue,
			stateVals["recovering"],
			mdStat.Name,
		)

		ch <- prometheus.MustNewConstMetric(
			resyncDesc,
			prometheus.GaugeValue,
			stateVals["resyncing"],
			mdStat.Name,
		)

		ch <- prometheus.MustNewConstMetric(
			checkDesc,
			prometheus.GaugeValue,
			stateVals["checking"],
			mdStat.Name,
		)

		ch <- prometheus.MustNewConstMetric(
			blocksTotalDesc,
			prometheus.GaugeValue,
			float64(mdStat.BlocksTotal),
			mdStat.Name,
		)
		ch <- prometheus.MustNewConstMetric(
			blocksSyncedDesc,
			prometheus.GaugeValue,
			float64(mdStat.BlocksSynced),
			mdStat.Name,
		)
	}

	sysFS, err := sysfs.NewFS(*c.config.Path.SysPath)
	if err != nil {
		return fmt.Errorf("failed to open sysfs: %w", err)
	}
	mdraids, err := sysFS.Mdraids()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c.logger.Debug("Not collecting mdraids, file does not exist", "file", *c.config.Path.SysPath)
			return ErrNoData
		}

		return fmt.Errorf("error parsing mdraids: %w", err)
	}

	for _, mdraid := range mdraids {
		if mdraid.Disks != nil {
			ch <- prometheus.MustNewConstMetric(
				mdraidDisks,
				prometheus.GaugeValue,
				float64(*mdraid.Disks),
				mdraid.Device,
			)
		}
		ch <- prometheus.MustNewConstMetric(
			mdraidDegradedDisksDesc,
			prometheus.GaugeValue,
			float64(mdraid.DegradedDisks),
			mdraid.Device,
		)
		if mdraid.MismatchCount != nil {
			ch <- prometheus.MustNewConstMetric(
				mdraidMismatchSectorsDesc,
				prometheus.GaugeValue,
				float64(*mdraid.MismatchCount),
				mdraid.Device,
			)
		}
		if mdraid.LastSyncAction != "" {
			actionVals := map[string]float64{mdraid.LastSyncAction: 1}
			for _, action := range mdraidSyncActions {
				ch <- prometheus.MustNewConstMetric(
					mdraidLastSyncActionDesc,
					prometheus.GaugeValue,
					actionVals[action],
					mdraid.Device,
					action,
				)
			}
		}
		for _, component := range mdraid.Components {
			updateMdraidComponent(ch, mdraid.Device, component)
		}
	}

	return nil
}

func updateMdraidComponent(ch chan<- prometheus.Metric, device string, component sysfs.MdraidComponent) {
	stateVals := make(map[string]float64)
	for flag := range strings.SplitSeq(component.State, ",") {
		stateVals[flag] = 1
	}
	for _, state := range mdraidComponentStates {
		ch <- prometheus.MustNewConstMetric(
			mdraidComponentStateDesc,
			prometheus.GaugeValue,
			stateVals[state],
			device,
			component.Device,
			state,
		)
	}

	if component.Errors != nil {
		ch <- prometheus.MustNewConstMetric(
			mdraidComponentCorrectedReadErrorsDesc,
			prometheus.CounterValue,
			float64(*component.Errors),
			device,
			component.Device,
		)
	}

	if component.BadBlocks != nil {
		var sectors uint64
		for _, badBlock := range component.BadBlocks {
			sectors += badBlock.Length
		}
		ch <- prometheus.MustNewConstMetric(
			mdraidComponentBadBlockRangesDesc,
			prometheus.GaugeValue,
			float64(len(component.BadBlocks)),
			device,
			component.Device,
		)
		ch <- prometheus.MustNewConstMetric(
			mdraidComponentBadBlockSectorsDesc,
			prometheus.GaugeValue,
			float64(sectors),
			device,
			component.Device,
		)
	}
}
