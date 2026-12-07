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

// registerAPIRoutes wires the complete versioned route table. Handler
// implementations (and their swaggo annotations) live in this package; this
// file is the single source of truth for the URL layout. Project access
// is enforced by middleware, not by per-route wrappers.
func (s *Server) registerAPIRoutes(e *echo.Echo) {
	// Role gates for the mutating routes. Read routes stay open to every
	// authenticated role; these are the minimum roles for the writes.
	asAdmin := requireRoleAny(auth.RoleAdmin)
	asUser := requireRoleAny(auth.RoleUser)
	asSecretManager := requireRoleAny(auth.RoleSecretManager)
	// The sync hook also admits the machine role, which ranks below user
	// and must not reach the other user-gated routes.
	asHook := requireRoleAny(auth.RoleUser, auth.RoleMachine)

	// --- system / authentication -------------------------------------------
	e.GET(apiPrefix+"/health", s.Health)
	e.POST(apiPrefix+"/login", s.Login)
	e.POST(apiPrefix+"/login/ldap", s.LoginLDAP)
	e.GET(apiPrefix+"/login/oauth2", s.LoginOAuth2)
	e.GET(apiPrefix+"/login/oauth2/callback", s.LoginOAuth2Callback)
	e.POST(apiPrefix+"/logout", s.Logout)
	e.GET(apiPrefix+"/me", s.Me)
	// GET /api/v1/openapi.json is registered with the docs routes in api.go.

	// --- API tokens --------------------------------------------------------
	// Tokens are global credentials of their owner: they work against every
	// project, so the routes are not nested under one.
	tokens := e.Group(apiPrefix + "/tokens")
	tokens.GET("", s.ListTokens)
	tokens.POST("", s.CreateToken, asAdmin(s))
	tokens.DELETE("/:name", s.DeleteToken, asAdmin(s))

	// --- projects --------------------------------------------------------
	e.GET(apiPrefix+"/projects", s.ListProjects)
	e.GET(apiPrefix+"/projects/:project", s.GetProject)

	// --- project resources ----------------------------------------------
	project := e.Group(apiPrefix + "/projects/:project")
	project.GET("/hosts", s.ListHosts)
	project.GET("/playbooks", s.ProjectPlaybooks)
	project.GET("/playbooks/:playbook/files/:kind", s.PlaybookFile)
	project.GET("/runs", s.ProjectRuns)
	project.GET("/runs/:run", s.ProjectRun)
	project.POST("/hook", s.Hook, asHook(s))
	project.GET("/ssh-keys", s.ListSSHKeys)
	project.POST("/ssh-keys", s.CreateSSHKey, asSecretManager(s))
	project.DELETE("/ssh-keys/:name", s.DeleteSSHKey, asSecretManager(s))
	project.GET("/secrets", s.ListSecrets)
	project.POST("/secrets", s.CreateSecret, asSecretManager(s))
	project.GET("/secrets/:name", s.GetSecret)
	project.PUT("/secrets/:name", s.UpdateSecret, asSecretManager(s))
	project.POST("/secrets/:name/rotate", s.RotateSecret, asSecretManager(s))
	project.DELETE("/secrets/:name", s.DeleteSecret, asSecretManager(s))
	// The version ticker is project-scoped: the client ticks a version UUID
	// it holds for this project. No role gate: any authenticated identity
	// may tick, machine accounts included.
	project.POST("/secret-tickers/:uuid", s.TickSecret)

	// --- host key resources -------------------------------------------------
	// Host keys are stored per project: the pending/rejected list and the
	// approve/reject patch live on the project, not on a playbook.
	host := e.Group(apiPrefix + "/projects/:project/hosts/:host")
	host.PATCH("", s.PatchHost, asUser(s))
	project.GET("/hostkeys", s.ListHostKeys)

	// --- playbook-scoped run resources -------------------------------------
	playbook := e.Group(apiPrefix + "/projects/:project/playbooks/:playbook")
	playbook.GET("/runs", s.PlaybookRuns)
	playbook.POST("/runs", s.TriggerPlaybookRun, asUser(s))
	playbook.GET("/runs/:run", s.PlaybookRun)
	playbook.GET("/runs/:run/tasks", s.PlaybookRunTasks)

	// --- playbook-scoped host resources ------------------------------------
	pbHost := e.Group(apiPrefix + "/projects/:project/playbooks/:playbook/hosts/:host")
	pbHost.GET("/runs", s.HostRuns)
	pbHost.POST("/runs", s.TriggerHostRun, asUser(s))
	pbHost.GET("/runs/:run", s.HostRun)
	pbHost.GET("/runs/:run/tasks", s.HostRunTasks)
}
