// Package api implements the versioned Strangle HTTP API: the handlers and
// their swaggo annotations, the route table, and the transport wiring
// (authentication middleware, docs, static UI) around them.
package api

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/kakwa/strangle/common/auth"
	"github.com/kakwa/strangle/common/logging"
	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/controller"
	"github.com/kakwa/strangle/ui"
	"github.com/labstack/echo/v5"
	echoSwagger "github.com/swaggo/echo-swagger/v2"
	swag "github.com/swaggo/swag/v2"
	"go.uber.org/zap"

	// Register the swag-generated OpenAPI document via its init().
	_ "github.com/kakwa/strangle/api/docs"
)

// Server is the strangle HTTP server: the echo handler, its configuration,
// and the controller and authentication macros it talks to.
type Server struct {
	cfg   *cfg.ServerConfig
	ctl   *controller.Controller
	authn *Authenticator
	e     *echo.Echo
	// Derived once by initAuth from the authenticator and the configuration.
	sessions     *auth.Sessions
	authOn       bool
	authDisabled bool
	authToken    string
	logger       *zap.SugaredLogger
	authLogger   *zap.SugaredLogger
}

// uiFS is the built web UI, embedded in the binary at compile time
// (see package ui), rooted at ui/dist.
var uiFS = func() fs.FS {
	ui, err := fs.Sub(ui.FS, "dist")
	if err != nil {
		// dist is embedded at compile time and always present.
		panic(err)
	}
	return ui
}()

// New returns a Server. The web UI is embedded in the binary; build it with
// `make ui` (or `make build`) before compiling. The listen address, TLS
// keypair, auth_disable flag and static hook token are read from serverCfg.
// ctl and authn may be nil (the empty macros); a nil field of either leaves
// the corresponding feature off (see Controller and Authenticator).
func New(serverCfg *cfg.ServerConfig, ctl *controller.Controller, authn *Authenticator, logger *zap.Logger) *Server {
	if ctl == nil {
		ctl = &controller.Controller{}
	}
	if authn == nil {
		authn = &Authenticator{}
	}
	return &Server{
		cfg:          serverCfg,
		ctl:          ctl,
		authn:        authn,
		authDisabled: serverCfg.AuthDisable,
		authToken:    serverCfg.Auth.Token,
		logger:       logging.WithComponent(logger, logging.ComponentAPI),
		authLogger:   logging.WithComponent(logger, logging.ComponentAuth),
	}
}

// Routes builds the HTTP handler: the /api/v1 endpoints, the API docs and
// the embedded web UI, registered on an Echo instance (which implements
// http.Handler, so tests and the net/http server can use it directly).
//
// UI authentication is enforced when a user store is configured and holds at
// least one user: every /api/* request then needs a valid session or user
// token, except the login endpoints, GET /api/v1/health (liveness), the docs
// and GET /api/v1/openapi.json. Without users the server runs open and logs a
// warning pointing at `strangle-server user add`.
func (s *Server) Routes() *echo.Echo {
	s.initAuth()

	e := echo.New()
	e.HTTPErrorHandler = apiErrorHandler
	e.Use(s.authMiddleware, s.projectAccessMiddleware())

	s.registerAPIRoutes(e)

	// Machine-readable API description and Swagger UI. Both are public: the
	// spec describes the routes but exposes no project data itself.
	s.registerDocsRoutes(e)

	// The UI owns every path not claimed by an API route.
	e.Any("/*", echo.WrapHandler(spaHandler(uiFS)))
	s.e = e
	return e
}

// registerDocsRoutes serves the swag-generated OpenAPI 3.1 document and the
// embedded Swagger UI. Both are public: the spec describes the routes but
// exposes no project data itself.
func (s *Server) registerDocsRoutes(e *echo.Echo) {
	e.GET(apiPrefix+"/openapi.json", func(c *echo.Context) error {
		doc, err := swag.ReadDoc()
		if err != nil {
			return c.JSON(http.StatusInternalServerError, apiError{Error: err.Error()})
		}
		return c.Blob(http.StatusOK, "application/json", []byte(doc))
	})

	ui := echoSwagger.EchoWrapHandlerV3(echoSwagger.URL(apiPrefix + "/openapi.json"))
	// echo-swagger expects /api/docs/index.html; /api/docs is the documented
	// short form, so serve the same handler with a rewritten RequestURI.
	e.GET("/api/docs", func(c *echo.Context) error {
		r := c.Request()
		saved := r.RequestURI
		r.RequestURI = "/api/docs/index.html"
		defer func() { r.RequestURI = saved }()
		return ui(c)
	})
	e.GET("/api/docs/*", ui)
}

// ListenAndServe runs the HTTP server until ctx is canceled, then gracefully
// shuts it down. When TLS is enabled in the configuration it serves HTTPS
// instead of HTTP; an unreadable or malformed certificate or key then fails
// the ListenAndServeTLS call, and the process exits on the returned error.
func (s *Server) ListenAndServe(ctx context.Context) error {
	srv := &http.Server{
		Addr:              s.cfg.ListenAddr,
		Handler:           s.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	// The goroutine wakes when ctx is done, at which point ctx can no longer
	// be used, so the shutdown derives its own deadline from Background.
	go func() { //nolint:gosec // G118: ctx is canceled by the time the shutdown runs
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	var err error
	if s.cfg.TLS.Enabled {
		err := srv.ListenAndServeTLS(s.cfg.TLS.CertFile, s.cfg.TLS.KeyFile) //nolint:gosec // G118: TLS enabled by configuration
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
	} else {
		err := srv.ListenAndServe()
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
	}
	return err
}

// spaHandler serves static files from fsys, falling back to index.html
// so client-side routing works.
func spaHandler(fsys fs.FS) http.Handler {
	files := http.FileServer(http.FS(fsys))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := path.Clean(strings.TrimPrefix(r.URL.Path, "/"))
		if name == "" {
			name = "."
		}
		if f, err := fsys.Open(name); err == nil {
			defer f.Close() //nolint:errcheck // best-effort close of the probe file
			if st, err := f.Stat(); err == nil && !st.IsDir() {
				files.ServeHTTP(w, r)
				return
			}
		}
		http.ServeFileFS(w, r, fsys, "index.html")
	})
}

// Auth is the identity resolved for one request by the server's auth
// middleware. TokenScopes narrows a bearer token's access to the projects
// it was created for; an empty slice means an unscoped (CLI) token. Role
// is the permission level enforced by the role-gated routes; it is admin
// when roles are not in effect.
type Auth struct {
	User        string
	SessionUser string
	StaticToken bool
	TokenScopes []TokenScope
	Role        auth.Role
}

// TokenScope names one project a bearer token may access.
type TokenScope struct {
	Project string
}

type authKey struct{}

// WithAuth attaches the resolved identity to a request context.
func WithAuth(ctx context.Context, a Auth) context.Context {
	return context.WithValue(ctx, authKey{}, a)
}

// FromRequest returns the identity attached by the auth middleware. The zero
// value is returned when the middleware did not run (unit tests calling a
// handler directly).
func FromRequest(r *http.Request) Auth {
	if a, ok := r.Context().Value(authKey{}).(Auth); ok {
		return a
	}
	return Auth{}
}

// UserFrom returns the authenticated user (session or bearer token owner).
func UserFrom(r *http.Request) (string, bool) {
	a := FromRequest(r)
	return a.User, a.User != ""
}

// apiError is the uniform error body of the versioned API.
type apiError struct {
	Error string `json:"error"`
}

// statusError pairs an HTTP status with the error to report. Handlers return
// it; the server's error handler writes the uniform error body.
type statusError struct {
	code int
	err  error
}

func (e *statusError) Error() string { return e.err.Error() }

func (e *statusError) Unwrap() error { return e.err }

func apiStatus(code int, err error) *statusError {
	return &statusError{code: code, err: err}
}

// apiErrorHandler writes the uniform error body for a statusError (or an
// Echo HTTPError), with a 500 fallback for anything else.
func apiErrorHandler(c *echo.Context, err error) {
	code := http.StatusInternalServerError
	var se *statusError
	if errors.As(err, &se) {
		code = se.code
	} else if he, ok := err.(*echo.HTTPError); ok {
		code = he.Code
	}
	_ = c.JSON(code, apiError{Error: err.Error()})
}

// projectIn resolves a project by its globally unique name.
func (s *Server) projectIn(name string) (cfg.ProjectConfig, bool) {
	if s.ctl.Applier == nil {
		return cfg.ProjectConfig{}, false
	}
	t, ok := s.ctl.Applier.Project(name)
	return t, ok
}

// requireProject resolves the project of a route, answering a 404
// status error for an unknown name.
func (s *Server) requireProject(c *echo.Context) (cfg.ProjectConfig, error) {
	coll := c.Param("project")
	t, ok := s.projectIn(coll)
	if !ok {
		return cfg.ProjectConfig{}, apiStatus(http.StatusNotFound, unknownProject(coll))
	}
	return t, nil
}

// projectScope returns the project of a scoped route, or a 404 status
// error for an unknown name. Every registered project route has the
// project parameter.
func (s *Server) projectScope(c *echo.Context) (string, error) {
	coll := c.Param("project")
	if coll == "" {
		return "", nil
	}
	if _, ok := s.projectIn(coll); !ok {
		return "", apiStatus(http.StatusNotFound, unknownProject(coll))
	}
	return coll, nil
}

func unknownProject(project string) error {
	return fmt.Errorf("unknown project %q", project)
}

// restricted reports whether project memberships are in effect.
func (s *Server) restricted(ctx context.Context) bool {
	if !s.authOn || s.authn.Access == nil {
		return false
	}
	any, err := s.authn.Access.HasAny(ctx)
	if err != nil {
		return true
	}
	return any
}

// accessibleTargets returns the projects the caller may see. A nil set
// means unrestricted; an empty set means nothing is visible. Bearer tokens
// are additionally limited to the projects they were created for.
func (s *Server) accessibleTargets(ctx context.Context, r *http.Request) map[string]bool {
	identity := FromRequest(r)
	// scoped limits a bearer token to the projects it was created for;
	// nil means the caller is not scope-limited.
	var scoped map[string]bool
	if len(identity.TokenScopes) > 0 {
		scoped = make(map[string]bool, len(identity.TokenScopes))
		for _, s := range identity.TokenScopes {
			scoped[s.Project] = true
		}
	}
	if !s.restricted(ctx) {
		return scoped
	}
	user, ok := UserFrom(r)
	if !ok {
		// No resolvable user: a scoped token keeps its own scope, anything
		// else sees nothing.
		if scoped == nil {
			return map[string]bool{}
		}
		return scoped
	}
	memberships, err := s.authn.Access.List(ctx, user)
	if err != nil {
		return map[string]bool{}
	}
	out := make(map[string]bool, len(memberships))
	for _, m := range memberships {
		if scoped == nil || scoped[m.Project] {
			out[m.Project] = true
		}
	}
	return out
}

// targetVisible reports whether a record of project project is visible.
func targetVisible(allowed map[string]bool, project string) bool {
	return allowed == nil || allowed[project]
}

// MayUse reports whether the caller may access one project. A scoped
// bearer token only works for its own project; the static token is a
// machine identity allowed on the hook route only. It is used by the
// server's project-access middleware.
func (s *Server) MayUse(ctx context.Context, r *http.Request, project string) bool {
	identity := FromRequest(r)
	if len(identity.TokenScopes) > 0 {
		found := false
		for _, s := range identity.TokenScopes {
			if s.Project == project {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if !s.restricted(ctx) {
		return true
	}
	if user, ok := UserFrom(r); ok {
		allowed, err := s.authn.Access.Allows(ctx, user, project)
		return err == nil && allowed
	}
	return identity.StaticToken && hookPath(r)
}

// playbookScope validates the <project>/<playbook> path components named in
// the URL and reports a 404 when the playbook is unknown.
func (s *Server) playbookScope(c *echo.Context) error {
	if _, err := s.requireProject(c); err != nil {
		return err
	}
	project, playbook := c.Param("project"), c.Param("playbook")
	if s.ctl.Applier != nil && !s.ctl.Applier.KnownPlaybook(project, playbook) {
		return apiStatus(http.StatusNotFound, fmt.Errorf("unknown playbook %q for project %q", playbook, project))
	}
	return nil
}

func playbookInfos(configs []cfg.PlaybookConfig) []playbookInfo {
	pbs := make([]playbookInfo, 0, len(configs))
	for _, pb := range configs {
		pbs = append(pbs, playbookInfo{
			Name:      pb.Name,
			Playbook:  strings.TrimPrefix(pb.Playbook, "./"),
			Inventory: strings.TrimPrefix(pb.Inventory, "./"),
		})
	}
	return pbs
}
