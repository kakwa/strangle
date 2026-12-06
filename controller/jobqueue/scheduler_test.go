package jobqueue

import (
	"context"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/zap"
)

type callCounter struct {
	mu    sync.Mutex
	calls map[string]int
}

func newCallCounter() *callCounter { return &callCounter{calls: map[string]int{}} }

func (c *callCounter) run(_ context.Context, project, playbook string) error {
	c.mu.Lock()
	c.calls[project+"/"+playbook]++
	c.mu.Unlock()
	return nil
}

func (c *callCounter) count(key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls[key]
}

func waitFor(t GinkgoTInterface, what string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func startScheduler(t GinkgoTInterface, s *Scheduler) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("scheduler did not stop after cancellation")
		}
	})
}

var _ = Describe("Scheduler", func() {
	It("runs each explicit schedule independently", func() {
		counter := newCallCounter()
		s := New("@every 1h", func() []Job {
			return []Job{
				{Project: "fast", Playbook: "pb", Schedule: "@every 1s"},
				{Project: "slow", Playbook: "pb", Schedule: "@every 1h"},
				{Project: "fallback", Playbook: "pb"}, // inherits the 1h fallback
			}
		}, counter.run, zap.NewNop())
		// Tests can inspect the unexported reconcile interval because they live
		// in the same package; production uses the 10-second default.
		s.reconcileInterval = 10 * time.Millisecond
		startScheduler(GinkgoT(), s)

		waitFor(GinkgoT(), "the fast job to run 3 times", func() bool { return counter.count("fast/pb") >= 3 })
		Expect(counter.count("slow/pb")).To(Equal(0), "slow job should not run before its first tick")
		Expect(counter.count("fallback/pb")).To(Equal(0), "fallback job should not run before its first tick")
	})

	It("uses the fallback schedule for jobs without one", func() {
		counter := newCallCounter()
		s := New("@every 1s", func() []Job {
			return []Job{{Project: "inherits", Playbook: "pb"}} // no explicit schedule
		}, counter.run, zap.NewNop())
		s.reconcileInterval = 10 * time.Millisecond
		startScheduler(GinkgoT(), s)

		waitFor(GinkgoT(), "the fallback job to run twice", func() bool { return counter.count("inherits/pb") >= 2 })
	})

	It("reconciles the live job list", func() {
		counter := newCallCounter()
		var mu sync.Mutex
		jobs := []Job{{Project: "old", Playbook: "pb", Schedule: "@every 1s"}}
		provider := func() []Job {
			mu.Lock()
			defer mu.Unlock()
			return append([]Job(nil), jobs...)
		}
		setJobs := func(next ...Job) {
			mu.Lock()
			jobs = next
			mu.Unlock()
		}

		s := New("", provider, counter.run, zap.NewNop())
		s.reconcileInterval = 10 * time.Millisecond
		startScheduler(GinkgoT(), s)
		waitFor(GinkgoT(), "the old job to run", func() bool { return counter.count("old/pb") >= 1 })

		setJobs(Job{Project: "new", Playbook: "pb", Schedule: "@every 1s"})
		waitFor(GinkgoT(), "the new job to run", func() bool { return counter.count("new/pb") >= 1 })
		oldAtSwitch := counter.count("old/pb")
		time.Sleep(2 * time.Second)
		Expect(counter.count("old/pb")).To(Equal(oldAtSwitch), "removed job must not run after being reconciled out")
	})
})
