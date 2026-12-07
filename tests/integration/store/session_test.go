package store_test

import (
	"context"
	"time"

	"github.com/kakwa/strangle/common/auth"
	"github.com/kakwa/strangle/tests/testutil"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Session store", func() {
	It("creates, looks up and destroys sessions", func() {
		d, dsn := openTestDB(GinkgoT())
		defer d.Close()

		ctx := context.Background()
		sessions := d.Sessions()

		raw, err := sessions.Create(ctx, "alice", auth.RoleUser)
		Expect(err).ToNot(HaveOccurred())
		Expect(raw).To(HaveLen(64))

		sess, err := sessions.Lookup(ctx, raw)
		Expect(err).ToNot(HaveOccurred())
		Expect(sess.Username).To(Equal("alice"))
		Expect(sess.Role).To(Equal(auth.RoleUser))
		Expect(sess.Expires.After(time.Now())).To(BeTrue())

		// The raw token must not be stored in the table.
		var hash string
		Expect(testutil.SQLDB(GinkgoT(), dsn).QueryRowContext(ctx,
			`SELECT token_hash FROM sessions WHERE username = $1`, "alice").Scan(&hash)).To(Succeed())
		Expect(hash).To(HaveLen(64))
		Expect(hash).ToNot(Equal(raw))
		Expect(hash).To(Equal(auth.SessionKey(raw)))

		// Unknown token.
		_, err = sessions.Lookup(ctx, "nope")
		Expect(err).To(MatchError(auth.ErrNotFound))

		// Destroy removes the session (idempotent).
		Expect(sessions.Destroy(ctx, raw)).To(Succeed())
		_, err = sessions.Lookup(ctx, raw)
		Expect(err).To(MatchError(auth.ErrNotFound))
		Expect(sessions.Destroy(ctx, raw)).To(Succeed())
	})

	It("expires sessions and removes them on lookup", func() {
		d, dsn := openTestDB(GinkgoT())
		defer d.Close()

		ctx := context.Background()
		sessions := d.Sessions()

		raw, err := sessions.Create(ctx, "alice", auth.RoleAdmin)
		Expect(err).ToNot(HaveOccurred())
		_, err = sessions.Lookup(ctx, raw)
		Expect(err).ToNot(HaveOccurred())

		// Force expiry into the past.
		_, err = testutil.SQLDB(GinkgoT(), dsn).ExecContext(ctx,
			`UPDATE sessions SET expires_at = $1 WHERE username = $2`,
			time.Now().Add(-time.Minute), "alice")
		Expect(err).ToNot(HaveOccurred())

		_, err = sessions.Lookup(ctx, raw)
		Expect(err).To(MatchError(auth.ErrNotFound))

		// Expired row is cleaned up.
		var n int
		Expect(testutil.SQLDB(GinkgoT(), dsn).QueryRowContext(ctx,
			`SELECT COUNT(*) FROM sessions WHERE username = $1`, "alice").Scan(&n)).To(Succeed())
		Expect(n).To(Equal(0))
	})
})
