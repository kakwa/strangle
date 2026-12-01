package api

import (
	"github.com/labstack/echo/v5"
)

// apiVersion is the current version of the HTTP API. Every API route lives
// under /api/v1; flat /api/* aliases have been removed.
const apiVersion = "v1"

// apiPrefix is the versioned prefix of every API route.
const apiPrefix = "/api/" + apiVersion

// api builds the handler dependencies shared by the route table and the
// collection-access middleware.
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
		AuthOn:       s.authOn,
		AuthDisabled: s.authDisabled,
		AuthToken:    s.authToken,
		Logger:       s.logger,
		AuthLogger:   s.authLogger,
	}
}

// registerAPIRoutes wires the complete versioned route table. Handler
// implementations (and their swaggo annotations) live in this package; this
// file is the single source of truth for the URL layout. Collection access
// is enforced by middleware, not by per-route wrappers.
func (s *Server) registerAPIRoutes(e *echo.Echo, api *API) {
	// --- system / authentication -------------------------------------------
	e.GET(apiPrefix+"/health", api.Health)
	e.POST(apiPrefix+"/login", api.Login)
	e.POST(apiPrefix+"/logout", api.Logout)
	e.GET(apiPrefix+"/me", api.Me)
	// GET /api/v1/openapi.json is registered with the docs routes in api.go.

	// --- organizations and collections -------------------------------------
	e.GET(apiPrefix+"/orgs", api.ListOrgs)
	e.POST(apiPrefix+"/orgs", api.CreateOrg)
	e.GET(apiPrefix+"/orgs/:org", api.GetOrg)
	e.GET(apiPrefix+"/orgs/:org/collections", api.ListCollections)
	e.GET(apiPrefix+"/orgs/:org/collections/:collection", api.GetCollection)

	// --- collection resources ----------------------------------------------
	coll := e.Group(apiPrefix + "/orgs/:org/collections/:collection")
	coll.GET("/hosts", api.ListHosts)
	coll.GET("/playbooks", api.CollectionPlaybooks)
	coll.GET("/playbooks/:playbook/files/:kind", api.PlaybookFile)
	coll.GET("/runs", api.CollectionRuns)
	coll.GET("/runs/:run", api.CollectionRun)
	coll.POST("/hook", api.Hook)
	coll.GET("/tokens", api.ListTokens)
	coll.POST("/tokens", api.CreateToken)
	coll.DELETE("/tokens/:name", api.DeleteToken)
	coll.GET("/ssh-keys", api.ListSSHKeys)
	coll.POST("/ssh-keys", api.CreateSSHKey)
	coll.DELETE("/ssh-keys/:name", api.DeleteSSHKey)

	// --- host key resources -------------------------------------------------
	// Host keys are stored per collection: the pending/rejected list and the
	// approve/reject patch live on the collection, not on a playbook.
	host := e.Group(apiPrefix + "/orgs/:org/collections/:collection/hosts/:host")
	host.PATCH("", api.PatchHost)
	coll.GET("/hostkeys", api.ListHostKeys)

	// --- playbook-scoped run resources -------------------------------------
	playbook := e.Group(apiPrefix + "/orgs/:org/collections/:collection/playbooks/:playbook")
	playbook.GET("/runs", api.PlaybookRuns)
	playbook.POST("/runs", api.TriggerPlaybookRun)
	playbook.GET("/runs/:run", api.PlaybookRun)
	playbook.GET("/runs/:run/tasks", api.PlaybookRunTasks)

	// --- playbook-scoped host resources ------------------------------------
	pbHost := e.Group(apiPrefix + "/orgs/:org/collections/:collection/playbooks/:playbook/hosts/:host")
	pbHost.GET("/runs", api.HostRuns)
	pbHost.POST("/runs", api.TriggerHostRun)
	pbHost.GET("/runs/:run", api.HostRun)
	pbHost.GET("/runs/:run/tasks", api.HostRunTasks)
}
