package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kakwa/strangle/common/auth"
	"github.com/labstack/echo/v5"
)

type stubProjectAccess struct{ allowed map[string]bool }

func (s stubProjectAccess) Add(context.Context, string, string) error { return nil }
func (s stubProjectAccess) Remove(context.Context, string, string) error {
	return nil
}
func (s stubProjectAccess) List(context.Context, string) ([]auth.ProjectMembership, error) {
	return nil, nil
}
func (s stubProjectAccess) HasAny(context.Context) (bool, error) { return len(s.allowed) > 0, nil }
func (s stubProjectAccess) Allows(_ context.Context, _, project string) (bool, error) {
	return s.allowed[project], nil
}
func (s stubProjectAccess) Close() error { return nil }

func TestProjectAccessMiddleware(t *testing.T) {
	api := &API{
		AuthOn: true,
		Access: stubProjectAccess{allowed: map[string]bool{"edge": true}},
	}

	e := echo.New()
	e.HTTPErrorHandler = apiErrorHandler
	e.Use(projectAccessMiddleware(api))
	called := false
	ok := func(c *echo.Context) error {
		called = true
		return c.NoContent(http.StatusOK)
	}
	e.GET("/api/v1/projects/:project", ok)
	e.GET("/api/v1/projects", ok)

	cases := []struct {
		name     string
		path     string
		identity Auth
		wantCode int
	}{
		{"member", "/api/v1/projects/edge", Auth{User: "alice"}, http.StatusOK},
		{"foreign project", "/api/v1/projects/home", Auth{User: "alice"}, http.StatusForbidden},
		{"token scope mismatch", "/api/v1/projects/edge", Auth{
			User:        "alice",
			TokenScopes: []TokenScope{{Project: "home"}},
		}, http.StatusForbidden},
		{"no project parameter", "/api/v1/projects", Auth{User: "alice"}, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called = false
			r := httptest.NewRequest(http.MethodGet, tc.path, nil)
			r = r.WithContext(WithAuth(r.Context(), tc.identity))
			w := httptest.NewRecorder()
			e.ServeHTTP(w, r)

			if w.Code != tc.wantCode {
				t.Errorf("status = %d, want %d (body %s)", w.Code, tc.wantCode, w.Body.String())
			}
			if called != (tc.wantCode == http.StatusOK) {
				t.Errorf("handler called = %v, want %v", called, tc.wantCode == http.StatusOK)
			}
		})
	}
}
