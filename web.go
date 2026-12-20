package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type pageData struct {
	Previous, Next                                 int
	Admin, Setup, Password, OIDC                   bool
	Repos                                          []repository
	Repo                                           repository
	Snapshot                                       snapshot
	Status                                         string
	Locations, Groups                              []string
	Location, Group, Today, Zone, Series, Currency string
	Comparisons                                    []comparison
	Matched                                        int
}

func render(w http.ResponseWriter, name string, d pageData) {
	var b bytes.Buffer
	if err := views.ExecuteTemplate(&b, name, d); err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	b.WriteTo(w)
}

func lookup(repos []repository, id string) (repository, bool) {
	for _, r := range repos {
		if strconv.FormatInt(r.ID, 10) == id {
			return r, true
		}
	}
	return repository{}, false
}
func (r repository) find(id string) (snapshot, bool) {
	var match snapshot
	if len(id) < 8 {
		return match, false
	}
	for _, s := range r.Snapshots {
		if strings.HasPrefix(s.ID, id) {
			if match.ID != "" {
				return snapshot{}, false
			}
			match = s
		}
	}
	return match, match.ID != ""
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
	a.mu.Lock()
	repos, err := a.repositories()
	a.mu.Unlock()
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
			d.Snapshot, ok = d.Repo.find(id)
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

var backends = map[string][]string{
	"s3":    {"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_DEFAULT_REGION", "AWS_SESSION_TOKEN"},
	"azure": {"AZURE_ACCOUNT_NAME", "AZURE_ACCOUNT_KEY", "AZURE_ENDPOINT_SUFFIX"},
	"rest":  {"RESTIC_REST_USERNAME", "RESTIC_REST_PASSWORD"},
	"b2":    {"B2_ACCOUNT_ID", "B2_ACCOUNT_KEY"},
	"sftp":  nil, "rclone": nil, "local": nil,
}
var currencyPattern = regexp.MustCompile("^[A-Z]{3}$")

func (c config) validate(id int64, repos []repository) error {
	if len(c.Name) > 200 || len(c.Location) > 200 || len(c.CopySet) > 200 || len(c.Group) > 200 {
		return errors.New("Names must be at most 200 bytes")
	}
	if c.Name == "" || c.Location == "" || c.Password == "" || strings.ContainsAny(c.Name+c.Location+c.URL+c.Password, "\x00\r\n") {
		return errors.New("Provide a name, location, address and repository password")
	}
	backend, addr, _ := strings.Cut(c.URL, ":")
	if strings.HasPrefix(c.URL, "/") {
		backend, addr = "local", c.URL
	}
	keys, ok := backends[backend]
	if !ok || addr == "" || strings.HasPrefix(addr, "-") || strings.HasPrefix(addr, "//-") {
		return errors.New("Unsupported repository address")
	}
	if (backend == "rest" || backend == "s3") && strings.Contains(addr, "@") {
		return errors.New("Use credential fields instead of inline passwords")
	}
	for key, v := range c.Env {
		if !slices.Contains(keys, key) || strings.ContainsAny(v, "\x00\r\n") {
			return fmt.Errorf("Invalid credential field %q for this backend", key)
		}
	}
	if c.ScanMinutes < 1 {
		return errors.New("Scan interval must be positive")
	}
	for _, n := range []int{c.ScanMinutes, c.CheckMinutes, c.MaxAgeHours, c.Last, c.Daily, c.Weekly, c.Monthly, c.Yearly} {
		if n < 0 || n > 100000 {
			return errors.New("Intervals and retention counts must be between 0 and 100000")
		}
	}
	if c.Daily+c.Weekly+c.Monthly+c.Yearly > 10000 {
		return errors.New("Too many retention periods")
	}
	if math.IsNaN(c.Rate) || math.IsInf(c.Rate, 0) || c.Rate < 0 || c.Rate > 0 && !currencyPattern.MatchString(c.Currency) {
		return errors.New("Provide a nonnegative price and three-letter currency code")
	}
	for _, other := range repos {
		if id != 0 && id == other.ID {
			continue
		}
		if other.Name == c.Name {
			return errors.New("Repository names must be unique")
		}
		if other.Location == c.Location {
			if c.CopySet != "" && other.CopySet == c.CopySet {
				return errors.New("Each copy set can have only one repository per location")
			}
			if c.Rate > 0 && other.Rate > 0 && c.Currency != other.Currency {
				return errors.New("Use the same currency within a location")
			}
		}
	}
	return nil
}

func configure(req *http.Request, r *repository, repos []repository) error {
	if err := req.ParseForm(); err != nil {
		return errors.New("Invalid form")
	}
	value := func(k string) string { return strings.TrimSpace(req.PostForm.Get(k)) }
	c := config{Name: value("name"), Location: value("location"), CopySet: value("copy"), Group: value("group"), Comment: value("comment"),
		Enabled: value("enabled") == "on", URL: value("url"), Password: req.PostForm.Get("password"), Currency: strings.ToUpper(value("currency"))}
	if c.Location == "" {
		c.Location = "Default"
	}
	for key, p := range map[string]*int{"scan": &c.ScanMinutes, "check": &c.CheckMinutes, "age": &c.MaxAgeHours, "daily": &c.Daily, "weekly": &c.Weekly, "monthly": &c.Monthly, "yearly": &c.Yearly, "last": &c.Last} {
		if value(key) == "" {
			continue
		}
		n, err := strconv.Atoi(value(key))
		if err != nil {
			return fmt.Errorf("Invalid %s", key)
		}
		*p = n
	}
	if value("rate") != "" {
		n, err := strconv.ParseFloat(value("rate"), 64)
		if err != nil {
			return errors.New("Invalid rate")
		}
		c.Rate = n
	}
	if c.URL == r.URL {
		if c.Password == "" {
			c.Password = r.Password
		}
		c.Env = r.Env
	} else if r.ID != 0 {
		return errors.New("Add a new monitor for another address to keep separate history")
	}
	if credentials := value("credentials"); credentials != "" {
		c.Env = map[string]string{}
		for _, line := range strings.Split(credentials, "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
			if !ok {
				return errors.New("Enter credentials as KEY=value, one per line")
			}
			c.Env[k] = v
		}
	} else if value("clear") == "on" {
		c.Env = nil
	}
	if err := c.validate(r.ID, repos); err != nil {
		return err
	}
	r.config = c
	if len(r.History) > 0 {
		r.Warnings = retention(c, r.Snapshots, time.Now())
	}
	return nil
}

func (a *app) admin(w http.ResponseWriter, req *http.Request) {
	admin, _ := a.access(req)
	if !admin {
		http.Error(w, "Admin required", 403)
		return
	}
	if req.Method == http.MethodPost && req.ParseForm() != nil {
		http.Error(w, "Invalid form", 400)
		return
	}
	a.mu.Lock()
	repos, err := a.repositories()
	if err != nil {
		a.mu.Unlock()
		serverError(w, err)
		return
	}
	d := pageData{Admin: true, Repos: repos, OIDC: a.oauth != nil}
	if req.URL.Path == "/admin" {
		a.mu.Unlock()
		render(w, "admin", d)
		return
	}
	r := repository{config: config{Enabled: true, ScanMinutes: 60}}
	if id := req.PathValue("id"); id != "" {
		var ok bool
		if r, ok = lookup(repos, id); !ok {
			a.mu.Unlock()
			http.NotFound(w, req)
			return
		}
	}
	if id := req.PathValue("snapshot"); id != "" {
		if req.Method == http.MethodHead {
			a.mu.Unlock()
			http.Error(w, "Use GET for downloads", 405)
			return
		}
		s, ok := r.find(id)
		if !ok || !snapshotID.MatchString(s.ID) {
			a.mu.Unlock()
			http.NotFound(w, req)
			return
		}
		if r.Active != "" || len(a.jobs) >= a.parallel {
			a.mu.Unlock()
			http.Error(w, "Busy, try again shortly", 409)
			return
		}
		a.jobs[r.ID] = "download"
		a.mu.Unlock()

		defer a.release(r.ID)
		w.Header().Set("Content-Type", "application/x-tar")
		w.Header().Set("Content-Disposition", "attachment; filename="+s.ID+".tar")
		stream := &download{ResponseWriter: w}
		if err := a.cli.run(req.Context(), r.config, stream, "dump", s.ID, "/"); err != nil {
			log.Print(err)
			if stream.started {
				panic(http.ErrAbortHandler)
			}
			w.Header().Del("Content-Disposition")
			http.Error(w, "Download failed", 502)
		}
		return
	}
	if req.Method == http.MethodGet || req.Method == http.MethodHead {
		a.mu.Unlock()
		d.Repo = r
		render(w, "form", d)
		return
	}
	defer a.mu.Unlock()
	op := req.PathValue("op")
	if r.Active != "" {
		http.Error(w, "Repository busy", 409)
		return
	}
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
	case "edit", "", "delete", "clear":
		if op == "delete" {
			if req.PostFormValue("confirm") != "yes" {
				http.Error(w, "Confirm removal", 400)
				return
			}
		} else if op == "clear" {
			r.Errors = nil
		} else if err := configure(req, &r, repos); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if err := a.db.change(r, op == "delete"); err != nil {
			serverError(w, err)
			return
		}
	default:
		http.NotFound(w, req)
		return
	}
	http.Redirect(w, req, "/", 303)
}

type download struct {
	http.ResponseWriter
	started bool
}

func (d *download) Write(b []byte) (int, error) { d.started = true; return d.ResponseWriter.Write(b) }
