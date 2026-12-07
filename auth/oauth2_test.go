package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// newOAuthTestProvider stands up a fake OAuth2 provider with token and
// userinfo endpoints. The token endpoint exchanges any code for the token
// "test-token"; the userinfo endpoint serves claims and records the bearer
// token it received.
func newOAuthTestProvider(t GinkgoTInterface, claims map[string]interface{}) (authURL, tokenURL, userInfoURL string, tokenSeen *string) {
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

func newOAuthTestClient(t GinkgoTInterface, cfg OAuth2Config) *OAuth2Client {
	t.Helper()
	c, err := NewOAuth2Client(cfg)
	Expect(err).ToNot(HaveOccurred())
	return c
}

var _ = Describe("OAuth2Client", func() {
	base := OAuth2Config{
		ClientID: "id", ClientSecret: "secret",
		AuthURL: "http://a/auth", TokenURL: "http://a/token", UserInfoURL: "http://a/userinfo",
		RedirectURL: "http://app/cb",
	}

	It("accepts a complete configuration", func() {
		_, err := NewOAuth2Client(base)
		Expect(err).ToNot(HaveOccurred())
	})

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
		It("rejects a config with "+mutate.name, func() {
			cfg := base
			mutate.mutate(&cfg)
			_, err := NewOAuth2Client(cfg)
			Expect(err).To(HaveOccurred())
		})
	}

	It("returns a state and an authorization URL with the expected query", func() {
		c := newOAuthTestClient(GinkgoT(), OAuth2Config{
			ClientID: "id", ClientSecret: "secret",
			AuthURL: "http://provider/auth", TokenURL: "http://provider/token",
			UserInfoURL: "http://provider/userinfo", RedirectURL: "http://app/cb",
		})
		state, redirect := c.Begin()
		Expect(state).ToNot(BeEmpty())
		u, err := url.Parse(redirect)
		Expect(err).ToNot(HaveOccurred())
		Expect(u.Path).To(Equal("/auth"))
		q := u.Query()
		Expect(q.Get("state")).To(Equal(state))
		Expect(q.Get("client_id")).To(Equal("id"))
		Expect(q.Get("redirect_uri")).To(Equal("http://app/cb"))
		Expect(q.Get("response_type")).To(Equal("code"))
		// The default scopes are requested.
		Expect(q.Get("scope")).To(Equal("openid profile email"))
	})

	It("completes the flow, resolves the identity and sends the bearer token", func() {
		authURL, tokenURL, userInfoURL, tokenSeen := newOAuthTestProvider(GinkgoT(), map[string]interface{}{
			"preferred_username": "alice",
			"email":              "alice@example.com",
			"groups":             []string{"ops", "admins"},
		})
		c := newOAuthTestClient(GinkgoT(), OAuth2Config{
			ClientID: "id", ClientSecret: "secret",
			AuthURL: authURL, TokenURL: tokenURL, UserInfoURL: userInfoURL,
			RedirectURL: "http://app/cb", GroupsClaim: "groups",
		})
		state, _ := c.Begin()

		id, err := c.Complete(context.Background(), state, "auth-code")
		Expect(err).ToNot(HaveOccurred())
		Expect(id.Name).To(Equal("alice"))
		Expect(id.Groups).To(Equal([]string{"ops", "admins"}))
		Expect(*tokenSeen).To(Equal("Bearer test-token"))

		// The state is single-use.
		_, err = c.Complete(context.Background(), state, "auth-code")
		Expect(err).To(Equal(ErrOAuthState))
		// Unknown states are rejected before any provider call.
		_, err = c.Complete(context.Background(), "nope", "auth-code")
		Expect(err).To(Equal(ErrOAuthState))
	})

	It("falls back to the sub claim when there is no username claim", func() {
		authURL, tokenURL, userInfoURL, _ := newOAuthTestProvider(GinkgoT(), map[string]interface{}{
			// No preferred_username: the sub claim is the fallback name.
			"sub":   "12345",
			"realm": "master",
		})
		c := newOAuthTestClient(GinkgoT(), OAuth2Config{
			ClientID: "id", ClientSecret: "secret",
			AuthURL: authURL, TokenURL: tokenURL, UserInfoURL: userInfoURL,
			RedirectURL: "http://app/cb",
		})
		state, _ := c.Begin()
		id, err := c.Complete(context.Background(), state, "code")
		Expect(err).ToNot(HaveOccurred())
		Expect(id.Name).To(Equal("12345"))
	})

	It("reads a groups claim holding a single comma-separated string", func() {
		authURL, tokenURL, userInfoURL, _ := newOAuthTestProvider(GinkgoT(), map[string]interface{}{
			"preferred_username": "bob",
			"groups":             "ops,admins",
		})
		c := newOAuthTestClient(GinkgoT(), OAuth2Config{
			ClientID: "id", ClientSecret: "secret",
			AuthURL: authURL, TokenURL: tokenURL, UserInfoURL: userInfoURL,
			RedirectURL: "http://app/cb", GroupsClaim: "groups",
		})
		state, _ := c.Begin()
		id, err := c.Complete(context.Background(), state, "code")
		Expect(err).ToNot(HaveOccurred())
		Expect(id.Groups).To(Equal([]string{"ops", "admins"}))
	})

	It("fails the exchange when there is no username claim at all", func() {
		authURL, tokenURL, userInfoURL, _ := newOAuthTestProvider(GinkgoT(), map[string]interface{}{
			"email": "nobody@example.com",
		})
		c := newOAuthTestClient(GinkgoT(), OAuth2Config{
			ClientID: "id", ClientSecret: "secret",
			AuthURL: authURL, TokenURL: tokenURL, UserInfoURL: userInfoURL,
			RedirectURL: "http://app/cb",
		})
		state, _ := c.Begin()
		_, err := c.Complete(context.Background(), state, "code")
		Expect(err).To(Equal(ErrOAuthIdentity))
	})

	It("rejects a state once its TTL has elapsed", func() {
		c := newOAuthTestClient(GinkgoT(), OAuth2Config{
			ClientID: "id", ClientSecret: "secret",
			AuthURL: "http://provider/auth", TokenURL: "http://provider/token",
			UserInfoURL: "http://provider/userinfo", RedirectURL: "http://app/cb",
		})
		c.stateTTL = time.Millisecond
		state, _ := c.Begin()
		time.Sleep(5 * time.Millisecond)
		_, err := c.Complete(context.Background(), state, "code")
		Expect(err).To(Equal(ErrOAuthState))
	})

	It("wraps a token endpoint failure as an exchange error", func() {
		mux := http.NewServeMux()
		mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"invalid_grant"}`)
		})
		srv := httptest.NewServer(mux)
		GinkgoT().Cleanup(srv.Close)

		c := newOAuthTestClient(GinkgoT(), OAuth2Config{
			ClientID: "id", ClientSecret: "secret",
			AuthURL: srv.URL + "/auth", TokenURL: srv.URL + "/token",
			UserInfoURL: srv.URL + "/userinfo", RedirectURL: "http://app/cb",
		})
		state, _ := c.Begin()
		_, err := c.Complete(context.Background(), state, "code")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("exchange"))
	})
})
