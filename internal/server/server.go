package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/romaroman/norestic/internal/restic"
	"github.com/romaroman/norestic/internal/store"
	"github.com/romaroman/norestic/web"
)

type app struct {
	ctx      context.Context
	db       *store.Store
	cli      restic.Client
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

// Serve runs the HTTP server and the scan scheduler for the lifetime of ctx.
func Serve(ctx context.Context, db *store.Store, addr string) error {
	for _, file := range []string{"echarts.min.js", "bootstrap.min.css"} {
		if _, err := fs.Stat(web.Assets, "static/vendor/"+file); err != nil {
			return errors.New("missing web assets, run npm ci && npm run build before compiling")
		}
	}
	timeout, err := time.ParseDuration(env("RESTIC_TIMEOUT", "30m"))
	if err != nil || timeout <= 0 {
		return errors.New("invalid RESTIC_TIMEOUT")
	}
	parallel, err := strconv.Atoi(env("NORESTIC_WORKERS", "2"))
	if err != nil || parallel < 1 || parallel > 64 {
		return errors.New("invalid NORESTIC_WORKERS")
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	a := &app{
		ctx:      ctx,
		db:       db,
		cli:      restic.Client{Binary: env("RESTIC_BINARY", "restic"), Timeout: timeout},
		jobs:     make(map[int64]string),
		parallel: parallel,
	}
	if err := a.initAuth(); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: a.routes(), ReadTimeout: 15 * time.Second, IdleTimeout: 90 * time.Second}
	stop := context.AfterFunc(ctx, func() {
		if err := server.Close(); err != nil {
			log.Print(err)
		}
	})
	defer stop()
	a.work.Go(a.schedule)
	log.Printf("Serving Norestic on %s", listener.Addr())
	err = server.Serve(listener)
	cancel()
	a.work.Wait()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(web.Assets, "static")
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
	for _, path := range []string{
		"/{$}", "/overview", "/repositories",
		"/repositories/{id}/snapshots", "/repositories/{id}/snapshots/{snapshot}",
		"/api/status", "/health", "/actuator/health", "/metrics", "/actuator/prometheus",
	} {
		mux.HandleFunc("GET "+path, a.page)
	}
	mux.HandleFunc("GET /admin", a.admin(a.showJobs))
	mux.HandleFunc("GET /download/{id}/{snapshot}", a.admin(a.download))
	for _, path := range []string{
		"GET /repositories/new", "GET /repositories/{id}/edit",
		"POST /repositories/new", "POST /repositories/{id}/{op}",
	} {
		mux.HandleFunc(path, a.admin(a.manageRepository))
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

func serverError(w http.ResponseWriter, err error) {
	log.Print(err)
	http.Error(w, "Internal error. Check server logs.", 500)
}
