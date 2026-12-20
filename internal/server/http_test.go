package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/romaroman/norestic/internal/restic"
	"github.com/romaroman/norestic/internal/store"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func testApp(t *testing.T) *app {
	t.Helper()
	db, err := store.Open(t.TempDir(), "")
	must(t, err)
	t.Cleanup(func() { db.Close() })
	a := &app{ctx: t.Context(), db: db, jobs: map[int64]string{}, parallel: 2, cli: restic.Client{Binary: "restic", Timeout: time.Minute}}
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
