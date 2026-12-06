package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/kakwa/strangle/common/auth"
	"github.com/kakwa/strangle/tests/testutil"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Token store", func() {
	It("creates, looks up, lists and removes tokens", func() {
		d, dsn := openTestDB(GinkgoT())
		defer d.Close()

		ctx := context.Background()
		tokens := d.Tokens()
		const owner, project, name = "admin", "home", "ci"

		raw, tok, err := tokens.Create(ctx, owner, project, name, 0)
		Expect(err).ToNot(HaveOccurred())
		Expect(raw).To(HavePrefix(auth.TokenPrefix))
		Expect(len(raw)).To(Equal(len(auth.TokenPrefix) + 2*auth.TokenRandomSize))
		Expect(tok.Owner).To(Equal(owner))
		Expect(tok.Project).To(Equal(project))
		Expect(tok.Name).To(Equal(name))
		Expect(tok.Prefix).To(Equal(raw[:len(auth.TokenPrefix)+8]))

		_, _, err = tokens.Create(ctx, owner, project, name, 0)
		Expect(err).To(HaveOccurred())
		_, _, err = tokens.Create(ctx, owner, project, "  ", 0)
		Expect(err).To(HaveOccurred())
		_, _, err = tokens.Create(ctx, "other", project, name, 0)
		Expect(err).ToNot(HaveOccurred())

		got, err := tokens.Lookup(ctx, raw)
		Expect(err).ToNot(HaveOccurred())
		Expect(got.Name).To(Equal(name))
		Expect(got.Prefix).To(Equal(tok.Prefix))
		Expect(got.Project).To(Equal(project))
		Expect(got.LastUsedAt).ToNot(BeNil())
		_, err = tokens.Lookup(ctx, auth.TokenPrefix+"0123456789012345678901234567890123456789")
		Expect(err).To(MatchError(errors.Is, auth.ErrNotFound))

		list, err := tokens.List(ctx, owner, project)
		Expect(err).ToNot(HaveOccurred())
		Expect(list).To(HaveLen(1))
		Expect(list[0].Name).To(Equal(name))
		Expect(list[0].Project).To(Equal(project))
		// An empty scope filter disables that filter.
		list, err = tokens.List(ctx, owner, "")
		Expect(err).ToNot(HaveOccurred())
		Expect(list).To(HaveLen(1))

		// The raw value must not be stored anywhere in the table.
		var hash string
		Expect(testutil.SQLDB(GinkgoT(), dsn).QueryRowContext(ctx,
			`SELECT token_hash FROM api_tokens
			 WHERE owner = $1 AND project = $2 AND name = $3`,
			owner, project, name).Scan(&hash)).To(Succeed())
		Expect(strings.Contains(hash, auth.TokenPrefix)).To(BeFalse())
		Expect(hash).To(HaveLen(64))

		// Removing with a different scope must not delete the token.
		Expect(tokens.Remove(ctx, owner, "staging", name)).To(MatchError(errors.Is, auth.ErrNotFound))
		list, err = tokens.List(ctx, owner, project)
		Expect(err).ToNot(HaveOccurred())
		Expect(list).To(HaveLen(1))

		Expect(tokens.Remove(ctx, owner, project, name)).To(Succeed())
		Expect(tokens.Remove(ctx, owner, project, name)).To(MatchError(errors.Is, auth.ErrNotFound))
	})

	It("expires tokens after their ttl and hides them from lookups and lists", func() {
		d, dsn := openTestDB(GinkgoT())
		defer d.Close()

		ctx := context.Background()
		tokens := d.Tokens()
		const owner, project, name = "admin", "home", "short"

		raw, tok, err := tokens.Create(ctx, owner, project, name, time.Minute)
		Expect(err).ToNot(HaveOccurred())
		Expect(tok.Expires).ToNot(BeNil())
		_, err = tokens.Lookup(ctx, raw)
		Expect(err).ToNot(HaveOccurred())

		// Force the expiry into the past.
		Expect(testutil.SQLDB(GinkgoT(), dsn).ExecContext(ctx,
			`UPDATE api_tokens SET expires_at = $1
			 WHERE owner = $2 AND project = $3 AND name = $4`,
			time.Now().Add(-time.Minute), owner, project, name)).To(Succeed())
		_, err = tokens.Lookup(ctx, raw)
		Expect(err).To(MatchError(errors.Is, auth.ErrNotFound))
		list, err := tokens.List(ctx, owner, project)
		Expect(err).ToNot(HaveOccurred())
		Expect(list).To(BeEmpty())
	})

	// TestTokenStoreScoping checks that the project is part of a token's
	// identity: names may be reused across projects, filters select only
	// matching projects, and removal requires the exact scope.
	It("scopes tokens by project and owner", func() {
		d, _ := openTestDB(GinkgoT())
		defer d.Close()

		ctx := context.Background()
		tokens := d.Tokens()
		const owner, name = "admin", "ci"
		scopes := []string{"home", "edge", ""}
		raws := make(map[string]string, len(scopes))
		for _, project := range scopes {
			raw, tok, err := tokens.Create(ctx, owner, project, name, 0)
			Expect(err).ToNot(HaveOccurred())
			Expect(tok.Owner).To(Equal(owner))
			Expect(tok.Project).To(Equal(project))
			Expect(tok.Name).To(Equal(name))
			b, err := json.Marshal(tok)
			Expect(err).ToNot(HaveOccurred())
			Expect(string(b)).To(ContainSubstring(`"project":"` + project + `"`))
			raws[project] = raw
		}

		lookup, err := tokens.Lookup(ctx, raws["home"])
		Expect(err).ToNot(HaveOccurred())
		Expect(lookup.Project).To(Equal("home"))

		// List filters are combined; an empty project disables just that
		// filter. Results are ordered by project, then name.
		listKeys := func(project string) string {
			GinkgoT().Helper()
			list, err := tokens.List(ctx, owner, project)
			Expect(err).ToNot(HaveOccurred())
			keys := make([]string, 0, len(list))
			for _, tok := range list {
				keys = append(keys, tok.Project+":"+tok.Name)
			}
			return strings.Join(keys, ",")
		}
		Expect(listKeys("")).To(Equal(":ci,edge:ci,home:ci"))
		Expect(listKeys("home")).To(Equal("home:ci"))
		Expect(listKeys("staging")).To(BeEmpty())
		list, err := tokens.List(ctx, "other", "")
		Expect(err).ToNot(HaveOccurred())
		Expect(list).To(BeEmpty())

		// Neither a different project nor a different owner may remove it.
		Expect(tokens.Remove(ctx, owner, "staging", name)).To(MatchError(errors.Is, auth.ErrNotFound))
		Expect(tokens.Remove(ctx, "other", "home", name)).To(MatchError(errors.Is, auth.ErrNotFound))
		Expect(listKeys("")).To(Equal(":ci,edge:ci,home:ci"))

		Expect(tokens.Remove(ctx, owner, "home", name)).To(Succeed())
		Expect(listKeys("")).To(Equal(":ci,edge:ci"))
		_, err = tokens.Lookup(ctx, raws["home"])
		Expect(err).To(MatchError(errors.Is, auth.ErrNotFound))
	})
})
