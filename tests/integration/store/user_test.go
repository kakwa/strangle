package store_test

import (
	"context"
	"errors"

	"github.com/kakwa/strangle/common/auth"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("User store", func() {
	It("creates, looks up, lists and removes users", func() {
		d, _ := openTestDB(GinkgoT())
		defer d.Close()

		ctx := context.Background()
		users := d.Users()

		n, err := users.Count(ctx)
		Expect(err).ToNot(HaveOccurred())
		Expect(n).To(Equal(0))

		hash, err := auth.HashPassword("s3cret")
		Expect(err).ToNot(HaveOccurred())
		Expect(users.CreateUser(ctx, "alice", hash)).To(Succeed())
		Expect(users.CreateUser(ctx, "alice", hash)).To(HaveOccurred())
		Expect(users.CreateUser(ctx, "bob", hash)).To(Succeed())
		Expect(users.CreateUser(ctx, "  ", hash)).To(HaveOccurred())

		u, err := users.GetUser(ctx, "alice")
		Expect(err).ToNot(HaveOccurred())
		Expect(u.Name).To(Equal("alice"))
		Expect(u.Hash).To(Equal(hash))
		Expect(auth.VerifyPassword(u.Hash, "s3cret")).To(BeTrue())
		_, err = users.GetUser(ctx, "nobody")
		Expect(err).To(MatchError(errors.Is, auth.ErrNotFound))

		usersList, err := users.ListUsers(ctx)
		Expect(err).ToNot(HaveOccurred())
		Expect(usersList).To(HaveLen(2))
		Expect(usersList[0].Name).To(Equal("alice"))
		Expect(usersList[1].Name).To(Equal("bob"))
		n, err = users.Count(ctx)
		Expect(err).ToNot(HaveOccurred())
		Expect(n).To(Equal(2))

		Expect(users.RemoveUser(ctx, "alice")).To(Succeed())
		_, err = users.GetUser(ctx, "alice")
		Expect(err).To(MatchError(errors.Is, auth.ErrNotFound))
		Expect(users.RemoveUser(ctx, "alice")).To(MatchError(errors.Is, auth.ErrNotFound))
		n, err = users.Count(ctx)
		Expect(err).ToNot(HaveOccurred())
		Expect(n).To(Equal(1))

		// Leave the table empty so a server pointed at the test database does
		// not boot with a stray account (which would enable authentication).
		Expect(users.RemoveUser(ctx, "bob")).To(Succeed())
	})
})
