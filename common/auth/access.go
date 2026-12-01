// Package auth's project access layer maps users to projects. For now
// membership is explicit; groups and project ownership can be layered on
// top of the same interface later.
package auth

import "context"

// ProjectMembership grants one user access to one project.
type ProjectMembership struct {
	Username string `json:"username"`
	Project  string `json:"project"`
}

// Key identifies a project independently of its string representation.
func (m ProjectMembership) Key() string {
	return m.Project
}

// ProjectAccess stores user-to-project memberships. HasAny tells the
// API whether restrictions are configured at all: while no membership exists
// every authenticated user keeps access to every project, so enabling UI
// authentication does not accidentally lock the UI down. The production
// implementation is db.ProjectAccess on PostgreSQL.
type ProjectAccess interface {
	// Add grants access. Adding an existing membership is a no-op.
	Add(ctx context.Context, username, project string) error
	// Remove revokes access. Removing a missing membership is a no-op.
	Remove(ctx context.Context, username, project string) error
	// List returns the memberships, optionally restricted to one user
	// (empty username means all users).
	List(ctx context.Context, username string) ([]ProjectMembership, error)
	// HasAny reports whether at least one membership is configured.
	HasAny(ctx context.Context) (bool, error)
	// Allows reports whether username may use the named project.
	Allows(ctx context.Context, username, project string) (bool, error)
	// Close releases underlying resources.
	Close() error
}
