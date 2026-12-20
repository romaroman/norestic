package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

type object = map[string]any

type comparison struct {
	Name    string
	Copies  []repository
	Matches bool
}

func timestamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02T15:04:05.999999999")
}

func (d *pageData) overview(location string) {
	groups := map[string][]repository{}
	for _, r := range d.Repos {
		if !slices.Contains(d.Locations, r.Location) {
			d.Locations = append(d.Locations, r.Location)
		}
		if r.CopySet != "" {
			groups[r.CopySet] = append(groups[r.CopySet], r)
		}
	}
	slices.Sort(d.Locations)
	for name, copies := range groups {
		match := len(copies) > 1
		for _, r := range copies {
			if !r.Enabled || r.Scan != "SUCCESS" || r.Active == "scan" || len(r.Snapshots) == 0 || r.Snapshots[0].Tree == "" {
				match = false
				break
			}
			ref := copies[0].Snapshots[0]
			if s := r.Snapshots[0]; !s.Time.Equal(ref.Time) || s.Tree != ref.Tree {
				match = false
			}
		}
		if match {
			d.Matched++
		}
		d.Comparisons = append(d.Comparisons, comparison{name, copies, match})
	}
	slices.SortFunc(d.Comparisons, func(x, y comparison) int { return strings.Compare(x.Name, y.Name) })
	if len(d.Locations) == 0 {
		return
	}
	if !slices.Contains(d.Locations, location) {
		location = d.Locations[0]
	}
	d.Location = location
	d.Today = time.Now().Format(time.DateOnly)
	d.Zone = time.Now().Location().String()
	series := []object{}
	// Explicit public fields only. Credentials, paths and tree IDs stay server-side.
	for _, r := range d.Repos {
		if r.Location != location {
			continue
		}
		points, history := []object{}, []object{}
		for _, s := range r.Snapshots {
			p := object{"id": s.ID, "time": timestamp(s.Time), "bytes": s.Bytes, "files": s.Files, "duration": s.Duration}
			if s.Start != nil {
				p["start"] = timestamp(*s.Start)
			}
			points = append(points, p)
		}
		for _, h := range r.History {
			history = append(history, object{"time": timestamp(h.Time), "raw": h.Raw, "unique": h.Unique, "logical": h.Logical})
		}
		if r.Rate > 0 {
			d.Currency = r.Currency
		}
		series = append(series, object{"id": r.ID, "name": r.Name, "enabled": r.Enabled, "status": r.Scan, "points": points, "history": history, "stale": r.Stale(), "rate": r.Rate})
	}
	b, _ := json.Marshal(series)
	d.Series = string(b)
}

func status(repos []repository) (object, object, int) {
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

func metrics(w http.ResponseWriter, repos []repository) {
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
