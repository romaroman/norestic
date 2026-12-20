package server

import (
	"slices"
	"time"

	"github.com/romaroman/norestic/internal/monitor"
)

// Project only the data needed to render a job. Repository credentials stay out of the view.
type jobRow struct {
	ID                     int64
	Name, Location         string
	LastJob, LastStatus    string
	LastRun                time.Time
	NextJob                string
	Due                    time.Time
	Running, Paused, Ready bool
	Errors                 []string
}

var jobNames = map[string]string{
	"scan":     "Scan",
	"check":    "Integrity check",
	"unlock":   "Unlock",
	"download": "Download",
}

func jobSchedule(repos []monitor.Repository, now time.Time) []jobRow {
	rows := make([]jobRow, 0, len(repos))
	for _, r := range repos {
		row := jobRow{
			ID: r.ID, Name: r.Name, Location: r.Location, Errors: r.Errors,
			LastJob: "Scan", LastStatus: r.Scan, LastRun: r.Scanned,
		}
		if r.Checked.After(r.Scanned) {
			row.LastJob, row.LastStatus, row.LastRun = "Integrity check", r.Check, r.Checked
		}
		switch {
		case r.Active != "":
			row.Running = true
			row.NextJob = jobNames[r.Active]
		case !r.Enabled:
			row.Paused = true
		default:
			op, due := r.NextJob()
			row.NextJob, row.Due, row.Ready = jobNames[op], due, !due.After(now)
		}
		rows = append(rows, row)
	}
	slices.SortStableFunc(rows, func(a, b jobRow) int {
		switch {
		case a.Paused && !b.Paused:
			return 1
		case b.Paused && !a.Paused:
			return -1
		default:
			return a.Due.Compare(b.Due)
		}
	})
	return rows
}
