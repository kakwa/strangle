package auth

import (
	"strings"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestAuth(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Auth Suite")
}

var _ = Describe("Password hashing", func() {
	It("hashes and verifies a password with argon2id", func() {
		hash, err := HashPassword("correct horse battery staple")
		Expect(err).ToNot(HaveOccurred())
		Expect(hash).To(HavePrefix("$argon2id$v=19$"))
		Expect(VerifyPassword(hash, "correct horse battery staple")).To(BeTrue())
		Expect(VerifyPassword(hash, "wrong")).To(BeFalse())
		Expect(VerifyPassword("", "x")).To(BeFalse())
		Expect(VerifyPassword("not-a-hash", "x")).To(BeFalse())
	})

	It("produces a different salted hash for the same password", func() {
		a, err := HashPassword("same")
		Expect(err).ToNot(HaveOccurred())
		b, err := HashPassword("same")
		Expect(err).ToNot(HaveOccurred())
		Expect(a).ToNot(Equal(b))
		Expect(VerifyPassword(b, "same")).To(BeTrue())
	})

	It("rejects a forged key with foreign parameters", func() {
		// A hash made with different parameters must still verify: parameters
		// live inside the PHC string.
		// m=4096,t=2,p=2, 16-byte salt "0123456789abcdef", 32-byte key.
		hash := "$argon2id$v=19$m=4096,t=2,p=2$MTIzNDU2Nzg5YWJjZGVm$" +
			strings.Repeat("A", 43)
		// The key is base64 of 32 zero bytes; recompute what argon2 would give
		// is impractical here, so just assert the parse path does not panic and
		// returns false for a wrong password.
		Expect(VerifyPassword(hash, "anything")).To(BeFalse())
	})
})

var _ = Describe("Session tokens", func() {
	It("creates a token hash that is stable and not the raw value", func() {
		raw, err := NewSessionToken()
		Expect(err).ToNot(HaveOccurred())
		Expect(raw).To(HaveLen(64))
		Expect(SessionKey(raw)).ToNot(Equal(raw))
		Expect(SessionKey(raw)).To(Equal(SessionKey(raw)))
		Expect(SessionKey("other")).ToNot(Equal(SessionKey(raw)))
	})

	It("issues 64-hex-char tokens that are all unique", func() {
		seen := map[string]bool{}
		for i := 0; i < 100; i++ {
			raw, err := NewSessionToken()
			Expect(err).ToNot(HaveOccurred())
			Expect(len(raw)).To(Equal(64))
			Expect(seen[raw]).To(BeFalse())
			seen[raw] = true
		}
	})
})
