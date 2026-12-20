package main

import (
	"archive/tar"
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func testApp(t *testing.T) *app {
	t.Helper()
	db, err := openStore(t.TempDir(), "")
	must(t, err)
	t.Cleanup(func() { db.Close() })
	a := &app{ctx: t.Context(), db: db, jobs: map[int64]string{}, parallel: 2, cli: restic{"restic", time.Minute}}
	t.Setenv("OIDC_ISSUER", "")
	t.Setenv("OIDC_CLIENT_ID", "")
	t.Setenv("OIDC_FIRST_ADMIN", "false")
	t.Setenv("NORESTIC_PRIVATE", "false")
	t.Setenv("NORESTIC_SETUP_TOKEN", "initial")
	must(t, a.initAuth())
	return a
}

func request(t *testing.T, h http.Handler, path string, body url.Values, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
	t.Helper()
	method := "GET"
	if body != nil {
		method = "POST"
	}
	r := httptest.NewRequest(method, path, strings.NewReader(body.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: %d, wanted %d: %.300s", method, path, w.Code, want, w.Body.String())
	}
	return w
}

func TestHTTP(t *testing.T) {
	a := testApp(t)
	h := a.routes()
	request(t, h, "/", nil, nil, 303)
	request(t, h, "/setup", nil, nil, 200)
	request(t, h, "/actuator/health", nil, nil, 401)
	creds := url.Values{"username": {"operator"}, "password": {"twelve-chars-here"}}
	request(t, h, "/setup", creds, nil, 403)
	creds.Set("token", "initial")
	cookie := request(t, h, "/setup", creds, nil, 303).Result().Cookies()[0]
	request(t, h, "/setup", creds, nil, 404)
	form := url.Values{"name": {"service"}, "location": {"east"}, "copy": {"jobs"}, "url": {"s3:https://storage.invalid/path"}, "scan": {"10"}, "enabled": {"on"}, "password": {"secret-password"}, "credentials": {"AWS_ACCESS_KEY_ID=secret-key"}}
	request(t, h, "/repositories/new", form, nil, 403)
	request(t, h, "/repositories/new", form, cookie, 303)
	request(t, h, "/repositories/new", form, cookie, 400)
	form.Set("name", "second")
	request(t, h, "/repositories/new", form, cookie, 400)
	form.Set("location", "west")
	form.Set("credentials", "RESTIC_PASSWORD_COMMAND=danger")
	request(t, h, "/repositories/new", form, cookie, 400)
	form.Set("credentials", "")
	request(t, h, "/repositories/new", form, cookie, 303)
	for _, path := range []string{"/", "/overview", "/overview?location=west", "/repositories/1/snapshots", "/api/status", "/actuator/health", "/metrics", "/actuator/prometheus"} {
		b := request(t, h, path, nil, nil, 200).Body.String()
		if strings.Contains(b, "secret-") || strings.Contains(b, "storage.invalid") || strings.Contains(b, "/edit") {
			t.Errorf("leak at %s", path)
		}
	}
	for _, path := range []string{"/admin", "/repositories/new", "/repositories/1/edit"} {
		request(t, h, path, nil, nil, 403)
		if strings.Contains(request(t, h, path, nil, cookie, 200).Body.String(), "secret-") {
			t.Error("rendered a secret")
		}
	}
	for _, op := range []string{"delete", "edit", "scan", "check", "unlock", "clear"} {
		request(t, h, "/repositories/1/"+op, url.Values{}, nil, 403)
	}
	r := httptest.NewRequest("POST", "/repositories/1/scan", nil)
	r.AddCookie(cookie)
	r.Header.Set("Origin", "https://untrusted.invalid")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Error("accepted cross-origin write")
	}
	a.private = true
	request(t, h, "/metrics", nil, nil, 401)
	request(t, h, "/metrics", nil, cookie, 200)
	request(t, h, "/logout", url.Values{}, cookie, 303)
	request(t, h, "/admin", nil, cookie, 403)
	request(t, h, "/login", creds, nil, 303)
}

func TestOverviewAndHealth(t *testing.T) {
	when := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	s := snapshot{Time: when, Tree: "private-tree", Paths: []string{"private-path"}, ID: strings.Repeat("a", 64)}
	c := config{Name: "archive", Location: "east", Enabled: true, CopySet: "reports", Daily: 2, Weekly: 1, Monthly: 2, Yearly: 2, Last: 2}
	r := repository{ID: 1, config: c, result: result{Scan: "SUCCESS", Snapshots: []snapshot{s}, History: []sample{{Time: when, Raw: 1000}}}}
	r.Warnings = retention(c, r.Snapshots, when)
	if len(r.Warnings) != 4 {
		t.Fatal(r.Warnings)
	}
	if _, _, code := status([]repository{r}); code != 200 {
		t.Error("retention affected health")
	}
	copy := r
	copy.Location = "west"
	copy.ID = 2
	copy.Name = "copy"
	copy.Rate = 7
	copy.Currency = "EUR"
	d := pageData{Repos: []repository{r, copy}}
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
	d = pageData{Repos: []repository{r, copy}}
	d.overview("east")
	if d.Matched != 0 || d.Currency != "" {
		t.Error("failed copy matched or unwanted forecast")
	}
	r.MaxAgeHours = 1
	r.Snapshots[0].Time = time.Now().Add(-2 * time.Hour)
	if _, _, code := status([]repository{r}); code != 503 {
		t.Error("stale backup was healthy")
	}
}

func TestImport(t *testing.T) {
	a := testApp(t)
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	cipher, err := encryption(key)
	must(t, err)
	secret := base64.StdEncoding.EncodeToString(cipher.Seal(nil, nil, []byte("old-password"), nil))
	file := filepath.Join(t.TempDir(), "export.json")
	raw := fmt.Sprintf(`{"version":1,"repositories":[{"name":"old","location":"West","copySet":"Archive","url":"s3:example/bucket","password":%q,"env":{"S3_SECRET_KEY":%q},"scanMinutes":45,"history":[{"time":"2026-10-01T00:00:00Z","raw":234}]}]}`, secret, secret)
	must(t, os.WriteFile(file, []byte(raw), 0600))
	t.Setenv("NORESTIC_LEGACY_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if a.db.importLegacy(file) == nil {
		t.Error("accepted wrong key")
	}
	t.Setenv("NORESTIC_LEGACY_KEY", key)
	must(t, a.db.importLegacy(file))
	if a.db.importLegacy(file) == nil {
		t.Error("overwrote data")
	}
	rows, err := a.db.list()
	must(t, err)
	if len(rows) != 1 || rows[0].Location != "West" || rows[0].CopySet != "Archive" || rows[0].Password != "old-password" || rows[0].Env["AWS_SECRET_ACCESS_KEY"] != "old-password" || rows[0].History[0].Raw != 234 {
		t.Error("import lost data")
	}
	var b []byte
	must(t, a.db.QueryRow("SELECT settings FROM repos").Scan(&b))
	if bytes.Contains(b, []byte("old-password")) {
		t.Error("plaintext stored")
	}
}

func TestRealRestic(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("restic not installed")
	}
	a := testApp(t)
	a.setup = ""
	a.sessions["admin"] = time.Now().Add(time.Hour)
	admin := &http.Cookie{Name: "norestic", Value: "admin"}
	h := a.routes()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	repo := filepath.Join(dir, "repo")
	file := filepath.Join(dir, "hello")
	must(t, os.WriteFile(file, []byte("sample"), 0600))
	run := func(args ...string) {
		cmd := exec.CommandContext(t.Context(), "restic", args...)
		cmd.Env = []string{"HOME=" + dir, "RESTIC_REPOSITORY=" + repo, "RESTIC_PASSWORD=test"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	run("init")
	run("backup", file)
	must(t, a.db.change(repository{config: config{Name: "demo", URL: repo, Location: "Default", Password: "test", Enabled: true, ScanMinutes: 60}}, false))
	job := func(op string) repository {
		request(t, h, "/repositories/1/"+op, url.Values{}, admin, 303)
		a.work.Wait()
		rows, err := a.db.list()
		must(t, err)
		return rows[0]
	}
	r := job("scan")
	if r.Scan != "SUCCESS" || len(r.Snapshots) != 1 || *r.Snapshots[0].Bytes != 6 || len(r.History) != 1 {
		t.Fatalf("scan failed: %+v", r.result)
	}
	id := r.Snapshots[0].ID
	for _, path := range []string{"/", "/repositories/1/snapshots", "/repositories/1/snapshots/" + id, "/overview"} {
		request(t, h, path, nil, nil, 200)
	}
	request(t, h, "/download/1/"+id, nil, nil, 403)
	w := request(t, h, "/download/1/"+id, nil, admin, 200)
	tr := tar.NewReader(w.Body)
	for {
		hd, err := tr.Next()
		must(t, err)
		if hd.Size > 0 {
			b, err := io.ReadAll(tr)
			must(t, err)
			if string(b) != "sample" {
				t.Error("bad archive")
			}
			break
		}
	}
	if r = job("check"); r.Check != "SUCCESS" {
		t.Fatal(r.Errors)
	}
	must(t, os.Rename(repo, repo+"-offline"))
	r = job("scan")
	if r.Scan != "FAILED" || len(r.History) != 1 || len(r.Snapshots) != 1 || r.Snapshots[0].ID != id {
		t.Error("lost cache on failure")
	}
	request(t, h, "/actuator/health", nil, nil, 503)
}

func TestScheduleAndIsolation(t *testing.T) {
	a := testApp(t)
	r := repository{ID: 1, config: config{ScanMinutes: 60, CheckMinutes: 15}}
	if op, _ := r.nextJob(); op != "scan" {
		t.Error("first job must populate cache")
	}
	r.Scanned = time.Now()
	if op, _ := r.nextJob(); op != "check" {
		t.Error("missing integrity check")
	}
	r.Checked = r.Scanned
	if op, due := r.nextJob(); op != "check" || due != r.Checked.Add(15*time.Minute) {
		t.Error("incorrect deadline")
	}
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
