package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

var snapshotID = regexp.MustCompile("^[a-f0-9]{64}$")

type restic struct {
	binary  string
	timeout time.Duration
}

func (cli restic) run(ctx context.Context, c config, out io.Writer, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, cli.timeout)
	defer cancel()
	op := args[0]
	if op != "unlock" {
		args = append([]string{"--no-lock"}, args...)
	}
	cmd := exec.CommandContext(ctx, cli.binary, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	for _, k := range []string{"PATH", "HOME", "TMPDIR", "TZ", "RCLONE_CONFIG", "SSH_AUTH_SOCK", "SSL_CERT_FILE", "SSL_CERT_DIR", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY"} {
		if v, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, "RESTIC_REPOSITORY="+c.URL, "RESTIC_PASSWORD="+c.Password)
	for k, v := range c.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		// Backend stderr can include passwords and private paths.
		return fmt.Errorf("restic %s: %w", op, err)
	}
	return nil
}

func (cli restic) read(ctx context.Context, c config, dest any, args ...string) error {
	var b bytes.Buffer
	if err := cli.run(ctx, c, &b, append(args, "--json")...); err != nil {
		return err
	}
	if json.Unmarshal(b.Bytes(), dest) != nil {
		return fmt.Errorf("invalid restic %s response", args[0])
	}
	return nil
}

type stats struct {
	Size   *int64 `json:"total_size"`
	Files  *int64 `json:"total_file_count"`
	Unique *int64 `json:"total_uncompressed_size"`
}

func (cli restic) scan(ctx context.Context, r *repository) error {
	var records []struct {
		ID, Tree, Hostname, Username string
		Paths, Tags                  []string
		Time                         time.Time
		Summary                      struct {
			Start string `json:"backup_start"`
			End   string `json:"backup_end"`
		}
	}
	c := r.config
	if err := cli.read(ctx, c, &records, "snapshots"); err != nil {
		return err
	}
	if records == nil {
		return errors.New("missing snapshot list")
	}
	cache := map[string]stats{}
	for _, s := range r.Snapshots {
		if s.Tree != "" && s.Bytes != nil && s.Files != nil {
			cache[s.Tree] = stats{Size: s.Bytes, Files: s.Files}
		}
	}
	fresh := make([]snapshot, 0, len(records))
	for _, v := range records {
		if !snapshotID.MatchString(v.ID) || v.Time.IsZero() || !snapshotID.MatchString(v.Tree) {
			return errors.New("incomplete snapshot metadata")
		}
		s := snapshot{ID: v.ID, Tree: v.Tree, Hostname: v.Hostname, Username: v.Username, Paths: v.Paths, Tags: v.Tags, Time: v.Time}
		from, e1 := time.Parse(time.RFC3339Nano, v.Summary.Start)
		to, e2 := time.Parse(time.RFC3339Nano, v.Summary.End)
		if e1 == nil && e2 == nil && !to.Before(from) {
			d := to.Sub(from).Milliseconds()
			s.Start = &from
			s.Duration = &d
		}
		st, ok := cache[s.Tree]
		if !ok {
			if err := cli.read(ctx, c, &st, "stats", "--mode", "restore-size", s.ID); err != nil {
				return err
			}
			if st.Size == nil || st.Files == nil {
				return errors.New("incomplete snapshot stats")
			}
			cache[s.Tree] = st
		}
		s.Bytes, s.Files = st.Size, st.Files
		fresh = append(fresh, s)
	}
	slices.SortFunc(fresh, func(a, b snapshot) int { return b.Time.Compare(a.Time) })
	var raw, logical stats
	if err := cli.read(ctx, c, &raw, "stats", "--mode", "raw-data"); err != nil {
		return err
	}
	if err := cli.read(ctx, c, &logical, "stats", "--mode", "restore-size"); err != nil {
		return err
	}
	if raw.Size == nil || logical.Size == nil {
		return errors.New("missing repository sizes")
	}
	var locks bytes.Buffer
	r.Locks = nil
	if cli.run(ctx, c, &locks, "list", "locks") == nil {
		n := len(strings.Fields(locks.String()))
		r.Locks = &n
	}
	now := time.Now()
	r.Snapshots = fresh
	r.History = append([]sample{{now, *raw.Size, raw.Unique, logical.Size}}, r.History[:min(359, len(r.History))]...)
	r.Warnings = retention(c, fresh, now)
	return nil
}

func retention(c config, points []snapshot, now time.Time) []string {
	var warnings []string
	if n := len(points); n < c.Last {
		warnings = append(warnings, fmt.Sprintf("Expected %d snapshots, found %d", c.Last, n))
	}
	week := func(t time.Time) string { y, w := t.ISOWeek(); return fmt.Sprintf("%04d-W%02d", y, w) }
	seen := map[string]bool{}
	for _, s := range points {
		t := s.Time.In(now.Location())
		for _, key := range []string{t.Format(time.DateOnly), week(t), t.Format("2006-01"), t.Format("2006")} {
			seen[key] = true
		}
	}
	check := func(key string) {
		if !seen[key] {
			warnings = append(warnings, "Missing backup for "+key)
		}
	}
	for i := 0; i < c.Daily; i++ {
		check(now.AddDate(0, 0, -i).Format(time.DateOnly))
	}
	for i := 0; i < c.Weekly; i++ {
		check(week(now.AddDate(0, 0, -7*i)))
	}
	first := now.AddDate(0, 0, 1-now.Day())
	for i := 0; i < c.Monthly; i++ {
		check(first.AddDate(0, -i, 0).Format("2006-01"))
	}
	for i := 0; i < c.Yearly; i++ {
		check(first.AddDate(-i, 0, 0).Format("2006"))
	}
	return warnings
}

func (r repository) Stale() bool {
	return r.Enabled && r.Scan == "SUCCESS" && r.MaxAgeHours > 0 && (len(r.Snapshots) == 0 || time.Since(r.Snapshots[0].Time) > time.Duration(r.MaxAgeHours)*time.Hour)
}
func (r repository) Failed() bool { return r.Scan == "FAILED" || r.Check == "FAILED" || r.Stale() }

func (a *app) start(r repository, op string) bool {
	// Caller holds the job lock from lookup through reservation.
	if r.Active != "" || a.jobs[r.ID] != "" || len(a.jobs) >= a.parallel {
		return false
	}
	a.jobs[r.ID] = op
	a.work.Go(func() {
		defer a.release(r.ID)
		var err error
		switch op {
		case "scan":
			err = a.cli.scan(a.ctx, &r)
			r.Scanned = time.Now()
			r.Scan = "SUCCESS"
			if err != nil {
				r.Scan = "FAILED"
			}
		case "check":
			err = a.cli.run(a.ctx, r.config, io.Discard, "check", "--read-data")
			r.Checked = time.Now()
			r.Check = "SUCCESS"
			if err != nil {
				r.Check = "FAILED"
			}
		case "unlock":
			err = a.cli.run(a.ctx, r.config, io.Discard, "unlock")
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
		if err = a.db.change(r, false); err != nil {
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

func (r repository) nextJob() (string, time.Time) {
	scan := r.Scanned.Add(time.Duration(r.ScanMinutes) * time.Minute)
	check := r.Checked.Add(time.Duration(r.CheckMinutes) * time.Minute)
	if r.CheckMinutes > 0 && !r.Scanned.IsZero() && check.Before(scan) {
		return "check", check
	}
	return "scan", scan
}

func (a *app) schedule() {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		a.mu.Lock()
		repos, err := a.repositories()
		if err != nil {
			log.Print(err)
		}
		// Process the oldest deadlines first so slow repositories cannot starve later names.
		slices.SortStableFunc(repos, func(x, y repository) int {
			_, a := x.nextJob()
			_, b := y.nextJob()
			return a.Compare(b)
		})
		for _, r := range repos {
			if len(a.jobs) >= a.parallel {
				break
			}
			op, due := r.nextJob()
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
