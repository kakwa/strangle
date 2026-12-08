package api

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/kakwa/strangle/auth"
	"github.com/labstack/echo/v5"
)

// Authenticator holds the authentication dependencies the server talks to.
// Every field may be nil when the corresponding feature is off: Users when
// there is no account store, Tokens when no user API tokens are kept, Sessions
// when session login is not used, Roles when every identity resolves to admin,
// and LDAP or OAuth2 when that login backend is not configured.
type Authenticator struct {
	Users    auth.UserStore
	Tokens   auth.TokenStore
	Sessions auth.SessionStore
	Roles    *auth.RoleSettings
	LDAP     *auth.LDAPClient
	OAuth2   *auth.OAuth2Client
}

// Auth is the identity resolved for one request by the server's auth
// middleware. Role is the permission level enforced by the role-gated
// routes; it is admin when roles are not in effect.
type Auth struct {
	User        string
	SessionUser string
	StaticToken bool
	Role        auth.Role
}

type authKey struct{}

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
	s.sessions = s.authn.Sessions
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
		s.authLogger.Infow("UI authentication enabled", "users", n, "backends", s.loginBackends())
	case local:
		s.authLogger.Warnw("local login enabled but no users are configured yet",
			"backends", s.loginBackends(),
			"hint", "create the first account with: strangle-server user add <name> --password <pw>")
	default:
		s.authLogger.Infow("UI authentication enabled via external login backends", "backends", s.loginBackends())
	}
}

// loginBackends lists the enabled login backends ("local", "ldap", "oauth2",
// only the configured ones) for the startup log lines and the
// GET /api/v1/login/methods response.
func (s *Server) loginBackends() []string {
	b := []string{}
	if s.cfg.Auth.Local.Enabled {
		b = append(b, "local")
	}
	if s.cfg.Auth.LDAP.Enabled {
		b = append(b, "ldap")
	}
	if s.cfg.Auth.OAuth2.Enabled {
		b = append(b, "oauth2")
	}
	return b
}

// resolveAuth checks the credentials carried by r. A session wins over a
// bearer token; both are checked before the static token so a token endpoint
// never mistakes the machine credential for a user.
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
		}
	}
	a.StaticToken = s.bearerTokenOK(r)
	if !s.authOn {
		a.Role = auth.RoleAdmin
	}
	return a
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
	sess, err := s.sessions.Lookup(r.Context(), c.Value)
	if err != nil || sess == nil {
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

// authMiddleware resolves the identity once per request and attaches it to
// the request context; handlers read it through FromRequest. Whether a
// request is admitted is decided per route by the route table, not here.
func (s *Server) authMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		r := c.Request()
		a := s.resolveAuth(r)
		c.SetRequest(r.WithContext(context.WithValue(r.Context(), authKey{}, a)))
		return next(c)
	}
}

// requireAuth rejects requests without a session user; the route table
// applies it to every route that is not open.
func (s *Server) requireAuth(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		if s.authOn && FromRequest(c.Request()).User == "" {
			return errNotAuthenticated()
		}
		return next(c)
	}
}

// requireIdentity admits requests carrying a session or the static machine
// token; the route table applies it to the hook route, which machine
// accounts may reach without a session.
func (s *Server) requireIdentity(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		id := FromRequest(c.Request())
		if s.authOn && id.User == "" && !id.StaticToken {
			return errNotAuthenticated()
		}
		return next(c)
	}
}

// requireRole returns route-level middleware that admits the request when
// the resolved identity's role is one of roles. The static machine token
// bypasses the gate: it is a configured machine credential with operator
// standing.
func requireRole(roles ...auth.Role) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			id := FromRequest(c.Request())
			if !id.StaticToken {
				for _, r := range roles {
					if id.Role == r {
						return next(c)
					}
				}
				return errInsufficientRole(roleNames(roles))
			}
			return next(c)
		}
	}
}

// roleNames renders the admitted roles of a gate as "a, b or c" for the 403
// body.
func roleNames(roles []auth.Role) string {
	if len(roles) == 0 {
		return "any"
	}
	names := make([]string, len(roles))
	for i, r := range roles {
		names[i] = string(r)
	}
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}
