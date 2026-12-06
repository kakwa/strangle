// Package controller aggregates the macro components the API server talks
// to, so the server's constructor can be handed one controller object
// instead of one argument per component.
package controller

import (
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/controller/jobqueue"
	"github.com/kakwa/strangle/controller/project_manager"
	"github.com/kakwa/strangle/controller/ssh"
	"github.com/kakwa/strangle/model"
)

// Controller holds the controller-layer components the API server depends
// on. Every field may be nil when the corresponding feature is not in use:
// SSH when no project uses the Go-managed SSH transport, Enqueuer when run
// triggering is unavailable, Syncer when no project has a git upstream.
type Controller struct {
	Applier  *ansible_playbook_wrapper.Ansible
	Store    store.Store
	SSH      *ssh.Multi
	Enqueuer jobqueue.RunEnqueuer
	Syncer   project_manager.Syncer
}
