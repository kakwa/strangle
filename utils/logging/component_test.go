package logging

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestLogging(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Logging Suite")
}

var _ = Describe("WithComponent", func() {
	It("tags every entry with the given component", func() {
		core, logs := observer.New(zap.DebugLevel)
		logger := WithComponent(zap.New(core), ComponentAPI)
		logger.Infow("entry")

		entries := logs.All()
		Expect(entries).To(HaveLen(1))
		Expect(entries[0].ContextMap()[ComponentKey]).To(Equal(ComponentAPI))
	})

	It("returns a no-op logger for a nil logger", func() {
		logger := WithComponent(nil, ComponentWorker)
		Expect(logger).NotTo(BeNil())
		// A no-op logger must not panic on use.
		logger.Infow("entry")
	})
})
