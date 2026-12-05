package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/kakwa/strangle/common/auth"
	"github.com/labstack/echo/v5"
)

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
func projectAccessMiddleware(api *API) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			r := c.Request()
			project := c.Param("project")
			if project != "" && !api.MayUse(r.Context(), r, project) {
				return apiStatus(http.StatusForbidden, errors.New("access to this project is denied"))
			}
			return next(c)
		}
	}
}

// requireRole returns route-level middleware that admits the request only
// when the resolved identity's role is at least min. The static machine
// token bypasses the gate: it is a configured machine credential with
// operator standing, the same as before roles existed.
func requireRole(min auth.Role) func(*API) echo.MiddlewareFunc {
	return requireRoleAny(min)
}

// requireRoleAny is requireRole with an admission set: the request passes
// when the role is at least min, or exactly one of the extra roles. The
// extras exist for roles outside the rank order that a single route should
// admit on top of a tier — the sync hook accepts the machine role, which
// sits below user and must not reach the other user-gated routes.
func requireRoleAny(min auth.Role, extra ...auth.Role) func(*API) echo.MiddlewareFunc {
	return func(api *API) echo.MiddlewareFunc {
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
