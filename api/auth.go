package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"

	"github.com/kakwa/strangle/common/auth"
	"github.com/kakwa/strangle/common/vault"
	"github.com/labstack/echo/v5"
)

// Authenticator holds the authentication dependencies the server talks to.
// Every field may be nil when the corresponding feature is off: Users when
// there is no account store, Tokens when no user API tokens are kept, Access
// when projects are not restricted by membership, Vault when vault-type
// secrets cannot be read, Roles when every identity resolves to admin, and
// LDAP or OAuth2 when that login backend is not configured.
type Authenticator struct {
	Users  auth.UserStore
	Tokens auth.TokenStore
	Access auth.ProjectAccess
	Vault  *vault.Client
	Roles  *auth.RoleSettings
	LDAP   *auth.LDAPClient
	OAuth2 *auth.OAuth2Client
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

// initAuth sets up the session table and decides, once, whether
// authentication is enforced. When auth_disable is set the API runs open
// (dev mode). Otherwise at least one login backend must be enabled in the
// configuration (auth.local, auth.ldap or auth.oauth2); without one the
// process is fatal at startup. It is idempotent, so Routes() can be called
// repeatedly.
func (s *Server) initAuth() {
	if s.cfg.AuthDisable {
		s.authOn = false
		return
	}
	if s.sessions != nil {
		return
	}
	s.sessions = auth.NewSessions()
	local := s.cfg.Auth.Local.Enabled
	if !local && !s.cfg.Auth.LDAP.Enabled && !s.cfg.Auth.OAuth2.Enabled {
		s.authLogger.Fatalw("no authentication backend enabled",
			"hint", "set auth.local.enabled, auth.ldap.enabled or auth.oauth2.enabled to true, or auth_disable: true to run the API open")
	}
	s.authOn = true
	var n int
	if s.authn.Users != nil {
		n, _ = s.authn.Users.Count(context.Background()) //nolint:errcheck // store errors only affect the log line below
	}
	switch {
	case n > 0:
		s.authLogger.Infow("UI authentication enabled", "users", n)
	case local:
		s.authLogger.Warnw("local login enabled but no users are configured yet",
			"hint", "create the first account with: strangle-server user add <name> --password <pw>")
	default:
		s.authLogger.Infow("UI authentication enabled via external login backends")
	}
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
	} else if raw, ok := bearerTokenValue(r); ok && s.authn.Tokens != nil {
		if tok, err := s.authn.Tokens.Lookup(r.Context(), raw); err == nil {
			a.User = tok.Owner
			a.Role = s.authn.Roles.Resolve(tok.Owner, nil)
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

// authMiddleware resolves credentials once per request and rejects API
// requests which need a user when none was found. Handlers read the resolved
// identity through FromRequest.
func (s *Server) authMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		r := c.Request()
		a := s.resolveAuth(r)
		r = r.WithContext(WithAuth(r.Context(), a))
		c.SetRequest(r)

		if s.authOn && strings.HasPrefix(r.URL.Path, "/api/") &&
			a.User == "" && !s.authOpen(r) && !s.hookOK(r) {
			return apiStatus(http.StatusUnauthorized, errors.New("not authenticated"))
		}
		return next(c)
	}
}

// projectAccessMiddleware applies the project membership (and token
// scope) check to routes whose pattern carries the project path
// parameter. Routes without a project scope keep filtering per record in
// their handler. It runs after authMiddleware, so MayUse sees the resolved
// identity.
func (s *Server) projectAccessMiddleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			r := c.Request()
			project := c.Param("project")
			if project != "" && !s.MayUse(r.Context(), r, project) {
				return apiStatus(http.StatusForbidden, errors.New("access to this project is denied"))
			}
			return next(c)
		}
	}
}

// requireRoleAny returns route-level middleware that admits the request when
// the resolved identity's role is at least min, or exactly one of the extra
// roles. The static machine token bypasses the gate: it is a configured
// machine credential with operator standing, the same as before roles existed.
// The extras exist for roles outside the rank order that a single route should
// admit on top of a tier — the sync hook accepts the machine role, which sits
// below user and must not reach the other user-gated routes.
func requireRoleAny(min auth.Role, extra ...auth.Role) func(*Server) echo.MiddlewareFunc {
	return func(s *Server) echo.MiddlewareFunc {
		return func(next echo.HandlerFunc) echo.HandlerFunc {
			return func(c *echo.Context) error {
				id := FromRequest(c.Request())
				if !id.StaticToken && !id.Role.AtLeast(min) {
					for _, e := range extra {
						if id.Role == e {
							return next(c)
						}
					}
					return apiStatus(http.StatusForbidden,
						errors.New("insufficient role: this action requires the "+roleNames(min, extra)+" role"))
				}
				return next(c)
			}
		}
	}
}

// roleNames renders the admission set of a gate as "a or b" for the 403
// body.
func roleNames(min auth.Role, extra []auth.Role) string {
	names := make([]string, 0, len(extra)+1)
	names = append(names, string(min))
	for _, e := range extra {
		names = append(names, string(e))
	}
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}
