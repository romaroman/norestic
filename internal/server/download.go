package server

import (
	"log"
	"net/http"

	"github.com/romaroman/norestic/internal/restic"
)

func (a *app) download(w http.ResponseWriter, req *http.Request) {
	if req.Method == http.MethodHead {
		http.Error(w, "Use GET for downloads", http.StatusMethodNotAllowed)
		return
	}

	// Do not hold the scheduler lock while streaming a backup.
	a.mu.Lock()
	repos, err := a.repositoriesLocked()
	if err != nil {
		a.mu.Unlock()
		serverError(w, err)
		return
	}
	r, found := lookup(repos, req.PathValue("id"))
	s, ok := r.FindSnapshot(req.PathValue("snapshot"))
	if !found || !ok || !restic.ValidID(s.ID) {
		a.mu.Unlock()
		http.NotFound(w, req)
		return
	}
	if !a.reserve(r, "download") {
		a.mu.Unlock()
		http.Error(w, "Busy, try again shortly", http.StatusConflict)
		return
	}
	a.mu.Unlock()
	defer a.release(r.ID)
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set("Content-Disposition", "attachment; filename="+s.ID+".tar")
	stream := &download{ResponseWriter: w}
	if err := a.cli.Dump(req.Context(), r.Config, s.ID, stream); err != nil {
		log.Print(err)
		if stream.started {
			panic(http.ErrAbortHandler)
		}
		w.Header().Del("Content-Disposition")
		http.Error(w, "Download failed", 502)
	}
}

type download struct {
	http.ResponseWriter
	started bool
}

func (d *download) Write(b []byte) (int, error) { d.started = true; return d.ResponseWriter.Write(b) }
