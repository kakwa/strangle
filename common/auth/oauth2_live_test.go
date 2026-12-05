package auth

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// skipNoKeycloak returns the live Keycloak base URL (e.g.
// http://127.0.0.1:10443) or skips the test.
func skipNoKeycloak(t *testing.T) string {
	t.Helper()
	base := os.Getenv("STRANGLE_TEST_KEYCLOAK_URL")
	if base == "" {
		t.Skip("STRANGLE_TEST_KEYCLOAK_URL not set")
	}
	return strings.TrimRight(base, "/")
}

// TestOAuth2LiveProviderWiring checks that the configured Keycloak provider is
// reachable and that Begin() points the browser at its auth endpoint. The full
// authorization-code exchange needs a registered client and a browser, which
// the offline httptest unit tests in oauth2_test.go exercise instead; this
// live test only validates the environment wiring.
func TestOAuth2LiveProviderWiring(t *testing.T) {
	base := skipNoKeycloak(t)
	realm := "master"
	clientID := os.Getenv("STRANGLE_TEST_OAUTH2_CLIENT_ID")
	if clientID == "" {
		clientID = "strangle"
	}
	// The secret is only consumed by the token exchange, which this test does
	// not perform; a placeholder keeps the constructor's validation happy.
	secret := os.Getenv("STRANGLE_TEST_OAUTH2_CLIENT_SECRET")
	if secret == "" {
		secret = "placeholder"
	}
	client, err := NewOAuth2Client(OAuth2Config{
		ClientID:     clientID,
		ClientSecret: secret,
		AuthURL:      base + "/realms/" + realm + "/protocol/openid-connect/auth",
		TokenURL:     base + "/realms/" + realm + "/protocol/openid-connect/token",
		UserInfoURL:  base + "/realms/" + realm + "/protocol/openid-connect/userinfo",
		RedirectURL:  "http://127.0.0.1:8080/api/v1/login/oauth2/callback",
	})
	if err != nil {
		t.Fatalf("NewOAuth2Client: %v", err)
	}

	// The provider's auth endpoint must answer (Keycloak returns a login page
	// or an error page; either is a reachable response, not a connection error).
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	state, providerURL := client.Begin()
	if state == "" {
		t.Fatal("Begin() returned an empty state")
	}
	u, err := url.Parse(providerURL)
	if err != nil {
		t.Fatalf("Begin() returned an unparseable URL %q: %v", providerURL, err)
	}
	// The state is appended as a query param, so the scheme/host/path of the
	// redirect must still be the configured auth endpoint.
	if got := u.Scheme + u.Host + u.Path; got != parseBase(t, client.cfg.AuthURL) {
		t.Errorf("Begin() URL %q does not point at the configured auth endpoint %q", providerURL, client.cfg.AuthURL)
	}
	if q := u.Query().Get("state"); q != state {
		t.Errorf("Begin() URL state = %q, want the issued state %q", q, state)
	}
	if q := u.Query().Get("client_id"); q != clientID {
		t.Errorf("Begin() URL client_id = %q, want %q", q, clientID)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, providerURL, nil)
	if err != nil {
		t.Fatalf("build auth request: %v", err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: provider unreachable: %v", providerURL, err)
	}
	_ = res.Body.Close()
	if res.StatusCode >= 500 {
		t.Errorf("auth endpoint returned status %d, the provider is not healthy", res.StatusCode)
	}

	// A state that was never issued is refused.
	if _, err := client.Complete(ctx, "not-issued", "any-code"); !errors.Is(err, ErrOAuthState) {
		t.Errorf("Complete with an unknown state: err = %v, want ErrOAuthState", err)
	}
}

// parseBase returns the scheme://host/path of a URL, for comparing the
// endpoint a redirect points at.
func parseBase(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return u.Scheme + u.Host + u.Path
}
