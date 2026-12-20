package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/oauth2"
)

type auth struct {
	lock            sync.Mutex
	sessions        map[string]time.Time
	setup           string
	secure, private bool
	oauth           *oauth2.Config
	verifier        *oidc.IDTokenVerifier
	subjects        []string
	firstAdmin      bool
}

func (a *app) initAuth() error {
	a.sessions = map[string]time.Time{}
	var err error
	a.secure, err = strconv.ParseBool(env("NORESTIC_SECURE_COOKIE", "false"))
	if err != nil {
		return errors.New("invalid NORESTIC_SECURE_COOKIE")
	}
	a.private, err = strconv.ParseBool(env("NORESTIC_PRIVATE", "false"))
	if err != nil {
		return errors.New("invalid NORESTIC_PRIVATE")
	}
	a.firstAdmin, err = strconv.ParseBool(env("OIDC_FIRST_ADMIN", "false"))
	if err != nil {
		return errors.New("invalid OIDC_FIRST_ADMIN")
	}
	if issuer := os.Getenv("OIDC_ISSUER"); issuer != "" || a.firstAdmin || os.Getenv("OIDC_CLIENT_ID") != "" {
		id, secret, redirect := os.Getenv("OIDC_CLIENT_ID"), os.Getenv("OIDC_CLIENT_SECRET"), os.Getenv("OIDC_REDIRECT_URL")
		if !strings.HasPrefix(issuer, "https://") || !strings.HasPrefix(redirect, "https://") || id == "" || secret == "" {
			return errors.New("OIDC requires HTTPS issuer and redirect URL, client ID and secret")
		}
		subjects := strings.TrimSpace(os.Getenv("OIDC_ADMIN_SUBJECTS"))
		if a.firstAdmin == (subjects != "") {
			return errors.New("set exactly one of OIDC_ADMIN_SUBJECTS or OIDC_FIRST_ADMIN=true")
		}
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		defer cancel()
		p, err := oidc.NewProvider(ctx, issuer)
		if err != nil {
			return err
		}
		a.oauth = &oauth2.Config{ClientID: id, ClientSecret: secret, RedirectURL: redirect, Endpoint: p.Endpoint(), Scopes: []string{oidc.ScopeOpenID}}
		a.verifier = p.Verifier(&oidc.Config{ClientID: id})
		a.subjects = strings.Split(subjects, ",")
		a.secure = true
		return nil
	}
	var exists bool
	if err := a.db.QueryRow("SELECT EXISTS(SELECT 1 FROM admin)").Scan(&exists); err != nil {
		return err
	}
	if !exists {
		a.setup = env("NORESTIC_SETUP_TOKEN", token())
		if os.Getenv("NORESTIC_SETUP_TOKEN") == "" {
			log.Printf("One-time setup token: %s", a.setup)
		}
	}
	return nil
}

// Browsers share cookies across ports. Keep co-hosted instances signed in separately.
func cookieName(r *http.Request, name string) string {
	if _, port, err := net.SplitHostPort(r.Host); err == nil {
		return name + "_" + port
	}
	return name
}

func (a *auth) access(r *http.Request) (admin, setup bool) {
	a.lock.Lock()
	defer a.lock.Unlock()
	if c, err := r.Cookie(cookieName(r, "norestic")); err == nil {
		admin = a.sessions[c.Value].After(time.Now())
	}
	return admin, a.setup != ""
}

func (a *auth) cookie(w http.ResponseWriter, name, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: age, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: a.secure})
}

func (a *auth) signedIn(w http.ResponseWriter, r *http.Request) {
	a.lock.Lock()
	defer a.lock.Unlock()
	for k, expires := range a.sessions {
		if time.Now().After(expires) {
			delete(a.sessions, k)
		}
	}
	key := token()
	a.sessions[key] = time.Now().Add(12 * time.Hour)
	a.cookie(w, cookieName(r, "norestic"), key, 12*3600)
	next := "/"
	if c, err := r.Cookie(cookieName(r, "norestic_return")); err == nil && c.Value == "overview" {
		next = "/overview"
		a.cookie(w, c.Name, "", -1)
	}
	http.Redirect(w, r, next, 303)
}

func (a *app) login(w http.ResponseWriter, r *http.Request) {
	admin, setup := a.access(r)
	path := r.URL.Path
	if r.Method == "POST" && path == "/logout" {
		if c, err := r.Cookie(cookieName(r, "norestic")); err == nil {
			a.lock.Lock()
			delete(a.sessions, c.Value)
			a.lock.Unlock()
		}
		a.cookie(w, cookieName(r, "norestic"), "", -1)
		if a.private && a.oauth != nil {
			render(w, "signed-out", pageData{})
			return
		}
		http.Redirect(w, r, "/", 303)
		return
	}
	if a.oauth != nil {
		if r.Method == "GET" && path == "/login" {
			state := token()
			verifier := oauth2.GenerateVerifier()
			a.cookie(w, cookieName(r, "norestic_state"), state+"."+verifier, 300)
			http.Redirect(w, r, a.oauth.AuthCodeURL(state, oidc.Nonce(state), oauth2.S256ChallengeOption(verifier)), 302)
			return
		}
		if r.Method == "GET" && path == "/callback" && a.oidcLogin(w, r) {
			a.signedIn(w, r)
			return
		}
		http.Error(w, "Sign-in denied", 403)
		return
	}
	if setup && path != "/setup" {
		http.Redirect(w, r, "/setup", 303)
		return
	}
	if (!setup && path == "/setup") || path == "/logout" || path == "/callback" || path == "/password" && !admin {
		http.NotFound(w, r)
		return
	}
	if r.Method == "GET" {
		render(w, "login", pageData{Setup: setup, Password: path == "/password", Admin: admin})
		return
	}
	if r.Method != "POST" {
		http.Error(w, "POST required", 405)
		return
	}
	name := strings.TrimSpace(r.PostFormValue("username"))
	pass := r.PostFormValue("password")
	if setup {
		a.lock.Lock()
		ok := a.setup != "" && subtle.ConstantTimeCompare([]byte(a.setup), []byte(r.PostFormValue("token"))) == 1
		a.lock.Unlock()
		if !ok || name == "" {
			http.Error(w, "Invalid setup token or username", 403)
			return
		}
	} else {
		var user string
		var hash []byte
		err := a.db.QueryRow("SELECT username,password FROM admin WHERE id=1").Scan(&user, &hash)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			serverError(w, err)
			return
		}
		if bcrypt.CompareHashAndPassword(hash, []byte(pass)) != nil || (path == "/login" && name != user) {
			http.Error(w, "Invalid credentials", 401)
			return
		}
		if path == "/login" {
			a.signedIn(w, r)
			return
		}
		pass = r.PostFormValue("new")
	}
	if len(pass) < 12 || len(pass) > 72 {
		http.Error(w, "Use a password of 12–72 bytes", 400)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pass), 12)
	if err != nil {
		serverError(w, err)
		return
	}
	if setup {
		_, err = a.db.Exec("INSERT INTO admin VALUES(1,?,?)", name, hash)
	} else {
		_, err = a.db.Exec("UPDATE admin SET password=? WHERE id=1", hash)
	}
	if err != nil {
		serverError(w, err)
		return
	}
	a.lock.Lock()
	clear(a.sessions)
	a.setup = ""
	a.lock.Unlock()
	a.signedIn(w, r)
}

func (a *app) oidcLogin(w http.ResponseWriter, r *http.Request) bool {
	cookie, err := r.Cookie(cookieName(r, "norestic_state"))
	a.cookie(w, cookieName(r, "norestic_state"), "", -1)
	if err != nil {
		return false
	}
	state, verifier, ok := strings.Cut(cookie.Value, ".")
	if !ok || state == "" || verifier == "" || r.URL.Query().Get("state") != state || r.URL.Query().Get("code") == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	t, err := a.oauth.Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(verifier))
	if err != nil {
		return false
	}
	raw, _ := t.Extra("id_token").(string)
	id, err := a.verifier.Verify(ctx, raw)
	if err != nil || id.Nonce != state || id.Subject == "" {
		return false
	}
	if !a.firstAdmin {
		return slices.Contains(a.subjects, id.Subject)
	}
	owner, err := a.db.claimOwner(id.Issuer, id.Subject)
	if err != nil {
		log.Print("OIDC owner lookup failed")
	}
	return err == nil && owner
}
