package main

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"golang.org/x/oauth2"
)

func TestOIDC(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	must(t, err)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, nil)
	must(t, err)
	var issuer string
	var pending sync.Map
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var body object
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			body = object{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys"}
		case "/keys":
			body = object{"keys": []jose.JSONWebKey{{Key: &key.PublicKey, Use: "sig", Algorithm: "RS256"}}}
		case "/token":
			user, pass, ok := r.BasicAuth()
			params, exists := pending.LoadAndDelete(r.FormValue("code"))
			if !ok || user != "monitor" || pass != "test-secret" || !exists {
				http.Error(w, "invalid request", 400)
				return
			}
			p := params.(url.Values)
			if p.Get("code_challenge") != oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) {
				http.Error(w, "invalid PKCE", 400)
				return
			}
			raw, err := jwt.Signed(signer).Claims(object{"iss": issuer, "aud": "monitor", "sub": p.Get("sub"), "nonce": p.Get("nonce"), "exp": time.Now().Add(time.Minute).Unix(), "iat": time.Now().Unix()}).Serialize()
			if err != nil {
				t.Error(err)
				http.Error(w, "token error", 500)
				return
			}
			body = object{"token_type": "Bearer", "access_token": "unused", "id_token": raw}
		default:
			http.NotFound(w, r)
			return
		}
		if err := json.NewEncoder(w).Encode(body); err != nil {
			t.Error(err)
		}
	}))
	defer provider.Close()
	issuer = provider.URL
	ctx := oidc.ClientContext(t.Context(), provider.Client())
	dir := t.TempDir()
	t.Setenv("OIDC_ISSUER", issuer)
	t.Setenv("OIDC_REDIRECT_URL", "https://monitor.invalid/callback")
	t.Setenv("OIDC_CLIENT_ID", "monitor")
	t.Setenv("OIDC_CLIENT_SECRET", "test-secret")
	t.Setenv("OIDC_ADMIN_SUBJECTS", "")
	t.Setenv("OIDC_FIRST_ADMIN", "true")
	t.Setenv("NORESTIC_PRIVATE", "true")
	open := func() *app {
		db, err := openStore(dir, "")
		must(t, err)
		a := &app{ctx: ctx, db: db}
		must(t, a.initAuth())
		return a
	}
	a := open()
	h := a.routes()
	w := request(t, h, "/overview", nil, nil, 303)
	back := w.Result().Cookies()[0]
	flow := func(subject string, badNonce bool, want int) *http.Cookie {
		t.Helper()
		login := request(t, h, "/login", nil, nil, 302).Result()
		target, err := login.Location()
		must(t, err)
		params := target.Query()
		state := params.Get("state")
		if state == "" || params.Get("nonce") == "" || params.Get("code_challenge_method") != "S256" || params.Get("redirect_uri") != "https://monitor.invalid/callback" {
			t.Fatal("incomplete authorization request")
		}
		cookie := login.Cookies()[0]
		if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
			t.Fatal("insecure OIDC cookie")
		}
		request(t, h, "/callback?code=invalid&state=invalid", nil, cookie, 403)
		if badNonce {
			params.Set("nonce", "wrong")
		}
		params.Set("sub", subject)
		code := token()
		pending.Store(code, params)
		r := httptest.NewRequestWithContext(ctx, "GET", "/callback?code="+code+"&state="+state, nil)
		r.AddCookie(cookie)
		r.AddCookie(back)
		out := httptest.NewRecorder()
		h.ServeHTTP(out, r)
		if out.Code != want {
			t.Fatalf("callback got %d want %d", out.Code, want)
		}
		if want == 303 {
			if out.Header().Get("Location") != "/overview" {
				t.Fatal("lost overview redirect")
			}
			for _, c := range out.Result().Cookies() {
				if c.Name == "norestic" {
					return c
				}
			}
			t.Fatal("missing admin session")
		}
		return nil
	}
	flow("invalid", true, 403)
	session := flow("first", false, 303)
	request(t, h, "/admin", nil, session, 200)
	request(t, h, "/logout", url.Values{}, session, 200)
	request(t, h, "/admin", nil, session, 403)
	must(t, a.db.Close())
	a = open()
	defer a.db.Close()
	h = a.routes()
	flow("second", false, 403)
	request(t, h, "/admin", nil, flow("first", false, 303), 200)
	request(t, h, "/actuator/health", nil, nil, 401)
	if got := request(t, h, "/health", nil, nil, 200).Body.String(); got != "{\"status\":\"UNKNOWN\"}\n" {
		t.Error("health revealed details")
	}
	t.Setenv("OIDC_ADMIN_SUBJECTS", "second")
	if err := a.initAuth(); err == nil {
		t.Fatal("accepted conflicting owner policies")
	}
	t.Setenv("OIDC_FIRST_ADMIN", "false")
	must(t, a.initAuth())
	flow("first", false, 403)
	flow("second", false, 303)
}

func TestOneOIDCOwner(t *testing.T) {
	a := testApp(t)
	results := make(chan bool, 2)
	for _, user := range []string{"one", "two"} {
		go func() {
			ok, err := a.db.claimOwner("https://id.invalid", user)
			if err != nil {
				t.Error(err)
			}
			results <- ok
		}()
	}
	if <-results == <-results {
		t.Fatal("expected exactly one owner")
	}
	for _, user := range []string{"one", "two"} {
		ok, err := a.db.claimOwner("https://different.invalid", user)
		must(t, err)
		if ok {
			t.Fatal("another issuer claimed this account")
		}
	}
}
