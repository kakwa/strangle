package api

import (
	"github.com/kakwa/strangle/auth"
	"github.com/labstack/echo/v5"
)

// apiVersion is the current version of the HTTP API. Every API route lives
// under /api/v1; flat /api/* aliases have been removed.
const apiVersion = "v1"

// apiPrefix is the versioned prefix of every API route.
const apiPrefix = "/api/" + apiVersion

// Role gates for the routes. Reading is granted at the viewer level, so
// asUserRO admits every role; asUserRW admits user and above. The static
// machine token always passes a gate.
var (
	asUserRO        = requireRole(auth.RoleViewer, auth.RoleMachine, auth.RoleUser, auth.RoleSecretManager, auth.RoleAdmin)
	asUserRW        = requireRole(auth.RoleUser, auth.RoleSecretManager, auth.RoleAdmin)
	asSecretManager = requireRole(auth.RoleSecretManager, auth.RoleAdmin)
	asAdmin         = requireRole(auth.RoleAdmin)
	// The sync hook is a write that also admits the machine role, which
	// must not reach the other user-gated routes.
	asHook = requireRole(auth.RoleUser, auth.RoleSecretManager, auth.RoleAdmin, auth.RoleMachine)
)

// registerAPIRoutes wires the complete versioned route table. Handler
// implementations (and their swaggo annotations) live in this package; this
// file is the single source of truth for the URL layout. Each route carries
// its own admission: no middleware means the route is public, requireAuth
// demands a session user, and a role gate on top restricts which roles may
// call.
func (s *Server) registerAPIRoutes(e *echo.Echo) {
	// --- system / authentication (no session required) ---------------------
	e.GET(apiPrefix+"/health", s.Health)
	e.POST(apiPrefix+"/login", s.Login)
	e.POST(apiPrefix+"/login/ldap", s.LoginLDAP)
	// Public: the sign-in screen needs the enabled backends before any
	// session exists.
	e.GET(apiPrefix+"/login/methods", s.LoginMethods)
	e.GET(apiPrefix+"/login/oauth2", s.LoginOAuth2)
	e.GET(apiPrefix+"/login/oauth2/callback", s.LoginOAuth2Callback)
	e.POST(apiPrefix+"/logout", s.Logout)
	e.GET(apiPrefix+"/me", s.Me)
	// GET /api/v1/openapi.json is registered with the docs routes in api.go.

	// --- API tokens --------------------------------------------------------
	// Tokens are global credentials of their owner: they work against every
	// project, so the routes are not nested under one.
	tokens := e.Group(apiPrefix + "/tokens")
	tokens.GET("", s.ListTokens, s.requireAuth, asUserRO)
	tokens.POST("", s.CreateToken, s.requireAuth, asAdmin)
	tokens.DELETE("/:name", s.DeleteToken, s.requireAuth, asAdmin)

	// --- projects --------------------------------------------------------
	e.GET(apiPrefix+"/projects", s.ListProjects, s.requireAuth, asUserRO)
	e.GET(apiPrefix+"/projects/:project", s.GetProject, s.requireAuth, asUserRO)

	// --- project resources ----------------------------------------------
	project := e.Group(apiPrefix + "/projects/:project")
	project.GET("/hosts", s.ListHosts, s.requireAuth, asUserRO)
	project.GET("/playbooks", s.ProjectPlaybooks, s.requireAuth, asUserRO)
	project.GET("/playbooks/:playbook/files/:kind", s.PlaybookFile, s.requireAuth, asUserRO)
	project.GET("/runs", s.ProjectRuns, s.requireAuth, asUserRO)
	project.GET("/runs/:run", s.ProjectRun, s.requireAuth, asUserRO)
	// The sync hook admits the machine token, which carries no session
	// user, so it is gated by requireIdentity instead of requireAuth; the
	// Hook handler re-checks the credentials via hookOK.
	project.POST("/hook", s.Hook, s.requireIdentity, asHook)
	project.GET("/ssh-keys", s.ListSSHKeys, s.requireAuth, asUserRO)
	project.POST("/ssh-keys", s.CreateSSHKey, s.requireAuth, asSecretManager)
	project.DELETE("/ssh-keys/:name", s.DeleteSSHKey, s.requireAuth, asSecretManager)
	project.GET("/secrets", s.ListSecrets, s.requireAuth, asUserRO)
	project.POST("/secrets", s.CreateSecret, s.requireAuth, asSecretManager)
	project.GET("/secrets/:name", s.GetSecret, s.requireAuth, asUserRO)
	project.PUT("/secrets/:name", s.UpdateSecret, s.requireAuth, asSecretManager)
	project.POST("/secrets/:name/rotate", s.RotateSecret, s.requireAuth, asSecretManager)
	project.DELETE("/secrets/:name", s.DeleteSecret, s.requireAuth, asSecretManager)
	// Any role may tick a version UUID it holds for this project, machine
	// accounts included.
	project.POST("/secret-tickers/:uuid", s.TickSecret, s.requireAuth, asUserRO)

	// --- host key resources -------------------------------------------------
	// Host keys are stored per project: the pending/rejected list and the
	// approve/reject patch live on the project, not on a playbook.
	host := e.Group(apiPrefix + "/projects/:project/hosts/:host")
	host.PATCH("", s.PatchHost, s.requireAuth, asUserRW)
	project.GET("/hostkeys", s.ListHostKeys, s.requireAuth, asUserRO)

	// --- playbook-scoped run resources -------------------------------------
	playbook := e.Group(apiPrefix + "/projects/:project/playbooks/:playbook")
	playbook.GET("/runs", s.PlaybookRuns, s.requireAuth, asUserRO)
	playbook.POST("/runs", s.TriggerPlaybookRun, s.requireAuth, asUserRW)
	playbook.GET("/runs/:run", s.PlaybookRun, s.requireAuth, asUserRO)
	playbook.GET("/runs/:run/tasks", s.PlaybookRunTasks, s.requireAuth, asUserRO)

	// --- playbook-scoped host resources ------------------------------------
	pbHost := e.Group(apiPrefix + "/projects/:project/playbooks/:playbook/hosts/:host")
	pbHost.GET("/runs", s.HostRuns, s.requireAuth, asUserRO)
	pbHost.POST("/runs", s.TriggerHostRun, s.requireAuth, asUserRW)
	pbHost.GET("/runs/:run", s.HostRun, s.requireAuth, asUserRO)
	pbHost.GET("/runs/:run/tasks", s.HostRunTasks, s.requireAuth, asUserRO)
}
