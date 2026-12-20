package server

import (
	"log"
	"slices"
	"time"

	"github.com/romaroman/norestic/internal/monitor"
)

func (a *app) repositories() ([]monitor.Repository, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.repositoriesLocked()
}

func (a *app) repositoriesLocked() ([]monitor.Repository, error) {
	repos, err := a.db.List()
	for i := range repos {
		repos[i].Active = a.jobs[repos[i].ID]
	}
	return repos, err
}

// Caller holds the job lock from lookup through reservation.
func (a *app) reserve(r monitor.Repository, op string) bool {
	if r.Active != "" || a.jobs[r.ID] != "" || len(a.jobs) >= a.parallel {
		return false
	}
	a.jobs[r.ID] = op
	return true
}

func (a *app) start(r monitor.Repository, op string) bool {
	if !a.reserve(r, op) {
		return false
	}
	a.work.Go(func() {
		defer a.release(r.ID)
		var err error
		switch op {
		case "scan":
			err = a.cli.Scan(a.ctx, &r)
			r.Scanned = time.Now()
			r.Scan = "SUCCESS"
			if err != nil {
				r.Scan = "FAILED"
			}
		case "check":
			err = a.cli.Check(a.ctx, r.Config)
			r.Checked = time.Now()
			r.Check = "SUCCESS"
			if err != nil {
				r.Check = "FAILED"
			}
		case "unlock":
			err = a.cli.Unlock(a.ctx, r.Config)
			if err == nil {
				r.Locks = nil
				r.Scanned = time.Time{}
			}
		}
		if a.ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("repository %d: %v", r.ID, err)
			r.Errors = append([]string{time.Now().Format(time.DateTime) + " " + err.Error()}, r.Errors[:min(len(r.Errors), 49)]...)
		}
		if err = a.db.Save(r); err != nil {
			log.Printf("saving job result: %v", err)
		}
	})
	return true
}

func (a *app) release(id int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.jobs, id)
}

func (a *app) schedule() {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		a.mu.Lock()
		repos, err := a.repositoriesLocked()
		if err != nil {
			log.Print(err)
		}
		// Process the oldest deadlines first so slow repositories cannot starve later names.
		slices.SortStableFunc(repos, func(x, y monitor.Repository) int {
			_, a := x.NextJob()
			_, b := y.NextJob()
			return a.Compare(b)
		})
		for _, r := range repos {
			if len(a.jobs) >= a.parallel {
				break
			}
			op, due := r.NextJob()
			if r.Enabled && r.Active == "" && !time.Now().Before(due) {
				a.start(r, op)
			}
		}
		a.mu.Unlock()
		select {
		case <-a.ctx.Done():
			return
		case <-tick.C:
		}
	}
}
