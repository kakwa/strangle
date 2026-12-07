package auth

import (
	"context"
	"errors"
	"os"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// skipNoLDAP returns the live LDAP URL or skips the test. The URL is the
// STRANGLE_TEST_LDAP_URL of the docker-compose stack (e.g. ldap://127.0.0.1:389).
func skipNoLDAP(t GinkgoTInterface) string {
	t.Helper()
	url := os.Getenv("STRANGLE_TEST_LDAP_URL")
	if url == "" {
		t.Skip("STRANGLE_TEST_LDAP_URL not set")
	}
	return url
}

var _ = Describe("LDAPClient", func() {
	// TestLDAPAuthenticateLive runs a real authentication round trip against
	// the docker-compose LDAP stack. The directory seeds the uid=strangle user
	// and does not allow anonymous reads, so the client binds as the admin
	// service account before searching.
	It("authenticates a live user and rejects wrong credentials", func() {
		url := skipNoLDAP(GinkgoT())
		client, err := NewLDAPClient(LDAPConfig{
			URL:          url,
			BaseDN:       "dc=example,dc=com",
			BindDN:       "cn=admin,dc=example,dc=com",
			BindPassword: "admin",
		})
		Expect(err).ToNot(HaveOccurred())
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		ident, err := client.Authenticate(ctx, "strangle", "strangle")
		Expect(err).ToNot(HaveOccurred())
		Expect(ident.Name).To(Equal("strangle"))

		// A wrong password is rejected with the sentinel credential error.
		_, err = client.Authenticate(ctx, "strangle", "wrong-password")
		Expect(errors.Is(err, ErrLDAPAuth)).To(BeTrue())

		// An unknown user is rejected too.
		_, err = client.Authenticate(ctx, "no-such-user", "whatever")
		Expect(errors.Is(err, ErrLDAPAuth)).To(BeTrue())
	})
})
