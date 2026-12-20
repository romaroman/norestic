package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/romaroman/norestic/internal/monitor"
)

func TestJobAndSessionIsolation(t *testing.T) {
	a := testApp(t)
	r := monitor.Repository{ID: 1, Config: monitor.Config{ScanMinutes: 60, CheckMinutes: 15}}
	a.jobs[1] = "scan"
	if a.start(r, "check") {
		t.Fatal("overlapping job accepted")
	}
	a.parallel = 1
	r.ID = 2
	if a.start(r, "scan") {
		t.Fatal("worker limit ignored")
	}
	first := httptest.NewRequest("GET", "http://localhost:8081/", nil)
	second := httptest.NewRequest("GET", "http://localhost:8082/", nil)
	if cookieName(first, "norestic") == cookieName(second, "norestic") {
		t.Fatal("cookie name shared across ports")
	}
}

func TestJobsPage(t *testing.T) {
	a := testApp(t)
	a.setup = ""
	a.sessions["example"] = time.Now().Add(time.Hour)
	admin := &http.Cookie{Name: "norestic", Value: "example"}
	h := a.routes()
	page := func() string { return request(t, h, "/admin", nil, admin, 200).Body.String() }
	if body := page(); !strings.Contains(body, "No repositories yet") || !strings.Contains(body, "/repositories/new") {
		t.Error("empty monitor has no setup action")
	}
	r := monitor.Repository{
		Config: monitor.Config{Name: "A & B", Location: "North", URL: "/not-for-rendering", Password: "not-for-rendering", Enabled: true, ScanMinutes: 60},
		State:  monitor.State{Scan: "SUCCESS", Scanned: time.Now()},
	}
	must(t, a.db.Save(r))
	body := page()
	for _, want := range []string{"No job errors recorded", "A &amp; B", "succeeded", "Edit schedule", "/password"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, private := range []string{"not-for-rendering", "/clear", "Command output", "Restic Explorer"} {
		if strings.Contains(body, private) {
			t.Errorf("unwanted content %q", private)
		}
	}
	r.ID = 1
	r.Errors = []string{"<script>fail</script>"}
	r.Check = "FAILED"
	r.Checked = r.Scanned.Add(time.Second)
	must(t, a.db.Save(r))
	body = page()
	if !strings.Contains(body, "Integrity check") || !strings.Contains(body, "&lt;script&gt;fail") || strings.Contains(body, "<script>fail") || strings.Contains(body, "No job errors") {
		t.Error("error view is missing, unsafe or inconsistent")
	}
	request(t, h, "/admin", nil, nil, 403)
	res := request(t, h, "/repositories/1/clear", url.Values{}, admin, 303)
	if res.Header().Get("Location") != "/admin" || !strings.Contains(page(), "No job errors recorded") {
		t.Error("clearing errors did not return to clean Jobs page")
	}
	request(t, h, "/health", nil, nil, 503)
}

func TestJobSchedule(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	repos := []monitor.Repository{
		{ID: 1},
		{ID: 2, Config: monitor.Config{Enabled: true, ScanMinutes: 60, CheckMinutes: 30}, State: monitor.State{Scan: "SUCCESS", Scanned: now, Checked: now}},
		{ID: 3, Config: monitor.Config{Enabled: true, ScanMinutes: 60}},
		{ID: 4, Active: "check"},
	}
	rows := jobSchedule(repos, now)
	if rows[0].ID != 4 || !rows[0].Running || rows[0].NextJob != "Integrity check" {
		t.Error("active job lost")
	}
	if rows[1].ID != 3 || !rows[1].Ready || rows[1].NextJob != "Scan" {
		t.Error("due scan lost")
	}
	if rows[2].ID != 2 || rows[2].NextJob != "Integrity check" || !rows[2].Due.Equal(now.Add(30*time.Minute)) {
		t.Error("next check incorrect")
	}
	if rows[3].ID != 1 || !rows[3].Paused {
		t.Error("paused job should appear last")
	}
}
