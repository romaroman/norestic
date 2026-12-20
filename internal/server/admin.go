package server

import (
	"net/http"
	"time"

	"github.com/romaroman/norestic/internal/monitor"
)

func (a *app) admin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if ok, _ := a.access(req); !ok {
			http.Error(w, "Admin required", http.StatusForbidden)
			return
		}
		next(w, req)
	}
}

func (a *app) showJobs(w http.ResponseWriter, req *http.Request) {
	repos, err := a.repositories()
	if err != nil {
		serverError(w, err)
		return
	}
	d := pageData{Admin: true, OIDC: a.oauth != nil, Jobs: jobSchedule(repos, time.Now())}
	for _, row := range d.Jobs {
		d.ErrorCount += len(row.Errors)
	}
	render(w, "admin", d)
}

func (a *app) manageRepository(w http.ResponseWriter, req *http.Request) {
	if req.Method == http.MethodPost && req.ParseForm() != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	// Reserve jobs and validate edits against the same repository snapshot.
	a.mu.Lock()
	repos, err := a.repositoriesLocked()
	if err != nil {
		a.mu.Unlock()
		serverError(w, err)
		return
	}
	r := monitor.Repository{Config: monitor.Config{Enabled: true, ScanMinutes: 60}}
	if id := req.PathValue("id"); id != "" {
		var ok bool
		if r, ok = lookup(repos, id); !ok {
			a.mu.Unlock()
			http.NotFound(w, req)
			return
		}
	}
	if req.Method != http.MethodPost {
		a.mu.Unlock()
		render(w, "form", pageData{Admin: true, Repo: r})
		return
	}
	defer a.mu.Unlock()
	op := req.PathValue("op")
	if r.Active != "" {
		http.Error(w, "Repository busy", 409)
		return
	}
	next := "/"
	switch op {
	case "scan", "check", "unlock":
		if op == "unlock" && req.PostFormValue("confirm") != "yes" {
			http.Error(w, "Confirm stale lock removal", 400)
			return
		}
		if !a.start(r, op) {
			http.Error(w, "All workers busy. Retry shortly.", 409)
			return
		}
	case "delete":
		if req.PostFormValue("confirm") != "yes" {
			http.Error(w, "Confirm removal", 400)
			return
		}
		err = a.db.Delete(r.ID)
	case "clear":
		r.Errors = nil
		err = a.db.Save(r)
		next = "/admin"
	case "edit", "":
		if err := configure(req, &r, repos); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		err = a.db.Save(r)
	default:
		http.NotFound(w, req)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	http.Redirect(w, req, next, http.StatusSeeOther)
}
