package server

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/romaroman/norestic/internal/monitor"
)

type object = map[string]any

type comparison struct {
	Name    string
	Copies  []monitor.Repository
	Matches bool
}

func timestamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02T15:04:05.999999999")
}

func (d *pageData) overview(location string) {
	groups := map[string][]monitor.Repository{}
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
