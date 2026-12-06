package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kakwa/strangle/common/auth"
	"github.com/labstack/echo/v5"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestApi(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Api Suite")
}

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

var _ = Describe("ProjectAccessMiddleware", func() {
	s := &Server{
		authOn: true,
		authn: &Authenticator{
			Access: stubProjectAccess{allowed: map[string]bool{"edge": true}},
		},
	}

	e := echo.New()
	e.HTTPErrorHandler = apiErrorHandler
	e.Use(s.projectAccessMiddleware())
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
		It(tc.name, func() {
			called = false
			r := httptest.NewRequest(http.MethodGet, tc.path, nil)
			r = r.WithContext(WithAuth(r.Context(), tc.identity))
			w := httptest.NewRecorder()
			e.ServeHTTP(w, r)

			Expect(w.Code).To(Equal(tc.wantCode), "body %s", w.Body.String())
			Expect(called).To(Equal(tc.wantCode == http.StatusOK))
		})
	}
})
