package api

import (
	"errors"
	"io"
	"net/http"

	"github.com/kakwa/strangle/model"
	"github.com/labstack/echo/v5"
)

// Ticker endpoint: clients report that they used a secret version by its
// UUID. The route is project-scoped, so normal authentication and the
// project-access middleware apply, and the UUID must belong to the project
// named in the URL. The UUID is a handle, not a credential, and the endpoint
// never returns or touches the secret value.

type tickRequest struct {
	Client  string `json:"client"`
	Comment string `json:"comment,omitempty"`
}

type tickPreviousResponse struct {
	Status  string `json:"status"`
	Current string `json:"current"`
}

type tickRetiredResponse struct {
	Current string `json:"current"`
}

// TickSecret godoc
//
// @ID      post_projects_project_secrets_tickers_uuid
// @Summary Report usage of a secret version by its UUID
// @Tags    secrets
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   project path string true "Project (project) name"
// @Param   uuid path string true "UUID of the secret version in use"
// @Param   request body tickRequest true "client identity"
// @Success 204 {string} string "Version is current; tick recorded"
// @Success 200 {object} tickPreviousResponse "Newer version exists: re-fetch"
// @Failure 404 {object} apiError "unknown project or UUID"
// @Failure 410 {object} tickRetiredResponse "Version retired: re-fetch"
// @Router  /api/v1/projects/{project}/secret-tickers/{uuid} [post]
func (s *Server) TickSecret(c *echo.Context) error {
	r := c.Request()
	versionUUID := c.Param("uuid")
	project, err := s.requireProject(c)
	if err != nil {
		return err
	}
	var req tickRequest
	if err := c.Bind(&req); err != nil {
		if !errors.Is(err, io.EOF) {
			return apiStatus(http.StatusBadRequest, err)
		}
		// An empty body is fine; the client is required either way.
	}
	if req.Client == "" {
		return apiStatus(http.StatusBadRequest, errors.New("client is required"))
	}
	projectID, name, err := s.ctl.Store.VersionOf(r.Context(), versionUUID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	owner, err := s.ctl.Store.ProjectName(r.Context(), projectID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	if owner != project.Name {
		return apiStatus(http.StatusNotFound,
			errors.New("unknown UUID for this project"))
	}
	res, err := s.ctl.Store.Tick(r.Context(), versionUUID, req.Client)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	switch res.Status {
	case store.TickCurrent:
		return c.NoContent(http.StatusNoContent)
	case store.TickPrevious:
		// A previous version still in use past its migration window is the
		// version.stale alert: log it, and tell the client to re-fetch.
		if s.logger != nil {
			s.logger.Warnw("event", "version.stale",
				"project", project.Name, "secret", name,
				"version", versionUUID, "current", res.Current, "client", req.Client)
		}
		return c.JSON(http.StatusOK, tickPreviousResponse{
			Status: store.TickPrevious, Current: res.Current,
		})
	case store.TickRetired:
		return c.JSON(http.StatusGone, tickRetiredResponse{Current: res.Current})
	}
	return apiStatus(http.StatusInternalServerError, errors.New("unexpected tick status"))
}
