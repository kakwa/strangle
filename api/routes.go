package api

import (
	"github.com/kakwa/strangle/common/auth"
	"github.com/labstack/echo/v5"
)

// apiVersion is the current version of the HTTP API. Every API route lives
// under /api/v1; flat /api/* aliases have been removed.
const apiVersion = "v1"

// apiPrefix is the versioned prefix of every API route.
const apiPrefix = "/api/" + apiVersion

// api builds the handler dependencies shared by the route table and the
// project-access middleware.
func (s *Server) api() *API {
	return &API{
		Applier:      s.applier,
		Store:        s.store,
		SSH:          s.ssh,
		Enqueuer:     s.enqueuer,
		Syncer:       s.syncer,
		Users:        s.users,
		Tokens:       s.tokens,
		Sessions:     s.sessions,
		Access:       s.access,
		Vault:        s.vault,
		Roles:        s.roles,
		LDAP:         s.ldap,
		OAuth2:       s.oauth2,
		AuthOn:       s.authOn,
		AuthDisabled: s.authDisabled,
		AuthToken:    s.authToken,
		Logger:       s.logger,
		AuthLogger:   s.authLogger,
		TickLimiter:  newTickerLimiter(),
	}
}

// registerAPIRoutes wires the complete versioned route table. Handler
// implementations (and their swaggo annotations) live in this package; this
// file is the single source of truth for the URL layout. Project access
// is enforced by middleware, not by per-route wrappers.
func (s *Server) registerAPIRoutes(e *echo.Echo, api *API) {
	// Role gates for the mutating routes. Read routes stay open to every
	// authenticated role; these are the minimum roles for the writes.
	asAdmin := requireRoleAny(auth.RoleAdmin)
	asUser := requireRoleAny(auth.RoleUser)
	asSecretManager := requireRoleAny(auth.RoleSecretManager)
	// The sync hook also admits the machine role, which ranks below user
	// and must not reach the other user-gated routes.
	asHook := requireRoleAny(auth.RoleUser, auth.RoleMachine)

	// --- system / authentication -------------------------------------------
	e.GET(apiPrefix+"/health", api.Health)
	e.POST(apiPrefix+"/login", api.Login)
	e.POST(apiPrefix+"/login/ldap", api.LoginLDAP)
	e.GET(apiPrefix+"/login/oauth2", api.LoginOAuth2)
	e.GET(apiPrefix+"/login/oauth2/callback", api.LoginOAuth2Callback)
	e.POST(apiPrefix+"/logout", api.Logout)
	e.GET(apiPrefix+"/me", api.Me)
	// GET /api/v1/openapi.json is registered with the docs routes in api.go.

	// --- secret version ticker ---------------------------------------------
	// Not project-scoped: the client presents a version UUID, and the handler
	// resolves the owning project and re-checks access on it. No role gate:
	// any authenticated identity may tick, machine accounts included; the
	// handler's access check is the only restriction.
	e.POST(apiPrefix+"/ticker/:uuid", api.TickSecret)

	// --- projects --------------------------------------------------------
	e.GET(apiPrefix+"/projects", api.ListProjects)
	e.GET(apiPrefix+"/projects/:project", api.GetProject)

	// --- project resources ----------------------------------------------
	coll := e.Group(apiPrefix + "/projects/:project")
	coll.GET("/hosts", api.ListHosts)
	coll.GET("/playbooks", api.ProjectPlaybooks)
	coll.GET("/playbooks/:playbook/files/:kind", api.PlaybookFile)
	coll.GET("/runs", api.ProjectRuns)
	coll.GET("/runs/:run", api.ProjectRun)
	coll.POST("/hook", api.Hook, asHook(api))
	coll.GET("/tokens", api.ListTokens)
	coll.POST("/tokens", api.CreateToken, asAdmin(api))
	coll.DELETE("/tokens/:name", api.DeleteToken, asAdmin(api))
	coll.GET("/ssh-keys", api.ListSSHKeys)
	coll.POST("/ssh-keys", api.CreateSSHKey, asSecretManager(api))
	coll.DELETE("/ssh-keys/:name", api.DeleteSSHKey, asSecretManager(api))
	coll.GET("/secrets", api.ListSecrets)
	coll.POST("/secrets", api.CreateSecret, asSecretManager(api))
	coll.GET("/secrets/export", api.ExportSecrets)
	// Static /secrets/export takes precedence over /secrets/:name in Echo v5.
	coll.GET("/secrets/:name", api.GetSecret)
	coll.PUT("/secrets/:name", api.UpdateSecret, asSecretManager(api))
	coll.POST("/secrets/:name/rotate", api.RotateSecret, asSecretManager(api))
	coll.DELETE("/secrets/:name", api.DeleteSecret, asSecretManager(api))

	// --- host key resources -------------------------------------------------
	// Host keys are stored per project: the pending/rejected list and the
	// approve/reject patch live on the project, not on a playbook.
	host := e.Group(apiPrefix + "/projects/:project/hosts/:host")
	host.PATCH("", api.PatchHost, asUser(api))
	coll.GET("/hostkeys", api.ListHostKeys)

	// --- playbook-scoped run resources -------------------------------------
	playbook := e.Group(apiPrefix + "/projects/:project/playbooks/:playbook")
	playbook.GET("/runs", api.PlaybookRuns)
	playbook.POST("/runs", api.TriggerPlaybookRun, asUser(api))
	playbook.GET("/runs/:run", api.PlaybookRun)
	playbook.GET("/runs/:run/tasks", api.PlaybookRunTasks)

	// --- playbook-scoped host resources ------------------------------------
	pbHost := e.Group(apiPrefix + "/projects/:project/playbooks/:playbook/hosts/:host")
	pbHost.GET("/runs", api.HostRuns)
	pbHost.POST("/runs", api.TriggerHostRun, asUser(api))
	pbHost.GET("/runs/:run", api.HostRun)
	pbHost.GET("/runs/:run/tasks", api.HostRunTasks)
}
