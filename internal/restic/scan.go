package restic

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/romaroman/norestic/internal/monitor"
)

type stats struct {
	Size   *int64 `json:"total_size"`
	Files  *int64 `json:"total_file_count"`
	Unique *int64 `json:"total_uncompressed_size"`
}

func (cli Client) Scan(ctx context.Context, r *monitor.Repository) error {
	var records []struct {
		ID, Tree, Hostname, Username string
		Paths, Tags                  []string
		Time                         time.Time
		Summary                      struct {
			Start string `json:"backup_start"`
			End   string `json:"backup_end"`
		}
	}
	c := r.Config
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
	fresh := make([]monitor.Snapshot, 0, len(records))
	for _, v := range records {
		if !ValidID(v.ID) || v.Time.IsZero() || !ValidID(v.Tree) {
			return errors.New("incomplete snapshot metadata")
		}
		s := monitor.Snapshot{ID: v.ID, Tree: v.Tree, Hostname: v.Hostname, Username: v.Username, Paths: v.Paths, Tags: v.Tags, Time: v.Time}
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
	slices.SortFunc(fresh, func(a, b monitor.Snapshot) int { return b.Time.Compare(a.Time) })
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
	r.History = append([]monitor.Sample{{Time: now, Raw: *raw.Size, Unique: raw.Unique, Logical: logical.Size}}, r.History[:min(359, len(r.History))]...)
	r.Warnings = c.RetentionWarnings(fresh, now)
	return nil
}
