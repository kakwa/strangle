// Package jobworker is the worker side of playbook execution: each process
// owns one embedded interpreter and serves playbook runs over JSON-RPC to the
// master's jobmanager.
package jobworker

import (
	"os"
	"sync"

	"github.com/kakwa/strangle/common/jobprotocol"
	"github.com/kakwa/strangle/common/logging"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/controller/ssh"
	"go.uber.org/zap"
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
	// secrets resolves the values of a run's declared secret names; it is nil
	// when the worker has no store, in which case no playbook may declare
	// secrets.
	secrets SecretProvider
	// scratch is the worker's private directory, where the per-run secrets
	// file is created and removed.
	scratch string
	logger  *zap.SugaredLogger
}

// NewServer returns the worker service backed by the given runner. multi may
// be nil when no playbook uses the Go-managed SSH transport. secrets may be
// nil when the worker has no store; scratch is the worker's private directory
// (used for the per-run secrets file) and may be empty when the system temp
// dir is used.
func NewServer(runner *ansible_playbook_wrapper.Runner, multi *ssh.Multi, secrets SecretProvider, scratch string, logger *zap.Logger) *Server {
	if scratch == "" {
		scratch = os.TempDir()
	}
	return &Server{
		runner:  runner,
		multi:   multi,
		secrets: secrets,
		scratch: scratch,
		logger:  logging.WithComponent(logger, logging.ComponentWorker),
	}
}

// RunPlaybook executes one playbook and returns its exit code, structured
// results and per-host facts. net/rpc runs each call in its own goroutine;
// the mutex keeps runs on this worker from overlapping.
func (s *Server) RunPlaybook(req RunArgs) RunReply {
	s.mu.Lock()
	defer s.mu.Unlock()

	args, scrub, cleanup, err := s.injectSecrets(req)
	defer cleanup()
	if err != nil {
		s.logger.Errorw("worker secret injection failed",
			"working_dir", req.WorkingDir,
			"secrets", req.Secrets,
			"error", err,
		)
		return RunReply{Error: err.Error()}
	}

	s.logger.Infow("worker running playbook",
		"working_dir", req.WorkingDir,
		"scope", req.Scope,
		"args", args,
	)

	// The bridge carries no scope information, so point the SSH dispatcher
	// at this job's manager for the duration of the run.
	if s.multi != nil {
		if req.Scope != "" {
			if err := s.multi.SetActive(req.Scope); err != nil {
				s.logger.Errorw("worker SSH scope failed",
					"scope", req.Scope, "error", err)
				return RunReply{Error: err.Error()}
			}
		} else {
			s.multi.ClearActive()
		}
	}

	result, err := s.runner.RunDir(req.WorkingDir, args...)
	redactResult(&result, scrub)
	reply := RunReply{
		ExitCode: result.ExitCode,
		Error:    redact(errorString(err), scrub),
		Facts:    result.Facts,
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

	fields := []any{
		"working_dir", req.WorkingDir,
		"exit_code", reply.ExitCode,
		"hosts", len(reply.Hosts),
		"tasks", len(reply.Tasks),
	}
	if reply.Error != "" {
		fields = append(fields, "error", reply.Error)
	}
	if reply.Error != "" || reply.ExitCode != 0 {
		s.logger.Errorw("worker playbook failed", fields...)
	} else {
		s.logger.Infow("worker playbook finished", fields...)
	}
	return reply
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
