package monitor

import (
	"strings"
	"time"
)

type Config struct {
	Name, Location, CopySet, Group, Comment string
	URL, Password                           string
	Env                                     map[string]string
	Enabled                                 bool
	ScanMinutes, CheckMinutes, MaxAgeHours  int
	Daily, Weekly, Monthly, Yearly, Last    int
	Rate                                    float64
	Currency                                string
}

type Snapshot struct {
	ID, Tree, Hostname, Username string
	Paths, Tags                  []string
	Time                         time.Time
	Start                        *time.Time
	Duration, Bytes, Files       *int64
}

type Sample struct {
	Time            time.Time
	Raw             int64
	Unique, Logical *int64
}

type State struct {
	Scan, Check      string
	Scanned, Checked time.Time
	Snapshots        []Snapshot
	History          []Sample
	Locks            *int
	Warnings         []string
	Errors           []string
}

// Repository stores configuration and the last job results separately. Active is transient.
type Repository struct {
	ID int64
	Config
	State
	Active string
}

func (r Repository) Locked() bool { return r.Locks != nil && *r.Locks > 0 }

func (r Repository) Stale() bool {
	return r.Enabled && r.Scan == "SUCCESS" && r.MaxAgeHours > 0 && (len(r.Snapshots) == 0 || time.Since(r.Snapshots[0].Time) > time.Duration(r.MaxAgeHours)*time.Hour)
}

func (r Repository) Failed() bool { return r.Scan == "FAILED" || r.Check == "FAILED" || r.Stale() }

// FindSnapshot accepts an unambiguous prefix of at least eight characters.
func (r Repository) FindSnapshot(id string) (Snapshot, bool) {
	var match Snapshot
	if len(id) < 8 {
		return match, false
	}
	for _, s := range r.Snapshots {
		if strings.HasPrefix(s.ID, id) {
			if match.ID != "" {
				return Snapshot{}, false
			}
			match = s
		}
	}
	return match, match.ID != ""
}

// NextJob gives initial scans priority over full checks.
func (r Repository) NextJob() (string, time.Time) {
	scan := r.Scanned.Add(time.Duration(r.ScanMinutes) * time.Minute)
	check := r.Checked.Add(time.Duration(r.CheckMinutes) * time.Minute)
	if r.CheckMinutes > 0 && !r.Scanned.IsZero() && check.Before(scan) {
		return "check", check
	}
	return "scan", scan
}
