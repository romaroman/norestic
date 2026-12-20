package server

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/romaroman/norestic/internal/monitor"
)

func TestOverviewAndHealth(t *testing.T) {
	when := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	s := monitor.Snapshot{Time: when, Tree: "private-tree", Paths: []string{"private-path"}, ID: strings.Repeat("a", 64)}
	c := monitor.Config{Name: "archive", Location: "east", Enabled: true, CopySet: "reports", Daily: 2, Weekly: 1, Monthly: 2, Yearly: 2, Last: 2}
	r := monitor.Repository{ID: 1, Config: c, State: monitor.State{Scan: "SUCCESS", Snapshots: []monitor.Snapshot{s}, History: []monitor.Sample{{Time: when, Raw: 1000}}}}
	r.Warnings = c.RetentionWarnings(r.Snapshots, when)
	if len(r.Warnings) != 4 {
		t.Fatal(r.Warnings)
	}
	if _, _, code := status([]monitor.Repository{r}); code != 200 {
		t.Error("retention affected health")
	}
	copy := r
	copy.Location = "west"
	copy.ID = 2
	copy.Name = "copy"
	copy.Rate = 7
	copy.Currency = "EUR"
	d := pageData{Repos: []monitor.Repository{r, copy}}
	d.overview("west")
	if d.Matched != 1 || d.Currency != "EUR" || strings.Contains(d.Series, "private-") || strings.Contains(d.Series, "archive") {
		t.Fatal(d.Series)
	}
	w := httptest.NewRecorder()
	render(w, "overview", d)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `id="forecast"`) {
		t.Fatal(w.Code)
	}
	copy.Scan = "FAILED"
	d = pageData{Repos: []monitor.Repository{r, copy}}
	d.overview("east")
	if d.Matched != 0 || d.Currency != "" {
		t.Error("failed copy matched or unwanted forecast")
	}
	r.MaxAgeHours = 1
	r.Snapshots[0].Time = time.Now().Add(-2 * time.Hour)
	if _, _, code := status([]monitor.Repository{r}); code != 503 {
		t.Error("stale backup was healthy")
	}
}
