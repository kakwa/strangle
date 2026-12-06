package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/kakwa/strangle/controller/project_manager"
	"github.com/labstack/echo/v5"
)

type syncRequest struct {
	Branch string `json:"branch,omitempty"`
}

type syncResponse struct {
	Project string `json:"project"`
	Rev     string `json:"rev"`
	Changed bool   `json:"changed"`
}

// hookOK reports whether the resolved identity may call the project hook: a
// session user, the static machine token, or — in open mode without a
// configured static token — anyone. It is shared by the auth middleware
// (which lets hook requests through without a user) and the Hook handler.
func (s *Server) hookOK(r *http.Request) bool {
	if !hookPath(r) {
		return false
	}
	identity := FromRequest(r)
	return identity.User != "" || identity.StaticToken || (!s.authOn && s.authToken == "")
}

// Hook godoc
//
// @ID      post_projects_project_hook
// @Summary Synchronize a git-backed project (git hook)
// @Tags    projects
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Security syncToken
// @Param   project path string true "Project (project) name"
// @Param   request body syncRequest true "hook payload"
// @Success 200 {object} syncResponse "Synchronized"
// @Failure 400 {object} apiError "invalid request or not a git project"
// @Failure 401 {object} apiError "missing or invalid credentials"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown project"
// @Failure 502 {object} apiError "git failure"
// @Router  /api/v1/projects/{project}/hook [post]
func (s *Server) Hook(c *echo.Context) error {
	r := c.Request()
	if s.ctl.Syncer == nil {
		return apiStatus(http.StatusNotFound, errors.New("no git-backed project is configured"))
	}
	if !s.hookOK(r) {
		return apiStatus(http.StatusUnauthorized, errors.New("missing or invalid session or bearer token"))
	}
	if _, err := s.requireProject(c); err != nil {
		return err
	}
	var req syncRequest
	if err := c.Bind(&req); err != nil {
		return apiStatus(http.StatusBadRequest, err)
	}
	coll := c.Param("project")
	if !s.MayUse(r.Context(), r, coll) {
		return apiStatus(http.StatusForbidden, errors.New("access to this project is denied"))
	}
	rev, changed, err := s.ctl.Syncer.Sync(r.Context(), coll, req.Branch)
	if err != nil {
		switch {
		case errors.Is(err, project_manager.ErrUnknownTarget):
			return apiStatus(http.StatusNotFound, err)
		case errors.Is(err, project_manager.ErrNotGit):
			return apiStatus(http.StatusBadRequest, err)
		default:
			return apiStatus(http.StatusBadGateway, err)
		}
	}
	if s.ctl.Applier != nil {
		s.ctl.Applier.UpdateProjects(s.ctl.Syncer.Projects())
	}
	return c.JSON(http.StatusOK, syncResponse{Project: coll, Rev: rev, Changed: changed})
}

// hookPath reports whether r is the project hook route. The static
// machine token is only accepted there, never on a regular API route.
func hookPath(r *http.Request) bool {
	return r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/hook")
}
