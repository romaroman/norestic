package server

import (
	"bytes"
	"encoding/json"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dustin/go-humanize"

	"github.com/romaroman/norestic/internal/monitor"
	"github.com/romaroman/norestic/web"
)

var views = template.Must(template.New("pages").Funcs(template.FuncMap{
	"date": func(t time.Time) string {
		if t.IsZero() {
			return "—"
		}
		return t.Local().Format(time.DateTime)
	},
	"bytes": func(b *int64) string {
		if b == nil {
			return "—"
		}
		return humanize.IBytes(uint64(*b))
	},
	"short":  func(id string) string { return id[:min(8, len(id))] },
	"join":   strings.Join,
	"zone":   func() string { return time.Now().Location().String() },
	"stored": func(n int64) string { return humanize.IBytes(uint64(n)) },
}).ParseFS(web.Assets, "templates/*.html"))

type pageData struct {
	Page                                           string
	Jobs                                           []jobRow
	ErrorCount                                     int
	Previous, Next                                 int
	Admin, Setup, Password, OIDC                   bool
	Repos                                          []monitor.Repository
	Repo                                           monitor.Repository
	Snapshot                                       monitor.Snapshot
	Status                                         string
	Locations, Groups                              []string
	Location, Group, Today, Zone, Series, Currency string
	Comparisons                                    []comparison
	Matched                                        int
}

func render(w http.ResponseWriter, name string, d pageData) {
	d.Page = name
	var b bytes.Buffer
	if err := views.ExecuteTemplate(&b, name, d); err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	b.WriteTo(w)
}

func lookup(repos []monitor.Repository, id string) (monitor.Repository, bool) {
	for _, r := range repos {
		if strconv.FormatInt(r.ID, 10) == id {
			return r, true
		}
	}
	return monitor.Repository{}, false
}

func (a *app) page(w http.ResponseWriter, r *http.Request) {
	admin, setup := a.access(r)
	summary := r.URL.Path == "/health"
	api := summary || strings.HasPrefix(r.URL.Path, "/actuator/") || r.URL.Path == "/metrics" || r.URL.Path == "/api/status"
	if setup || a.private && !admin && !summary {
		if api {
			http.Error(w, "Authentication required", 401)
		} else {
			if r.URL.Path == "/overview" {
				a.cookie(w, cookieName(r, "norestic_return"), "overview", 300)
			}
			http.Redirect(w, r, "/login", 303)
		}
		return
	}
	repos, err := a.repositories()
	if err != nil {
		serverError(w, err)
		return
	}
	d := pageData{Admin: admin, Repos: repos}
	switch r.URL.Path {
	case "/metrics", "/actuator/prometheus":
		metrics(w, repos)
	case "/health", "/actuator/health", "/api/status":
		current, health, code := status(repos)
		w.Header().Set("Content-Type", "application/json")
		if summary || r.URL.Path == "/actuator/health" {
			if summary {
				health = object{"status": health["status"]}
			}
			w.WriteHeader(code)
			json.NewEncoder(w).Encode(health)
		} else {
			json.NewEncoder(w).Encode(current)
		}
	case "/overview":
		d.overview(r.URL.Query().Get("location"))
		render(w, "overview", d)
	case "/", "/repositories":
		d.Group = r.URL.Query().Get("group")
		d.Repos = nil
		for _, repo := range repos {
			if repo.Group != "" && !slices.Contains(d.Groups, repo.Group) {
				d.Groups = append(d.Groups, repo.Group)
			}
			if d.Group == "" || d.Group == repo.Group {
				d.Repos = append(d.Repos, repo)
			}
		}
		current, _, _ := status(d.Repos)
		d.Status = current["overallStatus"].(string)
		render(w, "dashboard", d)
	default:
		var ok bool
		d.Repo, ok = lookup(repos, r.PathValue("id"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		if id := r.PathValue("snapshot"); id != "" {
			d.Snapshot, ok = d.Repo.FindSnapshot(id)
			if !ok {
				http.NotFound(w, r)
				return
			}
		} else {
			const size = 25
			pg := r.URL.Query().Get("page")
			if pg == "" {
				pg = "0"
			}
			page, err := strconv.Atoi(pg)
			count := len(d.Repo.Snapshots)
			if err != nil || page < 0 || page > max(0, count-1)/size {
				http.NotFound(w, r)
				return
			}
			d.Previous, d.Next = page-1, -1
			end := min((page+1)*size, count)
			if end < count {
				d.Next = page + 1
			}
			d.Repo.Snapshots = d.Repo.Snapshots[page*size : end]
		}
		render(w, "snapshots", d)
	}
}
