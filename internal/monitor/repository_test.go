package monitor

import (
	"testing"
	"time"
)

func TestNextJob(t *testing.T) {
	r := Repository{Config: Config{ScanMinutes: 60, CheckMinutes: 15}}
	if op, _ := r.NextJob(); op != "scan" {
		t.Error("first job must populate cache")
	}
	r.Scanned = time.Now()
	if op, _ := r.NextJob(); op != "check" {
		t.Error("missing integrity check")
	}
	r.Checked = r.Scanned
	if op, due := r.NextJob(); op != "check" || due != r.Checked.Add(15*time.Minute) {
		t.Error("incorrect deadline")
	}
}

func TestFindSnapshot(t *testing.T) {
	r := Repository{State: State{Snapshots: []Snapshot{{ID: "01234567aaaa"}, {ID: "01234567bbbb"}}}}
	for _, id := range []string{"", "0123456", "01234567", "01234567c"} {
		if _, ok := r.FindSnapshot(id); ok {
			t.Errorf("ambiguous, short or missing ID %q matched", id)
		}
	}
	if s, ok := r.FindSnapshot("01234567a"); !ok || s.ID != "01234567aaaa" {
		t.Fatal("unique prefix did not resolve")
	}
}

func TestRetentionAtYearBoundary(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	c := Config{Daily: 2, Weekly: 2, Monthly: 2, Yearly: 2, Last: 2}
	snapshots := []Snapshot{{Time: now}, {Time: now.AddDate(0, 0, -1)}}
	got := c.RetentionWarnings(snapshots, now)
	if len(got) != 1 || got[0] != "Missing backup for 2026-W52" {
		t.Fatalf("unexpected gaps %v", got)
	}
}

func TestValidateBackend(t *testing.T) {
	c := Config{Name: "east", Location: "primary", Password: "example", URL: "s3:example/bucket", ScanMinutes: 60}
	if err := c.Validate(0, nil); err != nil {
		t.Fatal(err)
	}
	for _, env := range []map[string]string{
		{"RESTIC_PASSWORD_COMMAND": "unsupported"},
		{"AWS_SECRET_ACCESS_KEY": "bad\nvalue"},
		{"AZURE_ACCOUNT_NAME": "wrong-backend"},
	} {
		c.Env = env
		if err := c.Validate(0, nil); err == nil {
			t.Error("accepted invalid backend configuration")
		}
	}
}
