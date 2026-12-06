package api

import (
	"errors"
	"net/http"
	"sort"

	"github.com/labstack/echo/v5"
)

type projectInfo struct {
	Name      string         `json:"name"`
	Playbooks []playbookInfo `json:"playbooks,omitempty"`
}

type projectDetailResponse struct {
	Name      string            `json:"name"`
	Playbooks []playbookInfo    `json:"playbooks"`
	Links     map[string]string `json:"links"`
}

// projectListResponse is the list envelope of projectInfo; the concrete
// response types named in the OpenAPI annotations exist because swag does not
// resolve generic types in @Success declarations.
type projectListResponse struct {
	Data  []projectInfo `json:"data"`
	Links listLinks     `json:"_links"`
}

// visibleProjects returns the projects the caller may see, as a flat
// list. A scoped bearer token only ever sees the project it was created
// for.
func (s *Server) visibleProjects(r *http.Request) []projectInfo {
	out := []projectInfo{}
	if s.ctl.Applier == nil {
		return out
	}
	allowed := s.accessibleTargets(r.Context(), r)
	for _, name := range s.ctl.Applier.ProjectNames() {
		if allowed != nil && !allowed[name] {
			continue
		}
		t, ok := s.ctl.Applier.Project(name)
		if !ok {
			continue
		}
		out = append(out, projectInfo{
			Name:      name,
			Playbooks: playbookInfos(t.Playbooks),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ListProjects godoc
//
// @ID      get_projects
// @Summary List the visible projects
// @Tags    projects
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   limit query int false "Maximum number of entries" default(50)
// @Param   cursor query string false "Opaque pagination cursor"
// @Success 200 {object} projectListResponse "Projects"
// @Failure 400 {object} apiError "invalid limit or cursor"
// @Failure 401 {object} apiError "not authenticated"
// @Router  /api/v1/projects [get]
func (s *Server) ListProjects(c *echo.Context) error {
	page, err := paginate(c.Request(), s.visibleProjects(c.Request()), defaultListLimit,
		func(col projectInfo) cursorKey { return stringKey(col.Name) })
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, projectListResponse(page))
}

// GetProject godoc
//
// @ID      get_projects_project
// @Summary Describe one project and its sub-resource links
// @Tags    projects
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   project path string true "Project (project) name"
// @Success 200 {object} projectDetailResponse "Project"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown project"
// @Router  /api/v1/projects/{project} [get]
func (s *Server) GetProject(c *echo.Context) error {
	t, err := s.requireProject(c)
	if err != nil {
		return err
	}
	if !s.MayUse(c.Request().Context(), c.Request(), t.Name) {
		return apiStatus(http.StatusForbidden, errors.New("access to this project is denied"))
	}
	return c.JSON(http.StatusOK, projectDetailResponse{
		Name:      t.Name,
		Playbooks: playbookInfos(t.Playbooks),
		Links: map[string]string{
			"hosts":     "/api/v1/projects/" + t.Name + "/hosts",
			"playbooks": "/api/v1/projects/" + t.Name + "/playbooks",
			"tokens":    "/api/v1/projects/" + t.Name + "/tokens",
			"secrets":   "/api/v1/projects/" + t.Name + "/secrets",
			"hook":      "/api/v1/projects/" + t.Name + "/hook",
		},
	})
}
