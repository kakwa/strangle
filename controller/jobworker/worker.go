// Package jobworker is the worker side of playbook execution: each process
// owns one embedded interpreter and serves playbook runs over JSON-RPC to the
// master's jobmanager.
package jobworker

import (
	"sync"

	"github.com/kakwa/strangle/common/jobprotocol"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/controller/ssh"
)

// Server implements the worker side of the JSON-RPC protocol. It owns the
// embedded Ansible interpreter and the SSH managers.
type Server struct {
	// mu serializes runs: each worker owns exactly one embedded
	// interpreter, and the SSH scope (SetActive) must stay fixed for the
	// whole run, so scope selection and execution are one critical section.
	mu     sync.Mutex
	runner *ansible_playbook_wrapper.Runner
	multi  *ssh.Multi
}

// NewServer returns the worker service backed by the given runner. multi may
// be nil when no playbook uses the Go-managed SSH transport.
func NewServer(runner *ansible_playbook_wrapper.Runner, multi *ssh.Multi) *Server {
	return &Server{runner: runner, multi: multi}
}

// RunPlaybook executes one playbook and returns its exit code, display
// output, structured results and per-host facts. net/rpc runs each call in
// its own goroutine; the mutex keeps runs on this worker from overlapping.
func (s *Server) RunPlaybook(req RunArgs) RunReply {
	s.mu.Lock()
	defer s.mu.Unlock()

	// The bridge carries no scope information, so point the SSH dispatcher
	// at this job's manager for the duration of the run.
	if s.multi != nil {
		if req.Scope != "" {
			if err := s.multi.SetActive(req.Scope); err != nil {
				return RunReply{Error: err.Error()}
			}
		} else {
			s.multi.ClearActive()
		}
	}

	result, err := s.runner.RunDir(req.WorkingDir, req.Args...)
	reply := RunReply{
		ExitCode: result.ExitCode,
		Output:   result.Output,
		Error:    errorString(err),
		Facts:    result.Facts,
		Logs:     result.Logs,
		Errors:   result.Errors,
	}
	for _, h := range result.Hosts {
		reply.Hosts = append(reply.Hosts, jobprotocol.HostCounters{Host: h.Host, TaskCounters: h.TaskCounters})
	}
	for _, ts := range result.Tasks {
		reply.Tasks = append(reply.Tasks, jobprotocol.TaskOutcome{
			Task: ts.Task, Host: ts.Host, Status: ts.Status, Diff: ts.Diff, Error: ts.Error,
		})
	}
	return reply
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
