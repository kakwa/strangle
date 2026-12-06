package api

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/zap"
)

var _ = Describe("TLS configuration", func() {
	It("keeps the configured certificate and key files", func() {
		s := New(":0", nil, nil, nil, nil, nil, nil, nil, "", zap.NewNop(),
			WithTLS("/etc/strangle/tls.crt", "/etc/strangle/tls.key"))
		cert, key, err := s.tlsFiles()
		Expect(err).ToNot(HaveOccurred())
		Expect(cert).To(Equal("/etc/strangle/tls.crt"))
		Expect(key).To(Equal("/etc/strangle/tls.key"))
	})

	for _, tc := range []struct {
		name string
		cert string
		key  string
	}{
		{name: "cert only", cert: "/only/cert"},
		{name: "key only", key: "/only/key"},
	} {
		It("rejects "+tc.name+" files", func() {
			s := New(":0", nil, nil, nil, nil, nil, nil, nil, "", zap.NewNop(),
				WithTLS(tc.cert, tc.key))
			_, _, err := s.tlsFiles()
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("must be set together"))
		})
	}

	It("selects plain HTTP without the option", func() {
		s := New(":0", nil, nil, nil, nil, nil, nil, nil, "", zap.NewNop())
		cert, key, err := s.tlsFiles()
		Expect(err).ToNot(HaveOccurred())
		Expect(cert).To(BeEmpty())
		Expect(key).To(BeEmpty())
	})
})
