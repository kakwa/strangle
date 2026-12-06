package logging

import (
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

var _ = Describe("WithWorker", func() {
	It("tags every entry with the worker id and pid", func() {
		core, logs := observer.New(zap.DebugLevel)
		WithWorker(zap.New(core), 7).Sugar().Infow("entry")

		entries := logs.All()
		Expect(entries).To(HaveLen(1))
		fields := entries[0].ContextMap()
		Expect(fields[WorkerIDKey]).To(Equal(int64(7)))
		Expect(fields[PIDKey]).To(Equal(int64(os.Getpid())))
	})

	It("keeps the component field set by WithComponent", func() {
		core, logs := observer.New(zap.DebugLevel)
		worker := WithWorker(zap.New(core), 3)
		WithComponent(worker, ComponentWorker).Infow("entry")

		entries := logs.All()
		Expect(entries).To(HaveLen(1))
		fields := entries[0].ContextMap()
		Expect(fields[ComponentKey]).To(Equal(ComponentWorker))
		Expect(fields[WorkerIDKey]).To(Equal(int64(3)))
	})

	It("returns a no-op logger for a nil logger", func() {
		logger := WithWorker(nil, 0)
		Expect(logger).NotTo(BeNil())
		logger.Sugar().Infow("entry")
	})
})
