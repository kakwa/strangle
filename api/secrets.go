package api

import (
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/model"
	"github.com/labstack/echo/v5"
)

// Secret management endpoints. Secret values are shown once, on creation and
// on rotation, and again only through the explicit export endpoint: list and
// detail responses never carry values, and the worker resolves declared names
// from the store at run time.

type secretInfo struct {
	Name      string    `json:"name"`
	UpdatedAt time.Time `json:"updated_at"`
}

type secretListResponse struct {
	Data  []secretInfo `json:"data"`
	Links listLinks    `json:"_links"`
}

type secretCreateRequest struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// Setting, when present, version-manages the secret: the value is
	// generated from the generator when absent, and rotation follows the
	// setting. Without a setting the secret stays manually managed.
	Setting *store.Setting `json:"setting,omitempty"`
}

// secretValueResponse is the create/rotation response. The value is shown
// once; the API never returns it again except through the export endpoint.
// UUID identifies the current version of a versioned secret; clients keep it
// next to the cached value and report usage through the ticker.
type secretValueResponse struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	UUID  string `json:"uuid,omitempty"`
}

// secretExportResponse is the payload of the export endpoint: every secret of
// the project with its value.
type secretExportResponse struct {
	Project string            `json:"project"`
	Secrets map[string]string `json:"secrets"`
}

// ListSecrets godoc
//
// @ID      get_projects_project_secrets
// @Summary List the secrets stored for a project
// @Tags    secrets
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   project path string true "Project (project) name"
// @Param   limit query int false "Maximum number of entries" default(50)
// @Param   cursor query string false "Opaque pagination cursor"
// @Success 200 {object} secretListResponse "Stored secrets (values are never returned)"
// @Failure 400 {object} apiError "invalid limit or cursor"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown project"
// @Router  /api/v1/projects/{project}/secrets [get]
func (a *API) ListSecrets(c *echo.Context) error {
	r := c.Request()
	if _, err := a.requireProject(c); err != nil {
		return err
	}
	id, err := a.Store.ProjectID(r.Context(), c.Param("project"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	secrets, err := a.Store.ListSecrets(r.Context(), id)
	if err != nil {
		return apiStatus(http.StatusInternalServerError, err)
	}
	items := make([]secretInfo, 0, len(secrets))
	for _, s := range secrets {
		items = append(items, secretInfo{Name: s.Name, UpdatedAt: s.UpdatedAt})
	}
	page, err := paginate(r, items, defaultListLimit,
		func(i secretInfo) cursorKey { return stringKey(i.Name) })
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, secretListResponse(page))
}

// GetSecret godoc
//
// @ID      get_projects_project_secrets_name
// @Summary Read one secret of a project
// @Tags    secrets
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   project path string true "Project (project) name"
// @Param   name path string true "Secret name"
// @Success 200 {object} secretValueResponse "Value and current version UUID"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown project or secret"
// @Router  /api/v1/projects/{project}/secrets/{name} [get]
func (a *API) GetSecret(c *echo.Context) error {
	r := c.Request()
	if _, err := a.requireProject(c); err != nil {
		return err
	}
	id, err := a.Store.ProjectID(r.Context(), c.Param("project"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	value, versionUUID, err := a.Store.ReadSecret(r.Context(), id, c.Param("name"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		if errors.Is(err, store.ErrReservedSecretName) {
			return apiStatus(http.StatusBadRequest, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	if a.AuthLogger != nil {
		a.AuthLogger.Infow("secret read",
			"project", c.Param("project"), "secret", c.Param("name"))
	}
	return c.JSON(http.StatusOK, secretValueResponse{
		Name: c.Param("name"), Value: value, UUID: versionUUID,
	})
}

// CreateSecret godoc
//
// @ID      post_projects_project_secrets
// @Summary Store a secret for a project
// @Tags    secrets
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   project path string true "Project (project) name"
// @Param   request body secretCreateRequest true "secret details"
// @Success 201 {object} secretValueResponse "Created; the value is shown once"
// @Failure 400 {object} apiError "invalid request"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown project"
// @Failure 409 {object} apiError "secret name already exists"
// @Router  /api/v1/projects/{project}/secrets [post]
func (a *API) CreateSecret(c *echo.Context) error {
	r := c.Request()
	if _, err := a.requireProject(c); err != nil {
		return err
	}
	var req secretCreateRequest
	if err := c.Bind(&req); err != nil {
		return apiStatus(http.StatusBadRequest, err)
	}
	if req.Name == "" {
		return apiStatus(http.StatusBadRequest, errors.New("name is required"))
	}
	if !cfg.ValidSecretName(req.Name) {
		return apiStatus(http.StatusBadRequest, errors.New("invalid secret name (use letters, digits, '.', '_' or '-')"))
	}
	value := req.Value
	if value == "" && req.Setting != nil {
		// A setting with a generator but no explicit value: generate the
		// first value from the generator.
		var err error
		value, err = req.Setting.Generate()
		if err != nil {
			return apiStatus(http.StatusBadRequest, err)
		}
	}
	if value == "" {
		return apiStatus(http.StatusBadRequest, errors.New("value is required (or a setting that generates one)"))
	}
	id, err := a.Store.ProjectID(r.Context(), c.Param("project"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	secret := store.SecretRecord{ProjectID: id, Name: req.Name, Value: value}
	if err := a.Store.AddSecret(r.Context(), secret); err != nil {
		if errors.Is(err, store.ErrSecretExists) {
			return apiStatus(http.StatusConflict, err)
		}
		if errors.Is(err, store.ErrReservedSecretName) {
			return apiStatus(http.StatusBadRequest, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	if req.Setting != nil {
		// Version-manage the freshly stored secret; on failure the secret
		// itself stays usable, it is simply left manually managed.
		if err := a.Store.SetSecretSetting(r.Context(), id, req.Name, *req.Setting); err != nil {
			if a.Logger != nil {
				a.Logger.Errorw("event", "secret.setting_failed",
					"project", c.Param("project"), "secret", req.Name, "error", err)
			}
		}
	}
	if a.AuthLogger != nil {
		a.AuthLogger.Infow("secret stored",
			"project", c.Param("project"), "secret", req.Name)
	}
	_, versionUUID, _ := a.Store.ReadSecret(r.Context(), id, req.Name)
	return c.JSON(http.StatusCreated, secretValueResponse{Name: req.Name, Value: value, UUID: versionUUID})
}

// UpdateSecret godoc
//
// @ID      put_projects_project_secrets_name
// @Summary Rotate a stored secret of a project
// @Tags    secrets
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   project path string true "Project (project) name"
// @Param   name path string true "Secret name"
// @Param   request body secretCreateRequest true "new value"
// @Success 200 {object} secretValueResponse "Rotated; the value is shown once"
// @Failure 400 {object} apiError "invalid request"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown project or secret"
// @Router  /api/v1/projects/{project}/secrets/{name} [put]
func (a *API) UpdateSecret(c *echo.Context) error {
	r := c.Request()
	if _, err := a.requireProject(c); err != nil {
		return err
	}
	var req secretCreateRequest
	if err := c.Bind(&req); err != nil {
		return apiStatus(http.StatusBadRequest, err)
	}
	if req.Value == "" {
		return apiStatus(http.StatusBadRequest, errors.New("value is required"))
	}
	id, err := a.Store.ProjectID(r.Context(), c.Param("project"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	// A versioned secret rotates through the versioned path: the supplied
	// value replaces the current one, the old value becomes a previous
	// version, and the metadata and index are updated. An explicit PUT is an
	// admin action and always wins over the defer check.
	_, found, err := a.Store.SecretSetting(r.Context(), id, c.Param("name"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		if errors.Is(err, store.ErrReservedSecretName) {
			return apiStatus(http.StatusBadRequest, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	if found {
		res, err := a.Store.RotateSecret(r.Context(), id, c.Param("name"), store.RotateOptions{
			Value: req.Value, SkipDefer: true,
		})
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return apiStatus(http.StatusNotFound, err)
			}
			return apiStatus(http.StatusInternalServerError, err)
		}
		if a.AuthLogger != nil {
			a.AuthLogger.Infow("secret rotated",
				"project", c.Param("project"), "secret", c.Param("name"))
		}
		return c.JSON(http.StatusOK, secretValueResponse{
			Name: c.Param("name"), Value: res.Value, UUID: res.UUID,
		})
	}
	// Legacy path: the secret has no rotation setting and stays manually
	// managed — the value is simply replaced.
	if _, err := a.Store.UpdateSecret(r.Context(), id, c.Param("name"), req.Value); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	if a.AuthLogger != nil {
		a.AuthLogger.Infow("secret rotated",
			"project", c.Param("project"), "secret", c.Param("name"))
	}
	return c.JSON(http.StatusOK, secretValueResponse{Name: c.Param("name"), Value: req.Value})
}

// RotateSecretRequest is the optional body of the admin rotate endpoint. A
// value may be supplied to rotate to a specific value; otherwise the setting's
// generator produces the new value.
type RotateSecretRequest struct {
	Value string `json:"value,omitempty"`
}

// RotateSecret godoc
//
// @ID      post_projects_project_secrets_name_rotate
// @Summary Rotate a versioned secret now (generation-based)
// @Tags    secrets
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   project path string true "Project (project) name"
// @Param   name path string true "Secret name"
// @Param   request body RotateSecretRequest false "optional explicit value"
// @Success 200 {object} secretValueResponse "Rotated; the value is shown once"
// @Failure 400 {object} apiError "invalid request"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown project or secret"
// @Router  /api/v1/projects/{project}/secrets/{name}/rotate [post]
func (a *API) RotateSecret(c *echo.Context) error {
	r := c.Request()
	if _, err := a.requireProject(c); err != nil {
		return err
	}
	var req RotateSecretRequest
	// An empty body is fine: the value is generated from the setting.
	if err := c.Bind(&req); err != nil && !errors.Is(err, io.EOF) {
		return apiStatus(http.StatusBadRequest, err)
	}
	id, err := a.Store.ProjectID(r.Context(), c.Param("project"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	// A rotation setting is required for generation-based rotation.
	if _, found, err := a.Store.SecretSetting(r.Context(), id, c.Param("name")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		if errors.Is(err, store.ErrReservedSecretName) {
			return apiStatus(http.StatusBadRequest, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	} else if !found {
		return apiStatus(http.StatusBadRequest, store.ErrNoRotationSetting)
	}
	res, err := a.Store.RotateSecret(r.Context(), id, c.Param("name"), store.RotateOptions{
		Value:     req.Value,
		SkipDefer: true,
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	if a.AuthLogger != nil {
		a.AuthLogger.Infow("secret rotated",
			"project", c.Param("project"), "secret", c.Param("name"), "forced", res.Forced)
	}
	return c.JSON(http.StatusOK, secretValueResponse{
		Name: c.Param("name"), Value: res.Value, UUID: res.UUID,
	})
}

// DeleteSecret godoc
//
// @ID      delete_projects_project_secrets_name
// @Summary Remove a stored secret from a project
// @Tags    secrets
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   project path string true "Project (project) name"
// @Param   name path string true "Secret name"
// @Success 204 {string} string "Removed"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown project or secret"
// @Router  /api/v1/projects/{project}/secrets/{name} [delete]
func (a *API) DeleteSecret(c *echo.Context) error {
	r := c.Request()
	if _, err := a.requireProject(c); err != nil {
		return err
	}
	id, err := a.Store.ProjectID(r.Context(), c.Param("project"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	if err := a.Store.DeleteSecret(r.Context(), id, c.Param("name")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		if errors.Is(err, store.ErrReservedSecretName) {
			return apiStatus(http.StatusBadRequest, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	if a.AuthLogger != nil {
		a.AuthLogger.Infow("secret removed",
			"project", c.Param("project"), "secret", c.Param("name"))
	}
	return c.NoContent(http.StatusNoContent)
}

// ExportSecrets godoc
//
// @ID      get_projects_project_secrets_export
// @Summary Export every secret stored for a project
// @Tags    secrets
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   project path string true "Project (project) name"
// @Success 200 {object} secretExportResponse "All secrets, values included"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown project"
// @Router  /api/v1/projects/{project}/secrets/export [get]
func (a *API) ExportSecrets(c *echo.Context) error {
	r := c.Request()
	if _, err := a.requireProject(c); err != nil {
		return err
	}
	id, err := a.Store.ProjectID(r.Context(), c.Param("project"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	secrets, err := a.Store.ListSecrets(r.Context(), id)
	if err != nil {
		return apiStatus(http.StatusInternalServerError, err)
	}
	values := make(map[string]string, len(secrets))
	for _, s := range secrets {
		values[s.Name] = s.Value
	}
	if a.AuthLogger != nil {
		a.AuthLogger.Infow("secrets exported",
			"project", c.Param("project"), "count", len(secrets))
	}
	return c.JSON(http.StatusOK, secretExportResponse{
		Project: c.Param("project"),
		Secrets: values,
	})
}
