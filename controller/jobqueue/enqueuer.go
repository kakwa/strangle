package jobqueue

import "context"

// RunEnqueuer accepts a request to run one playbook now by enqueueing a
// River job. It is implemented by Client and is the narrow view of the
// queue the API layer and the scheduler use: it is satisfied by both the
// scheduler and the manual run endpoints.
type RunEnqueuer interface {
	EnqueueRun(ctx context.Context, project, playbook string, runID uint64, check bool) (string, error)
}
