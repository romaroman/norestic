package server

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/romaroman/norestic/internal/monitor"
)

func status(repos []monitor.Repository) (object, object, int) {
	healthy, failed, total := 0, 0, 0
	details, byID := object{}, object{}
	overall := "ok"
	active := []object{}
	if len(repos) == 0 {
		overall = "none"
	}
	for _, r := range repos {
		total += len(r.Snapshots)
		scan, check := r.Scan, r.Check
		if r.Active != "" {
			active = append(active, object{"repositoryId": r.ID, "repositoryName": r.Name, "type": strings.ToUpper(r.Active)})
			if r.Active == "scan" {
				scan = "IN_PROGRESS"
			}
			if r.Active == "check" {
				check = "IN_PROGRESS"
			}
		}
		var last any
		if len(r.History) > 0 {
			last = r.History[0].Time.Local().Format("2006-01-02 15:04")
		}
		byID[fmt.Sprint(r.ID)] = object{"scanStatus": scan, "checkStatus": check, "snapshotCount": len(r.Snapshots), "lastScanned": last}
		if r.Failed() {
			failed++
		} else if r.Scan == "SUCCESS" {
			healthy++
		} else {
			overall = "pending"
		}
		details["repository_"+r.Name] = object{
			"enabled": r.Enabled, "snapshotCount": len(r.Snapshots), "lastScanStatus": scan, "lastScanTime": timestamp(r.Scanned), "lastScanned": last,
			"checkEnabled": r.CheckMinutes > 0, "lastCheckStatus": check, "lastCheckTime": timestamp(r.Checked), "lastChecked": timestamp(r.Checked),
			"stale": r.Stale(), "retentionPolicyFulfilled": len(r.Warnings) == 0, "retentionPolicyViolations": r.Warnings,
		}
	}
	code, health := 200, "UP"
	if len(repos) == 0 {
		health = "UNKNOWN"
	}
	if len(active) > 0 {
		overall = "scanning"
	}
	if failed > 0 {
		code, health, overall = 503, "DOWN", "failed"
	}
	details["healthyRepositories"], details["unhealthyRepositories"] = healthy, failed
	details["totalRepositories"], details["totalCachedSnapshots"] = len(repos), total
	return object{"overallStatus": overall, "activeJobs": active, "repositories": byID}, object{"status": health, "components": object{"resticMetadata": object{"status": health, "details": details}}}, code
}

func metrics(w http.ResponseWriter, repos []monitor.Repository) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	for _, r := range repos {
		gauge := func(name string, v any) {
			fmt.Fprintf(w, "norestic_%s{repository=%q,location=%q} %v\n", name, r.Name, r.Location, v)
		}
		flag := func(name string, on bool) {
			if on {
				gauge(name, 1)
			} else {
				gauge(name, 0)
			}
		}
		flag("failed", r.Failed())
		flag("enabled", r.Enabled)
		flag("retention_warning", len(r.Warnings) > 0)
		gauge("snapshots", len(r.Snapshots))
		if len(r.History) > 0 {
			gauge("storage_bytes", r.History[0].Raw)
			gauge("last_success_timestamp_seconds", r.History[0].Time.Unix())
		}
		if len(r.Snapshots) > 0 {
			gauge("latest_snapshot_timestamp_seconds", r.Snapshots[0].Time.Unix())
		}
	}
}
