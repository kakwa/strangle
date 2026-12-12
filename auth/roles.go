package auth

import (
	"fmt"
	"strings"
)

// Role is a coarse permission level assigned to an authenticated identity.
// Roles are ordered: none < viewer < machine < user < secret-manager < admin.
type Role string

// The built-in roles.
const (
	// RoleNone grants no access. It is only valid as the configured default
	// role, to deny authenticated identities that match no explicit mapping.
	RoleNone Role = "none"
	// RoleViewer can read projects, runs and hosts.
	RoleViewer Role = "viewer"
	// RoleMachine is a machine-to-machine identity. On top of viewer
	// reads it can reach the secret version ticker and the project sync
	// hook; it cannot trigger runs or manage resources. It ranks above
	// viewer so an explicit machine mapping survives the
	// highest-role-wins resolution against a viewer default.
	RoleMachine Role = "machine"
	// RoleUser can trigger runs, accept host keys and manage run
	// artifacts on top of viewer access.
	RoleUser Role = "user"
	// RoleSecretManager can manage secrets and SSH keys on top of user
	// access. API tokens, projects and users stay admin territory.
	RoleSecretManager Role = "secret-manager"
	// RoleAdmin can manage projects, users and tokens on top of
	// secret-manager access.
	RoleAdmin Role = "admin"
)

// ParseRole parses a role name from configuration or an identity claim.
func ParseRole(s string) (Role, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "none":
		return RoleNone, nil
	case "machine":
		return RoleMachine, nil
	case "viewer":
		return RoleViewer, nil
	case "user":
		return RoleUser, nil
	case "secret-manager":
		return RoleSecretManager, nil
	case "admin":
		return RoleAdmin, nil
	default:
		return "", fmt.Errorf("auth: unknown role %q (want none, machine, viewer, user, secret-manager or admin)", s)
	}
}

func (r Role) rank() int {
	switch r {
	case RoleAdmin:
		return 5
	case RoleSecretManager:
		return 4
	case RoleUser:
		return 3
	case RoleMachine:
		return 2
	case RoleViewer:
		return 1
	case RoleNone:
		return 0
	case "":
		return 1 // the zero role ranks at viewer level
	default:
		return -1
	}
}

// AtLeast reports whether r grants at least the requested role.
func (r Role) AtLeast(other Role) bool {
	return r.rank() >= other.rank()
}

// RoleSettings maps identities to roles. Global resolution takes the highest
// of: the default role and the roles configured for each of the user's
// groups. Projects may carry their own group-to-role mappings (Projects),
// which only ever raise the role for that one project (see ResolveFor).
// Local accounts have no groups; their roles are stored with the account
// itself (see ResolveLocal).
type RoleSettings struct {
	Default  Role
	Groups   map[string]Role
	Projects map[string]map[string]Role
}

// NewRoleSettings builds RoleSettings from raw configuration values,
// validating every role name. projects maps project names to their own
// group-to-role mappings. An empty default becomes RoleViewer; set it to
// "none" to deny identities that match no explicit group mapping.
func NewRoleSettings(defaultRole string, groups map[string]string, projects map[string]map[string]string) (*RoleSettings, error) {
	def := RoleViewer
	if strings.TrimSpace(defaultRole) != "" {
		parsed, err := ParseRole(defaultRole)
		if err != nil {
			return nil, err
		}
		def = parsed
	}
	rs := &RoleSettings{Default: def, Groups: map[string]Role{}, Projects: map[string]map[string]Role{}}
	for name, raw := range groups {
		role, err := ParseRole(raw)
		if err != nil {
			return nil, fmt.Errorf("auth: group %q: %w", name, err)
		}
		rs.Groups[name] = role
	}
	for project, byGroup := range projects {
		mapping := map[string]Role{}
		for name, raw := range byGroup {
			role, err := ParseRole(raw)
			if err != nil {
				return nil, fmt.Errorf("auth: project %q group %q: %w", project, name, err)
			}
			mapping[name] = role
		}
		rs.Projects[project] = mapping
	}
	return rs, nil
}

// Resolve returns the role for username given its group memberships.
// A nil or zero settings means authentication is unrestricted: admin.
func (rs *RoleSettings) Resolve(username string, groups []string) Role {
	if rs == nil {
		return RoleAdmin
	}
	role := rs.Default
	for _, g := range groups {
		if r, ok := rs.Groups[g]; ok && r.AtLeast(role) {
			role = r
		}
	}
	return role
}

// ResolveFor returns the role username holds in one project: the highest of
// the global resolution (default plus group mappings) and the roles the
// project's own group mappings grant for the user's groups. Project mappings
// only ever raise the global role; they never lower it, and a project without
// a mapping resolves exactly like Resolve.
func (rs *RoleSettings) ResolveFor(username string, groups []string, project string) Role {
	if rs == nil {
		return RoleAdmin
	}
	role := rs.Resolve(username, groups)
	mapping, ok := rs.Projects[project]
	if !ok {
		return role
	}
	for _, g := range groups {
		if r, ok := mapping[g]; ok && r.AtLeast(role) {
			role = r
		}
	}
	return role
}

// ResolveLocal returns the role for a local account: the highest of what the
// settings resolve (the default role; local accounts have no groups) and the
// roles stored with the account itself. Unknown stored role names are skipped
// — they are rejected when written, so this only guards against hand-edited
// rows.
func (rs *RoleSettings) ResolveLocal(username string, roles []string) Role {
	role := rs.Resolve(username, nil)
	for _, raw := range roles {
		r, err := ParseRole(raw)
		if err != nil {
			continue
		}
		if r.AtLeast(role) {
			role = r
		}
	}
	return role
}

// Require reports an error when role does not grant at least min.
func (role Role) Require(min Role) error {
	if role.AtLeast(min) {
		return nil
	}
	return fmt.Errorf("auth: role %q cannot perform this action (requires %q)", role, min)
}
