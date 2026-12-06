package logging

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("New", func() {
	It("builds a logger for every valid level", func() {
		for _, lvl := range []string{"debug", "info", "warn", "warning", "error"} {
			l, err := New(lvl)
			Expect(err).NotTo(HaveOccurred())
			Expect(l).NotTo(BeNil())
			l.Sync()
		}
	})

	It("rejects unknown levels", func() {
		for _, lvl := range []string{"", "verbose", "INFO", "Info"} {
			_, err := New(lvl)
			Expect(err).To(HaveOccurred())
		}
	})
})
