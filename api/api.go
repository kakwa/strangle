// Package api implements the versioned Strangle HTTP API: the handlers and
// their swaggo annotations, the route table, and the transport wiring
// (authentication middleware, docs, static UI) around them.
package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/kakwa/strangle/common/auth"
	"github.com/kakwa/strangle/common/logging"
	"github.com/kakwa/strangle/common/vault"
	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/controller/ansible_playbook_wrapper"
	"github.com/kakwa/strangle/controller/ssh"
	"github.com/kakwa/strangle/model"
	"github.com/kakwa/strangle/ui"
	"github.com/labstack/echo/v5"
	echoSwagger "github.com/swaggo/echo-swagger/v2"
	swag "github.com/swaggo/swag/v2"
	"go.uber.org/zap"

	// Register the swag-generated OpenAPI document via its init().
	_ "github.com/kakwa/strangle/api/docs"
)

const (
	jsonMedia = "application/json"
	htmlMedia = "text/html"
)

// RunEnqueuer accepts a request to run one playbook now by enqueueing a River
// job. It is used by both the scheduler and the manual run endpoints.
type RunEnqueuer interface {
	EnqueueRun(ctx context.Context, project, playbook string, runID uint64, check bool) (string, error)
}

// Syncer syncs a git-backed project project. It is nil when no project has a
// git upstream.
type Syncer interface {
	Sync(ctx context.Context, project, branch string) (string, bool, error)
	// Projects reports the resolved project configs, so the applier's view
	// can be refreshed after a hook.
	Projects() []cfg.ProjectConfig
}

// Server is the strangle HTTP server.
type Option func(*Server)

// WithProjectAccess enables per-project authorization. Without it the
// API does not restrict projects by user.
func WithProjectAccess(a auth.ProjectAccess) Option {
	return func(s *Server) { s.access = a }
}

// WithAuthDisabled forces UI authentication off, even when user accounts
// exist, so the UI stays open to anonymous visitors.
func WithAuthDisabled() Option {
	return WithAuthDisabledIf(true)
}

// WithAuthDisabledIf applies the auth_disable server setting. Calling it with
// false leaves the default behavior (authentication follows the user store).
func WithAuthDisabledIf(disabled bool) Option {
	return func(s *Server) { s.authDisabled = disabled }
}

// WithTLS enables HTTPS on ListenAndServe. Both files must be set; a single
// file is a configuration error reported when the server starts.
func WithTLS(certFile, keyFile string) Option {
	return func(s *Server) {
		s.tlsCertFile = certFile
		s.tlsKeyFile = keyFile
	}
}

// WithVault enables reading vault-type secrets with the given client. Vault
// is externally managed: the client is only used to read the values of
// vault-type secrets at their KV path (the export endpoints), never to write.
// A nil client (the default) leaves those endpoints reporting that Vault is
// not configured.
func WithVault(v *vault.Client) Option {
	return func(s *Server) { s.vault = v }
}

// WithRoles enables role-based access control: the settings resolve a role
// for every authenticated identity, and the role-gated routes reject
// identities whose role is too low. A nil setting (the default) resolves
// every identity to admin, i.e. roles are not in effect.
func WithRoles(r *auth.RoleSettings) Option {
	return func(s *Server) { s.roles = r }
}

// WithLDAPClient enables LDAP-backed login on POST /api/v1/login/ldap.
// A nil client (the default) leaves that endpoint reporting that LDAP is
// not configured.
func WithLDAPClient(l *auth.LDAPClient) Option {
	return func(s *Server) { s.ldap = l }
}

// WithOAuth2Client enables OAuth2/OIDC login on GET /api/v1/login/oauth2
// and its callback. A nil client (the default) leaves those endpoints
// reporting that OAuth2 is not configured.
func WithOAuth2Client(o *auth.OAuth2Client) Option {
	return func(s *Server) { s.oauth2 = o }
}

type Server struct {
	addr         string
	applier      *ansible_playbook_wrapper.Ansible
	store        store.Store
	ssh          *ssh.Multi
	enqueuer     RunEnqueuer
	syncer       Syncer
	users        auth.UserStore
	tokens       auth.TokenStore
	sessions     *auth.Sessions
	authOn       bool
	authDisabled bool
	authToken    string
	access       auth.ProjectAccess
	vault        *vault.Client
	roles        *auth.RoleSettings
	ldap         *auth.LDAPClient
	oauth2       *auth.OAuth2Client
	tlsCertFile  string
	tlsKeyFile   string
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
// `make ui` (or `make build`) before compiling. ssh may be nil when no
// project uses the Go-managed SSH transport. syncer may be nil when no project
// has a git upstream. users, when non-nil, is the store of UI accounts; UI
// authentication is enforced as soon as it holds at least one user (see
// Routes). tokens, when non-nil, is the store of project-scoped user API
// tokens. authToken, when non-empty, is a static bearer token accepted on the
// project hook only. enqueue may be nil; manual run endpoints then report
// that triggering is unavailable.
func New(addr string, apr *ansible_playbook_wrapper.Ansible, st store.Store, ssh *ssh.Multi, enqueue RunEnqueuer, syncer Syncer, users auth.UserStore, tokens auth.TokenStore, authToken string, logger *zap.Logger, opts ...Option) *Server {
	s := &Server{
		addr:       addr,
		applier:    apr,
		store:      st,
		ssh:        ssh,
		enqueuer:   enqueue,
		syncer:     syncer,
		users:      users,
		tokens:     tokens,
		authToken:  authToken,
		logger:     logging.WithComponent(logger, logging.ComponentAPI),
		authLogger: logging.WithComponent(logger, logging.ComponentAuth),
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Routes builds the HTTP handler: the /api/v1 endpoints, the API docs and
// the embedded web UI.
//
// UI authentication is enforced when a user store is configured and holds at
// least one user: every /api/* request then needs a valid session or user
// token, except the login endpoints, GET /api/v1/health (liveness), the docs
// and GET /api/v1/openapi.json. Without users the server runs open and logs a
// warning pointing at `strangle-cli user add`.
func (s *Server) Routes() http.Handler {
	return s.buildRoutes()
}

// buildRoutes registers every route on an Echo instance and returns it. Echo
// implements http.Handler, so tests and the net/http server can use it
// directly.
func (s *Server) buildRoutes() *echo.Echo {
	s.initAuth()

	e := echo.New()
	// Clients (git hooks, the CLI, tests) post raw JSON bodies without a
	// Content-Type header, so decode as JSON whenever the header is absent or
	// a JSON media type; anything else falls back to Echo's default binder.
	e.Binder = lenientJSONBinder{}
	e.HTTPErrorHandler = apiErrorHandler
	api := s.api()
	e.Use(s.authMiddleware, projectAccessMiddleware(api))

	s.registerAPIRoutes(e, api)

	// Machine-readable API description and Swagger UI. Both are public: the
	// spec describes the routes but exposes no project data itself.
	s.registerDocsRoutes(e)

	// The UI owns every path not claimed by an API route.
	e.Any("/*", echo.WrapHandler(spaHandler(uiFS)))
	return e
}

// lenientJSONBinder implements echo.Binder: JSON whenever the Content-Type is
// missing or a JSON media type, otherwise the default binder.
type lenientJSONBinder struct{}

func (lenientJSONBinder) Bind(c *echo.Context, project any) error {
	ctype := c.Request().Header.Get("Content-Type")
	if ctype == "" || strings.HasPrefix(ctype, "application/json") || strings.HasSuffix(ctype, "+json") {
		return json.NewDecoder(c.Request().Body).Decode(project)
	}
	return (&echo.DefaultBinder{}).Bind(c, project)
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
		return c.Blob(http.StatusOK, jsonMedia, []byte(doc))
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

// initAuth sets up the session table and decides, once, whether UI
// authentication is enforced: a user store must hold at least one user, or
// an LDAP or OAuth2 login backend must be configured. Without any of that
// the API runs open (dev mode, fresh install). It is idempotent, so
// Routes() can be called repeatedly.
func (s *Server) initAuth() {
	if s.authDisabled {
		s.authOn = false
		return
	}
	if s.sessions != nil {
		return
	}
	s.sessions = auth.NewSessions()
	var n int
	if s.users != nil {
		n, _ = s.users.Count(context.Background()) //nolint:errcheck // store errors degrade to the open-mode warning below
	}
	if n == 0 && s.ldap == nil && s.oauth2 == nil {
		s.authOn = false
		s.authLogger.Warnw("no users configured; the API is open. Create the first account with: strangle-cli user add <name> --password <pw>")
		return
	}
	s.authOn = true
	if n == 0 {
		s.authLogger.Infow("UI authentication enabled via external login backends")
		return
	}
	s.authLogger.Infow("UI authentication enabled", "users", n)
}

// resolveAuth checks the credentials carried by r. A session wins over a
// bearer token; both are checked before the static token so a token endpoint
// never mistakes the machine credential for a user. Project-scoped user
// tokens add a scope restriction to the resolved identity.
//
// The role: a session carries the role fixed at login time; a bearer token
// resolves its owner's role on every request (no group claims are stored
// with tokens). With authentication off every request is treated as admin,
// so role gates never restrict an open deployment.
func (s *Server) resolveAuth(r *http.Request) Auth {
	var a Auth
	if sess, ok := s.sessionFrom(r); ok {
		a.User = sess.Username
		a.SessionUser = sess.Username
		a.Role = sess.Role
	} else if raw, ok := bearerTokenValue(r); ok && s.tokens != nil {
		if tok, err := s.tokens.Lookup(r.Context(), raw); err == nil {
			a.User = tok.Owner
			a.Role = s.roles.Resolve(tok.Owner, nil)
			if tok.Project != "" {
				a.TokenScopes = []TokenScope{{Project: tok.Project}}
			}
		}
	}
	a.StaticToken = s.bearerTokenOK(r)
	if !s.authOn {
		a.Role = auth.RoleAdmin
	}
	return a
}

// hookOK reports whether r may bypass the ordinary user requirement. The
// static sync token is only accepted on the project hook route.
func (s *Server) hookOK(r *http.Request) bool {
	if !hookPath(r) {
		return false
	}
	a := FromRequest(r)
	return a.User != "" || a.StaticToken || (!s.authOn && s.authToken == "")
}

// authOpen lists the API endpoints reachable without a session.
func (s *Server) authOpen(r *http.Request) bool {
	// API docs are public but have no versioned alias beyond the spec itself.
	// Swagger UI assets live under /api/docs/ and must be public too.
	if r.Method == http.MethodGet && (r.URL.Path == "/api/docs" ||
		strings.HasPrefix(r.URL.Path, "/api/docs/") ||
		r.URL.Path == apiPrefix+"/openapi.json") {
		return true
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == apiPrefix+"/health":
		return true
	case r.Method == http.MethodPost && r.URL.Path == apiPrefix+"/login":
		return true
	case r.Method == http.MethodPost && r.URL.Path == apiPrefix+"/login/ldap":
		return true
	case r.Method == http.MethodGet && r.URL.Path == apiPrefix+"/login/oauth2":
		return true
	case r.Method == http.MethodGet && r.URL.Path == apiPrefix+"/login/oauth2/callback":
		return true
	case r.Method == http.MethodPost && r.URL.Path == apiPrefix+"/logout":
		return true
	case r.Method == http.MethodGet && r.URL.Path == apiPrefix+"/me":
		return true
	}
	return false
}

// sessionFrom resolves the session carried by the request cookie, if any.
func (s *Server) sessionFrom(r *http.Request) (*auth.Session, bool) {
	if s.sessions == nil {
		return nil, false
	}
	c, err := r.Cookie(SessionCookie)
	if err != nil || c.Value == "" {
		return nil, false
	}
	sess := s.sessions.Lookup(c.Value)
	if sess == nil {
		return nil, false
	}
	return sess, true
}

// bearerTokenValue reads a bearer credential from the Authorization header,
// falling back to the webhook header only when no Authorization header is
// present.
func bearerTokenValue(r *http.Request) (string, bool) {
	value := r.Header.Get("Authorization")
	if token := r.Header.Get("X-Strangle-Token"); token != "" && value == "" {
		value = "Bearer " + token
	}
	token, ok := strings.CutPrefix(value, "Bearer ")
	if !ok || token == "" {
		return "", false
	}
	return token, true
}

// bearerTokenOK reports whether r carries the static configured API token.
func (s *Server) bearerTokenOK(r *http.Request) bool {
	if s.authToken == "" {
		return false
	}
	token, ok := bearerTokenValue(r)
	if !ok {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(s.authToken)) == 1
}

// tlsFiles validates the TLS option. Requiring both paths avoids silently
// falling back to plain HTTP when only half of a keypair is configured.
func (s *Server) tlsFiles() (string, string, error) {
	if (s.tlsCertFile == "") != (s.tlsKeyFile == "") {
		return "", "", errors.New("tls: cert_file and key_file must be set together")
	}
	return s.tlsCertFile, s.tlsKeyFile, nil
}

// ListenAndServe runs the HTTP server until ctx is canceled, then gracefully
// shuts it down. With WithTLS configured it serves HTTPS instead of HTTP.
func (s *Server) ListenAndServe(ctx context.Context) error {
	certFile, keyFile, err := s.tlsFiles()
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              s.addr,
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

	if certFile != "" {
		err = srv.ListenAndServeTLS(certFile, keyFile)
	} else {
		err = srv.ListenAndServe()
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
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

// API holds the dependencies shared by all handlers. It is constructed by the
// server and used by routes.go to register the route table.
type API struct {
	Applier      *ansible_playbook_wrapper.Ansible
	Store        store.Store
	SSH          *ssh.Multi
	Enqueuer     RunEnqueuer
	Syncer       Syncer
	Users        auth.UserStore
	Tokens       auth.TokenStore
	Sessions     *auth.Sessions
	Access       auth.ProjectAccess
	Vault        *vault.Client
	Roles        *auth.RoleSettings
	LDAP         *auth.LDAPClient
	OAuth2       *auth.OAuth2Client
	AuthOn       bool
	AuthDisabled bool
	AuthToken    string
	Logger       *zap.SugaredLogger
	AuthLogger   *zap.SugaredLogger
	// TickLimiter bounds how often one client may report to the ticker.
	TickLimiter *tickerLimiter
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

// SessionUserFrom returns the user authenticated by a UI session, if any.
func SessionUserFrom(r *http.Request) (string, bool) {
	a := FromRequest(r)
	return a.SessionUser, a.SessionUser != ""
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
func (a *API) projectIn(name string) (cfg.ProjectConfig, bool) {
	if a.Applier == nil {
		return cfg.ProjectConfig{}, false
	}
	t, ok := a.Applier.Project(name)
	return t, ok
}

// requireProject resolves the project of a route, answering a 404
// status error for an unknown name.
func (a *API) requireProject(c *echo.Context) (cfg.ProjectConfig, error) {
	coll := c.Param("project")
	t, ok := a.projectIn(coll)
	if !ok {
		return cfg.ProjectConfig{}, apiStatus(http.StatusNotFound, unknownProject(coll))
	}
	return t, nil
}

// projectScope returns the project of a scoped route, or a 404 status
// error for an unknown name. Every registered project route has the
// project parameter.
func (a *API) projectScope(c *echo.Context) (string, error) {
	coll := c.Param("project")
	if coll == "" {
		return "", nil
	}
	if _, ok := a.projectIn(coll); !ok {
		return "", apiStatus(http.StatusNotFound, unknownProject(coll))
	}
	return coll, nil
}

func unknownProject(project string) error {
	return fmt.Errorf("unknown project %q", project)
}

// restricted reports whether project memberships are in effect.
func (a *API) restricted(ctx context.Context) bool {
	if !a.AuthOn || a.Access == nil {
		return false
	}
	any, err := a.Access.HasAny(ctx)
	if err != nil {
		return true
	}
	return any
}

// accessibleTargets returns the projects the caller may see. A nil set
// means unrestricted; an empty set means nothing is visible. Bearer tokens
// are additionally limited to the projects they were created for.
func (a *API) accessibleTargets(ctx context.Context, r *http.Request) map[string]bool {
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
	if !a.restricted(ctx) {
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
	memberships, err := a.Access.List(ctx, user)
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
func (a *API) MayUse(ctx context.Context, r *http.Request, project string) bool {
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
	if !a.restricted(ctx) {
		return true
	}
	if user, ok := UserFrom(r); ok {
		allowed, err := a.Access.Allows(ctx, user, project)
		return err == nil && allowed
	}
	return identity.StaticToken && hookPath(r)
}

// hookPath reports whether r is the project hook route. The static
// machine token is only accepted there, never on a regular API route.
func hookPath(r *http.Request) bool {
	return r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/hook")
}

// playbookScope returns the SSH scope key of the playbook named in the URL
// ("<project>/<playbook>"), after validating both path components.
func (a *API) playbookScope(c *echo.Context) (string, error) {
	if _, err := a.requireProject(c); err != nil {
		return "", err
	}
	project, playbook := c.Param("project"), c.Param("playbook")
	if a.Applier != nil && !a.Applier.KnownPlaybook(project, playbook) {
		return "", apiStatus(http.StatusNotFound, fmt.Errorf("unknown playbook %q for project %q", playbook, project))
	}
	return project + "/" + playbook, nil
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

// projectLinks builds the sub-resource URLs advertised by the project
// detail endpoint. Removed endpoints are no longer advertised.
func projectLinks(project string) map[string]string {
	base := "/api/v1/projects/" + project
	return map[string]string{
		"hosts":     base + "/hosts",
		"playbooks": base + "/playbooks",
		"tokens":    base + "/tokens",
		"secrets":   base + "/secrets",
		"hook":      base + "/hook",
	}
}
