package main

import (
	"context"
	"crypto/rand"
	"embed"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dustin/go-humanize"
)

//go:embed web/*.html web/static
var assets embed.FS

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
}).ParseFS(assets, "web/*.html"))

type app struct {
	ctx      context.Context
	db       *store
	cli      restic
	mu       sync.Mutex
	jobs     map[int64]string
	work     sync.WaitGroup
	parallel int
	auth
}

func env(name, def string) string {
	if s := os.Getenv(name); s != "" {
		return s
	}
	return def
}

func main() {
	importFile := flag.String("import", "", "Import legacy PostgreSQL export into an empty database and exit")
	flag.Parse()
	syscall.Umask(0077)
	db, err := openStore(env("NORESTIC_DATA", "data"), os.Getenv("RESTIC_ENCRYPTION_KEY"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	if *importFile != "" {
		if err := db.importLegacy(*importFile); err != nil {
			log.Fatal(err)
		}
		log.Print("Import successful")
		return
	}
	if _, err := fs.Stat(assets, "web/static/vendor/echarts.min.js"); err != nil {
		log.Fatal("missing web assets, run npm ci && npm run build before compiling")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	timeout, err := time.ParseDuration(env("RESTIC_TIMEOUT", "30m"))
	if err != nil || timeout <= 0 {
		log.Fatal("invalid RESTIC_TIMEOUT")
	}
	parallel, err := strconv.Atoi(env("NORESTIC_WORKERS", "2"))
	if err != nil || parallel < 1 || parallel > 64 {
		log.Fatal("invalid NORESTIC_WORKERS")
	}
	a := &app{ctx: ctx, db: db, cli: restic{env("RESTIC_BINARY", "restic"), timeout}, jobs: map[int64]string{}, parallel: parallel}
	if err = a.initAuth(); err != nil {
		log.Fatal(err)
	}
	server := &http.Server{Addr: env("NORESTIC_ADDR", "127.0.0.1:8080"), Handler: a.routes(), ReadTimeout: 15 * time.Second, IdleTimeout: 90 * time.Second}
	a.work.Go(a.schedule)
	go func() {
		<-ctx.Done()
		if err := server.Close(); err != nil {
			log.Print(err)
		}
	}()
	log.Printf("Serving Norestic on %s", server.Addr)
	if err = server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	a.work.Wait()
}

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(assets, "web/static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /live", func(w http.ResponseWriter, r *http.Request) {
		if a.db.Ping() != nil {
			http.Error(w, "database unavailable", 503)
			return
		}
		fmt.Fprintln(w, "ok")
	})
	for _, name := range []string{"login", "setup", "logout", "password", "callback"} {
		mux.HandleFunc("/"+name, a.login)
	}
	for _, path := range []string{"/{$}", "/overview", "/repositories", "/repositories/{id}/snapshots", "/repositories/{id}/snapshots/{snapshot}", "/api/status", "/health", "/actuator/health", "/metrics", "/actuator/prometheus"} {
		mux.HandleFunc("GET "+path, a.page)
	}
	for _, path := range []string{"GET /admin", "GET /repositories/new", "GET /repositories/{id}/edit", "GET /download/{id}/{snapshot}", "POST /repositories/new", "POST /repositories/{id}/{op}"} {
		mux.HandleFunc(path, a.admin)
	}
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'")
		r.Body = http.MaxBytesReader(w, r.Body, 65536)
		mux.ServeHTTP(w, r)
	}))
}

func (a *app) repositories() ([]repository, error) {
	repos, err := a.db.list()
	for i := range repos {
		repos[i].Active = a.jobs[repos[i].ID]
	}
	return repos, err
}

func serverError(w http.ResponseWriter, err error) {
	log.Print(err)
	http.Error(w, "Internal error. Check server logs.", 500)
}

func token() string { return rand.Text() }
