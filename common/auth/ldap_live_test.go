package auth

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

// skipNoLDAP returns the live LDAP URL or skips the test. The URL is the
// STRANGLE_TEST_LDAP_URL of the docker-compose stack (e.g. ldap://127.0.0.1:389).
func skipNoLDAP(t *testing.T) string {
	t.Helper()
	url := os.Getenv("STRANGLE_TEST_LDAP_URL")
	if url == "" {
		t.Skip("STRANGLE_TEST_LDAP_URL not set")
	}
	return url
}

// TestLDAPAuthenticateLive runs a real authentication round trip against the
// docker-compose LDAP stack. The directory seeds the uid=strangle user and
// does not allow anonymous reads, so the client binds as the admin service
// account before searching.
func TestLDAPAuthenticateLive(t *testing.T) {
	url := skipNoLDAP(t)
	client, err := NewLDAPClient(LDAPConfig{
		URL:          url,
		BaseDN:       "dc=example,dc=com",
		BindDN:       "cn=admin,dc=example,dc=com",
		BindPassword: "admin",
	})
	if err != nil {
		t.Fatalf("NewLDAPClient: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	ident, err := client.Authenticate(ctx, "strangle", "strangle")
	if err != nil {
		t.Fatalf("Authenticate(strangle, strangle): %v", err)
	}
	if ident.Name != "strangle" {
		t.Errorf("identity name = %q, want strangle", ident.Name)
	}

	// A wrong password is rejected with the sentinel credential error.
	if _, err := client.Authenticate(ctx, "strangle", "wrong-password"); !errors.Is(err, ErrLDAPAuth) {
		t.Errorf("Authenticate with a wrong password: err = %v, want ErrLDAPAuth", err)
	}

	// An unknown user is rejected too.
	if _, err := client.Authenticate(ctx, "no-such-user", "whatever"); !errors.Is(err, ErrLDAPAuth) {
		t.Errorf("Authenticate with an unknown user: err = %v, want ErrLDAPAuth", err)
	}
}
