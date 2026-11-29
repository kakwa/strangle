package store

// PlaybookLog is one message emitted for a playbook run outside of a host
// task: a play banner, an Ansible warning, a host-less error, and so on. It is
// stored on the run rather than in task_run_results, which only holds results
// tied to a host and a task.
type PlaybookLog struct {
	// Event names the source of the message, e.g. play_start, warning, error.
	Event string `json:"event,omitempty"`
	// Message is the text Ansible emitted for this event.
	Message string `json:"message"`
}
