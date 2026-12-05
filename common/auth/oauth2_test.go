package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// newOAuthTestProvider stands up a fake OAuth2 provider with token and
// userinfo endpoints. The token endpoint exchanges any code for the token
// "test-token"; the userinfo endpoint serves claims and records the bearer
// token it received.
func newOAuthTestProvider(t *testing.T, claims map[string]interface{}) (authURL, tokenURL, userInfoURL string, tokenSeen *string) {
	t.Helper()
	tokenSeen = new(string)
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("token: parse form: %v", err)
		}
		if r.Form.Get("grant_type") != "authorization_code" {
			t.Errorf("token: grant_type = %q, want authorization_code", r.Form.Get("grant_type"))
		}
		if r.Form.Get("code") == "" {
			t.Error("token: empty code")
		}
		// The client may send credentials in the form or as basic auth;
		// x/oauth2 uses the header by default.
		user, pass, hasAuth := r.BasicAuth()
		if !hasAuth {
			user, pass = r.Form.Get("client_id"), r.Form.Get("client_secret")
		}
		if user == "" || pass == "" {
			t.Error("token: missing client credentials")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"test-token","token_type":"bearer"}`)
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		*tokenSeen = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(claims)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + "/auth", srv.URL + "/token", srv.URL + "/userinfo", tokenSeen
}

func newOAuthTestClient(t *testing.T, cfg OAuth2Config) *OAuth2Client {
	t.Helper()
	c, err := NewOAuth2Client(cfg)
	if err != nil {
		t.Fatalf("NewOAuth2Client() error: %v", err)
	}
	return c
}

func TestOAuth2Validation(t *testing.T) {
	base := OAuth2Config{
		ClientID: "id", ClientSecret: "secret",
		AuthURL: "http://a/auth", TokenURL: "http://a/token", UserInfoURL: "http://a/userinfo",
		RedirectURL: "http://app/cb",
	}
	if _, err := NewOAuth2Client(base); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	for _, mutate := range []struct {
		name   string
		mutate func(*OAuth2Config)
	}{
		{"missing client_id", func(c *OAuth2Config) { c.ClientID = "" }},
		{"missing client_secret", func(c *OAuth2Config) { c.ClientSecret = "" }},
		{"missing auth_url", func(c *OAuth2Config) { c.AuthURL = "" }},
		{"missing token_url", func(c *OAuth2Config) { c.TokenURL = "" }},
		{"missing user_info_url", func(c *OAuth2Config) { c.UserInfoURL = "" }},
		{"missing redirect_url", func(c *OAuth2Config) { c.RedirectURL = "" }},
	} {
		cfg := base
		mutate.mutate(&cfg)
		if _, err := NewOAuth2Client(cfg); err == nil {
			t.Errorf("%s: NewOAuth2Client() succeeded, want error", mutate.name)
		}
	}
}

func TestOAuth2BeginURL(t *testing.T) {
	c := newOAuthTestClient(t, OAuth2Config{
		ClientID: "id", ClientSecret: "secret",
		AuthURL: "http://provider/auth", TokenURL: "http://provider/token",
		UserInfoURL: "http://provider/userinfo", RedirectURL: "http://app/cb",
	})
	state, redirect := c.Begin()
	if state == "" {
		t.Fatal("Begin() returned an empty state")
	}
	u, err := url.Parse(redirect)
	if err != nil {
		t.Fatalf("redirect URL does not parse: %v", err)
	}
	if u.Path != "/auth" {
		t.Errorf("redirect path = %q, want /auth", u.Path)
	}
	q := u.Query()
	if q.Get("state") != state {
		t.Errorf("state in URL = %q, want %q", q.Get("state"), state)
	}
	if q.Get("client_id") != "id" || q.Get("redirect_uri") != "http://app/cb" {
		t.Errorf("client_id/redirect_uri = %q/%q", q.Get("client_id"), q.Get("redirect_uri"))
	}
	if q.Get("response_type") != "code" {
		t.Errorf("response_type = %q, want code", q.Get("response_type"))
	}
	wantScopes := "openid profile email"
	if got := q.Get("scope"); got != wantScopes {
		t.Errorf("scope = %q, want %q (default scopes)", got, wantScopes)
	}
}

func TestOAuth2Complete(t *testing.T) {
	authURL, tokenURL, userInfoURL, tokenSeen := newOAuthTestProvider(t, map[string]interface{}{
		"preferred_username": "alice",
		"email":              "alice@example.com",
		"groups":             []string{"ops", "admins"},
	})
	c := newOAuthTestClient(t, OAuth2Config{
		ClientID: "id", ClientSecret: "secret",
		AuthURL: authURL, TokenURL: tokenURL, UserInfoURL: userInfoURL,
		RedirectURL: "http://app/cb", GroupsClaim: "groups",
	})
	state, _ := c.Begin()

	id, err := c.Complete(context.Background(), state, "auth-code")
	if err != nil {
		t.Fatalf("Complete() error: %v", err)
	}
	if id.Name != "alice" {
		t.Errorf("identity name = %q, want alice", id.Name)
	}
	if len(id.Groups) != 2 || id.Groups[0] != "ops" || id.Groups[1] != "admins" {
		t.Errorf("identity groups = %v, want [ops admins]", id.Groups)
	}
	if want := "Bearer test-token"; *tokenSeen != want {
		t.Errorf("userinfo Authorization = %q, want %q", *tokenSeen, want)
	}

	// The state is single-use.
	if _, err := c.Complete(context.Background(), state, "auth-code"); err != ErrOAuthState {
		t.Errorf("second Complete() = %v, want ErrOAuthState", err)
	}
	// Unknown states are rejected before any provider call.
	if _, err := c.Complete(context.Background(), "nope", "auth-code"); err != ErrOAuthState {
		t.Errorf("Complete(unknown state) = %v, want ErrOAuthState", err)
	}
}

func TestOAuth2IdentityClaimFallbacks(t *testing.T) {
	authURL, tokenURL, userInfoURL, _ := newOAuthTestProvider(t, map[string]interface{}{
		// No preferred_username: the sub claim is the fallback name.
		"sub":   "12345",
		"realm": "master",
	})
	c := newOAuthTestClient(t, OAuth2Config{
		ClientID: "id", ClientSecret: "secret",
		AuthURL: authURL, TokenURL: tokenURL, UserInfoURL: userInfoURL,
		RedirectURL: "http://app/cb",
	})
	state, _ := c.Begin()
	id, err := c.Complete(context.Background(), state, "code")
	if err != nil {
		t.Fatalf("Complete() error: %v", err)
	}
	if id.Name != "12345" {
		t.Errorf("identity name = %q, want the sub fallback", id.Name)
	}

	// A groups claim holding a single comma-separated string also works.
	authURL, tokenURL, userInfoURL, _ = newOAuthTestProvider(t, map[string]interface{}{
		"preferred_username": "bob",
		"groups":             "ops,admins",
	})
	c = newOAuthTestClient(t, OAuth2Config{
		ClientID: "id", ClientSecret: "secret",
		AuthURL: authURL, TokenURL: tokenURL, UserInfoURL: userInfoURL,
		RedirectURL: "http://app/cb", GroupsClaim: "groups",
	})
	state, _ = c.Begin()
	id, err = c.Complete(context.Background(), state, "code")
	if err != nil {
		t.Fatalf("Complete() error: %v", err)
	}
	if len(id.Groups) != 2 || id.Groups[0] != "ops" || id.Groups[1] != "admins" {
		t.Errorf("identity groups = %v, want [ops admins]", id.Groups)
	}

	// Without a username claim at all the exchange fails.
	authURL, tokenURL, userInfoURL, _ = newOAuthTestProvider(t, map[string]interface{}{
		"email": "nobody@example.com",
	})
	c = newOAuthTestClient(t, OAuth2Config{
		ClientID: "id", ClientSecret: "secret",
		AuthURL: authURL, TokenURL: tokenURL, UserInfoURL: userInfoURL,
		RedirectURL: "http://app/cb",
	})
	state, _ = c.Begin()
	if _, err := c.Complete(context.Background(), state, "code"); err != ErrOAuthIdentity {
		t.Errorf("Complete() without username = %v, want ErrOAuthIdentity", err)
	}
}

func TestOAuth2StateExpiry(t *testing.T) {
	c := newOAuthTestClient(t, OAuth2Config{
		ClientID: "id", ClientSecret: "secret",
		AuthURL: "http://provider/auth", TokenURL: "http://provider/token",
		UserInfoURL: "http://provider/userinfo", RedirectURL: "http://app/cb",
	})
	c.stateTTL = time.Millisecond
	state, _ := c.Begin()
	time.Sleep(5 * time.Millisecond)
	if _, err := c.Complete(context.Background(), state, "code"); err != ErrOAuthState {
		t.Errorf("Complete() after state expiry = %v, want ErrOAuthState", err)
	}
}

func TestOAuth2TokenEndpointFailure(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":"invalid_grant"}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c := newOAuthTestClient(t, OAuth2Config{
		ClientID: "id", ClientSecret: "secret",
		AuthURL: srv.URL + "/auth", TokenURL: srv.URL + "/token",
		UserInfoURL: srv.URL + "/userinfo", RedirectURL: "http://app/cb",
	})
	state, _ := c.Begin()
	if _, err := c.Complete(context.Background(), state, "code"); err == nil || !strings.Contains(err.Error(), "exchange") {
		t.Errorf("Complete() = %v, want an exchange error", err)
	}
}
