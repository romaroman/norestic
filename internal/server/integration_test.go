package server

import (
	"archive/tar"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/romaroman/norestic/internal/monitor"
)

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
	must(t, a.db.Save(monitor.Repository{Config: monitor.Config{Name: "demo", URL: repo, Location: "Default", Password: "test", Enabled: true, ScanMinutes: 60}}))
	job := func(op string) monitor.Repository {
		request(t, h, "/repositories/1/"+op, url.Values{}, admin, 303)
		a.work.Wait()
		rows, err := a.db.List()
		must(t, err)
		return rows[0]
	}
	r := job("scan")
	if r.Scan != "SUCCESS" || len(r.Snapshots) != 1 || *r.Snapshots[0].Bytes != 6 || len(r.History) != 1 {
		t.Fatalf("scan failed: %+v", r.State)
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
