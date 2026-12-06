package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gogit "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/zap"
)

func TestGit(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Git Suite")
}

var testSig = &object.Signature{
	Name:  "strangle-test",
	Email: "strangle-test@example.com",
	When:  time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
}

func writeFixtureFile(t GinkgoTInterface, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		Fail(fmt.Sprintf("write %s: %v", name, err))
	}
}

// newOrigin builds a local origin repository with go-git:
//
//	main:    c1 -> c3
//	feature: c1 -> c2
//	tag v1.0 on c1
//
// and returns the repository path and the revisions of the three commits.
// HEAD is left on main at c3.
func newOrigin(t GinkgoTInterface) (string, map[string]string) {
	t.Helper()
	origin := filepath.Join(t.TempDir(), "origin")
	repo, err := gogit.PlainInit(origin, false, gogit.WithDefaultBranch(plumbing.ReferenceName("refs/heads/main")))
	if err != nil {
		Fail(fmt.Sprintf("init origin: %v", err))
	}
	wt, err := repo.Worktree()
	if err != nil {
		Fail(fmt.Sprintf("worktree: %v", err))
	}
	commit := func(content, msg string) string {
		t.Helper()
		writeFixtureFile(t, origin, "file.txt", content)
		if _, err := wt.Add("file.txt"); err != nil {
			Fail(fmt.Sprintf("add: %v", err))
		}
		h, err := wt.Commit(msg, &gogit.CommitOptions{Author: testSig})
		if err != nil {
			Fail(fmt.Sprintf("commit %s: %v", msg, err))
		}
		return h.String()
	}
	setBranch := func(name string) {
		t.Helper()
		if err := repo.Storer.SetReference(
			plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.NewBranchReferenceName(name))); err != nil {
			Fail(fmt.Sprintf("set HEAD to %s: %v", name, err))
		}
	}

	c1 := commit("a\n", "c1")
	if err := repo.Storer.SetReference(
		plumbing.NewHashReference(plumbing.NewBranchReferenceName("feature"), plumbing.NewHash(c1))); err != nil {
		Fail(fmt.Sprintf("create feature: %v", err))
	}
	setBranch("feature")
	c2 := commit("b\n", "c2")
	setBranch("main")
	c3 := commit("c\n", "c3")
	if _, err := repo.CreateTag("v1.0", plumbing.NewHash(c1), nil); err != nil {
		Fail(fmt.Sprintf("create tag: %v", err))
	}
	if err := repo.Close(); err != nil {
		Fail(fmt.Sprintf("close origin: %v", err))
	}
	return origin, map[string]string{"c1": c1, "c2": c2, "c3": c3}
}

// commitToOrigin appends a commit with the given file content to the current
// branch of an existing origin repository and returns its revision.
func commitToOrigin(t GinkgoTInterface, origin, content, msg string) string {
	t.Helper()
	repo, err := gogit.PlainOpen(origin)
	if err != nil {
		Fail(fmt.Sprintf("open origin: %v", err))
	}
	defer repo.Close()
	wt, err := repo.Worktree()
	if err != nil {
		Fail(fmt.Sprintf("worktree: %v", err))
	}
	writeFixtureFile(t, origin, "file.txt", content)
	if _, err := wt.Add("file.txt"); err != nil {
		Fail(fmt.Sprintf("add: %v", err))
	}
	h, err := wt.Commit(msg, &gogit.CommitOptions{Author: testSig})
	if err != nil {
		Fail(fmt.Sprintf("commit %s: %v", msg, err))
	}
	return h.String()
}

var _ = Describe("Repo.Sync", func() {
	It("clones the origin on first sync and tracks subsequent updates", func() {
		origin, revs := newOrigin(GinkgoT())
		dir := filepath.Join(GinkgoT().TempDir(), "work")
		repo := New(origin, "main", dir, "", zap.NewNop())

		Expect(repo.IsCloned()).To(BeFalse())

		ctx := context.Background()
		rev, changed, err := repo.Sync(ctx)
		Expect(err).ToNot(HaveOccurred())
		Expect(rev).To(Equal(revs["c3"]))
		Expect(changed).To(BeTrue())
		Expect(repo.IsCloned()).To(BeTrue())
		branch, bRev, err := repo.Status(ctx)
		Expect(err).ToNot(HaveOccurred())
		Expect(branch).To(Equal("main"))
		Expect(bRev).To(Equal(revs["c3"]))

		// No new commits: the revision is unchanged.
		rev, changed, err = repo.Sync(ctx)
		Expect(err).ToNot(HaveOccurred())
		Expect(changed).To(BeFalse())
		Expect(rev).To(Equal(revs["c3"]))

		// A new upstream commit is picked up.
		c4 := commitToOrigin(GinkgoT(), origin, "d\n", "c4")
		rev, changed, err = repo.Sync(ctx)
		Expect(err).ToNot(HaveOccurred())
		Expect(rev).To(Equal(c4))
		Expect(changed).To(BeTrue())

		// Local drift is reset away.
		writeFixtureFile(GinkgoT(), dir, "file.txt", "local drift\n")
		rev, changed, err = repo.Sync(ctx)
		Expect(err).ToNot(HaveOccurred())
		Expect(changed).To(BeFalse())
		Expect(rev).To(Equal(c4))
		content, err := os.ReadFile(filepath.Join(dir, "file.txt"))
		Expect(err).ToNot(HaveOccurred())
		Expect(strings.TrimSpace(string(content))).To(Equal("d"))
	})

	It("switches to the ref set via SetRef", func() {
		origin, revs := newOrigin(GinkgoT())
		dir := filepath.Join(GinkgoT().TempDir(), "work")
		repo := New(origin, "main", dir, "", zap.NewNop())

		ctx := context.Background()
		_, _, err := repo.Sync(ctx)
		Expect(err).ToNot(HaveOccurred())

		repo.SetRef("feature")
		rev, changed, err := repo.Sync(ctx)
		Expect(err).ToNot(HaveOccurred())
		Expect(rev).To(Equal(revs["c2"]))
		Expect(changed).To(BeTrue())
		Expect(repo.Ref()).To(Equal("feature"))
		branch, _, err := repo.Status(ctx)
		Expect(err).ToNot(HaveOccurred())
		Expect(branch).To(Equal("feature"))
	})

	It("checks out a tag in detached state", func() {
		origin, revs := newOrigin(GinkgoT())
		dir := filepath.Join(GinkgoT().TempDir(), "work")
		repo := New(origin, "main", dir, "", zap.NewNop())

		ctx := context.Background()
		_, _, err := repo.Sync(ctx)
		Expect(err).ToNot(HaveOccurred())

		repo.SetRef("v1.0")
		rev, changed, err := repo.Sync(ctx)
		Expect(err).ToNot(HaveOccurred())
		Expect(rev).To(Equal(revs["c1"]))
		Expect(changed).To(BeTrue())
		branch, _, err := repo.Status(ctx)
		Expect(err).ToNot(HaveOccurred())
		Expect(branch).To(Equal("HEAD")) // detached
	})

	It("pins to a specific commit SHA", func() {
		origin, revs := newOrigin(GinkgoT())
		dir := filepath.Join(GinkgoT().TempDir(), "work")
		repo := New(origin, "", dir, "", zap.NewNop())

		ctx := context.Background()
		rev, changed, err := repo.Sync(ctx)
		Expect(err).ToNot(HaveOccurred())
		// An empty ref tracks the default branch.
		Expect(rev).To(Equal(revs["c3"]))
		Expect(changed).To(BeTrue())
		branch, _, err := repo.Status(ctx)
		Expect(err).ToNot(HaveOccurred())
		Expect(branch).To(Equal("main"))

		// Pin to a specific commit.
		repo.SetRef(revs["c2"])
		rev, changed, err = repo.Sync(ctx)
		Expect(err).ToNot(HaveOccurred())
		Expect(rev).To(Equal(revs["c2"]))
		Expect(changed).To(BeTrue())
		branch, _, err = repo.Status(ctx)
		Expect(err).ToNot(HaveOccurred())
		Expect(branch).To(Equal("HEAD")) // detached
	})

	It("tracks new commits on the remote default branch", func() {
		origin, _ := newOrigin(GinkgoT())
		dir := filepath.Join(GinkgoT().TempDir(), "work")
		repo := New(origin, "", dir, "", zap.NewNop())

		ctx := context.Background()
		_, _, err := repo.Sync(ctx)
		Expect(err).ToNot(HaveOccurred())

		// A new commit on the remote default branch is followed.
		c4 := commitToOrigin(GinkgoT(), origin, "d\n", "c4")
		rev, changed, err := repo.Sync(ctx)
		Expect(err).ToNot(HaveOccurred())
		Expect(rev).To(Equal(c4))
		Expect(changed).To(BeTrue())
	})

	It("fails when the origin is missing", func() {
		dir := filepath.Join(GinkgoT().TempDir(), "work")
		repo := New(filepath.Join(GinkgoT().TempDir(), "missing.git"), "main", dir, "", zap.NewNop())

		_, _, err := repo.Sync(context.Background())
		Expect(err).To(HaveOccurred())
		Expect(repo.IsCloned()).To(BeFalse())
	})

	It("fails for an unknown ref", func() {
		origin, _ := newOrigin(GinkgoT())
		dir := filepath.Join(GinkgoT().TempDir(), "work")
		repo := New(origin, "no-such-branch", dir, "", zap.NewNop())

		_, _, err := repo.Sync(context.Background())
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("is not a branch, tag or commit"))
	})

	It("does not leak the token in error messages", func() {
		const token = "super-secret-token-xyz"
		repo := New("https://127.0.0.1:9/x/y.git", "main", filepath.Join(GinkgoT().TempDir(), "work"), token, zap.NewNop())

		_, _, err := repo.Sync(context.Background())
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).ToNot(ContainSubstring(token))
	})
})

var _ = Describe("Repo.Status", func() {
	It("returns an error when the checkout is missing", func() {
		repo := New("unused", "main", GinkgoT().TempDir(), "", zap.NewNop())
		_, _, err := repo.Status(context.Background())
		Expect(err).To(HaveOccurred())
	})
})

var _ = Describe("Repo accessors", func() {
	It("expose the URL, dir and tracked ref", func() {
		repo := New("https://example.com/o/r.git", "main", "/tmp/work", "tok", zap.NewNop())
		Expect(repo.URL()).To(Equal("https://example.com/o/r.git"))
		Expect(repo.Dir()).To(Equal("/tmp/work"))
		Expect(repo.Ref()).To(Equal("main"))
		repo.SetRef("develop")
		Expect(repo.Ref()).To(Equal("develop"))
	})
})

var _ = Describe("clientOptions", func() {
	cases := []struct {
		name  string
		url   string
		token string
		want  int
	}{
		{"https with token", "https://github.com/o/r.git", "sekrit", 1},
		{"https without token", "https://github.com/o/r.git", "", 0},
		{"plain http with token", "http://github.com/o/r.git", "sekrit", 0},
		{"local path with token", "/tmp/origin", "sekrit", 0},
	}
	for _, tc := range cases {
		It(tc.name, func() {
			r := New(tc.url, "", GinkgoT().TempDir(), tc.token, zap.NewNop())
			Expect(len(r.clientOptions())).To(Equal(tc.want))
		})
	}
})

var _ = Describe("redactError", func() {
	It("replaces the token with [REDACTED]", func() {
		r := New("u", "", "", "sekrit-token", zap.NewNop())
		err := r.redactError(errors.New("fatal: using sekrit-token"))
		Expect(err.Error()).To(ContainSubstring("[REDACTED]"))
		Expect(err.Error()).ToNot(ContainSubstring("sekrit-token"))
	})

	It("leaves the error unchanged without a token", func() {
		plain := New("u", "", "", "", zap.NewNop())
		err := plain.redactError(errors.New("fatal: plain"))
		Expect(err.Error()).To(ContainSubstring("plain"))
	})
})
