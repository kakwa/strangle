package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/kakwa/strangle/common/vault"
	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/model"
	"github.com/labstack/echo/v5"
)

// Secret management endpoints. Secret values are shown once, on creation and
// on rotation, and again only through the explicit export endpoint: list and
// detail responses never carry values, and the worker resolves declared names
// from the store at run time. A vault-type secret is the exception to value
// storage: its row holds only the KV path of the value, and the value itself
// is read from the configured Vault (or OpenBao) KV v2 mount on demand.

type secretInfo struct {
	Name string `json:"name"`
	Type string `json:"type"`
	// Path is the KV path of a vault-type secret; empty for internal.
	Path      string    `json:"path,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

type secretListResponse struct {
	Data  []secretInfo `json:"data"`
	Links listLinks    `json:"_links"`
}

type secretCreateRequest struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// Type selects where the value lives: internal (default) stores the
	// value in the database; vault stores only the KV path in the database
	// and reads the value from the configured Vault KV store on demand.
	Type string `json:"type,omitempty"`
	// Path is the KV v2 path, relative to the configured KV mount, of a
	// vault-type secret's value.
	Path string `json:"path,omitempty"`
	// Setting, when present, version-manages the secret: the value is
	// generated from the generator when absent, and rotation follows the
	// setting. Without a setting the secret stays manually managed. Only
	// internal secrets can carry a setting.
	Setting *store.Setting `json:"setting,omitempty"`
}

// secretValueResponse is the create/rotation response. The value is shown
// once; the API never returns it again except through the export endpoint.
// UUID identifies the current version of a versioned secret; clients keep it
// next to the cached value and report usage through the ticker. Path is
// echoed by the vault-secret path update, whose response carries no value.
type secretValueResponse struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	UUID  string `json:"uuid,omitempty"`
	Path  string `json:"path,omitempty"`
}

// validateKVPath checks a KV v2 path relative to the configured KV mount: it
// is trimmed of leading and trailing slashes and must not contain empty,
// "." or ".." segments.
func validateKVPath(path string) (string, error) {
	trimmed := strings.Trim(path, "/")
	if trimmed == "" {
		return "", errors.New("path must not be empty")
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("invalid vault path %q: segments must not be empty, \".\" or \"..\"", path)
		}
	}
	return trimmed, nil
}

// vaultValue resolves the value of a vault-type secret from the configured
// Vault KV store. The KV secret at the path holds one key per secret name,
// matching the shape the worker expects at run time. On failure it returns
// the HTTP status to answer with: 503 when the server has no vault block,
// 404 when the KV secret or key is missing, 502 for any other Vault error.
func (a *API) vaultValue(ctx context.Context, s store.SecretRecord) (string, int, error) {
	if a.Vault == nil {
		return "", http.StatusServiceUnavailable, errors.New("vault is not configured (server: vault block)")
	}
	data, err := a.Vault.ReadKV(ctx, s.Path)
	if err != nil {
		if errors.Is(err, vault.ErrNotFound) {
			return "", http.StatusNotFound, fmt.Errorf("no secrets stored at vault path %q", s.Path)
		}
		return "", http.StatusBadGateway, err
	}
	value, ok := data[s.Name]
	if !ok {
		return "", http.StatusNotFound, fmt.Errorf("vault secret %q: no key %q at path %q", s.Name, s.Name, s.Path)
	}
	return value, 0, nil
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
		items = append(items, secretInfo{
			Name: s.Name, Type: s.Type, Path: s.Path, UpdatedAt: s.UpdatedAt,
		})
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
// @Failure 404 {object} apiError "unknown project or secret, or no KV secret at the path (vault type)"
// @Failure 502 {object} apiError "Vault error (vault type)"
// @Failure 503 {object} apiError "vault is not configured (vault type)"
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
	name := c.Param("name")
	// Companion names are store internals: they are rejected before any
	// lookup, whether or not the companion record exists.
	if store.IsReservedName(name) {
		return apiStatus(http.StatusBadRequest, fmt.Errorf("secret %q: %w", name, store.ErrReservedSecretName))
	}
	// A vault-type secret has no stored value and no version metadata: its
	// value is read from the configured Vault KV store at its path.
	secret, err := a.Store.Secret(r.Context(), id, name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		if errors.Is(err, store.ErrReservedSecretName) {
			return apiStatus(http.StatusBadRequest, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	if secret.Type == store.SecretTypeVault {
		value, status, err := a.vaultValue(r.Context(), secret)
		if err != nil {
			return apiStatus(status, err)
		}
		if a.AuthLogger != nil {
			a.AuthLogger.Infow("secret read",
				"project", c.Param("project"), "secret", name, "type", "vault")
		}
		return c.JSON(http.StatusOK, secretValueResponse{Name: name, Value: value})
	}
	value, versionUUID, err := a.Store.ReadSecret(r.Context(), id, name)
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
		Name: name, Value: value, UUID: versionUUID,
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
// @Success 201 {object} secretValueResponse "Created; the value is shown once (internal type only)"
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
	secretType := req.Type
	switch secretType {
	case "":
		secretType = store.SecretTypeInternal
	case store.SecretTypeInternal, store.SecretTypeVault:
	default:
		return apiStatus(http.StatusBadRequest, fmt.Errorf("unknown secret type %q (use %q or %q)", req.Type, store.SecretTypeInternal, store.SecretTypeVault))
	}
	id, err := a.Store.ProjectID(r.Context(), c.Param("project"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	if secretType == store.SecretTypeVault {
		// A vault secret stores only the KV path of its value: no value and
		// no version management, the value itself lives in Vault.
		if req.Value != "" {
			return apiStatus(http.StatusBadRequest, errors.New("vault secrets must not store a value; set only the path"))
		}
		if req.Setting != nil {
			return apiStatus(http.StatusBadRequest, errors.New("vault secrets are not version-managed; omit the setting"))
		}
		path, perr := validateKVPath(req.Path)
		if perr != nil {
			return apiStatus(http.StatusBadRequest, perr)
		}
		secret := store.SecretRecord{ProjectID: id, Name: req.Name, Type: secretType, Path: path}
		if err := a.Store.AddSecret(r.Context(), secret); err != nil {
			if errors.Is(err, store.ErrSecretExists) {
				return apiStatus(http.StatusConflict, err)
			}
			if errors.Is(err, store.ErrReservedSecretName) {
				return apiStatus(http.StatusBadRequest, err)
			}
			return apiStatus(http.StatusInternalServerError, err)
		}
		if a.AuthLogger != nil {
			a.AuthLogger.Infow("secret stored",
				"project", c.Param("project"), "secret", req.Name, "type", "vault")
		}
		return c.JSON(http.StatusCreated, secretValueResponse{Name: req.Name, Path: path})
	}
	value := req.Value
	if value == "" && req.Setting != nil {
		// A setting with a generator but no explicit value: generate the
		// first value from the generator.
		value, err = req.Setting.Generate()
		if err != nil {
			return apiStatus(http.StatusBadRequest, err)
		}
	}
	if value == "" {
		return apiStatus(http.StatusBadRequest, errors.New("value is required (or a setting that generates one)"))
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
// @Param   request body secretCreateRequest true "new value (internal) or new path (vault)"
// @Success 200 {object} secretValueResponse "Rotated; the value is shown once (vault type: path updated, no value)"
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
	if req.Value == "" && req.Path == "" {
		return apiStatus(http.StatusBadRequest, errors.New("value (internal type) or path (vault type) is required"))
	}
	id, err := a.Store.ProjectID(r.Context(), c.Param("project"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	name := c.Param("name")
	// Companion names are store internals: they are rejected before any
	// lookup, whether or not the companion record exists.
	if store.IsReservedName(name) {
		return apiStatus(http.StatusBadRequest, fmt.Errorf("secret %q: %w", name, store.ErrReservedSecretName))
	}
	// The stored type decides what the update may change: a vault secret is
	// externally managed in Vault, so only its path can change; an internal
	// secret only its value.
	secret, err := a.Store.Secret(r.Context(), id, name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		if errors.Is(err, store.ErrReservedSecretName) {
			return apiStatus(http.StatusBadRequest, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	if secret.Type == store.SecretTypeVault {
		if req.Value != "" {
			return apiStatus(http.StatusBadRequest, store.ErrVaultSecretManagedExternally)
		}
		if req.Path == "" {
			return apiStatus(http.StatusBadRequest, errors.New("path is required to update a vault secret"))
		}
		path, perr := validateKVPath(req.Path)
		if perr != nil {
			return apiStatus(http.StatusBadRequest, perr)
		}
		updated, uerr := a.Store.UpdateSecretPath(r.Context(), id, name, path)
		if uerr != nil {
			if errors.Is(uerr, store.ErrNotFound) {
				return apiStatus(http.StatusNotFound, uerr)
			}
			return apiStatus(http.StatusInternalServerError, uerr)
		}
		if a.AuthLogger != nil {
			a.AuthLogger.Infow("secret path updated",
				"project", c.Param("project"), "secret", name)
		}
		return c.JSON(http.StatusOK, secretValueResponse{Name: name, Path: updated.Path})
	}
	if req.Path != "" {
		return apiStatus(http.StatusBadRequest, errors.New("path can only be set on vault-type secrets"))
	}
	// A versioned secret rotates through the versioned path: the supplied
	// value replaces the current one, the old value becomes a previous
	// version, and the metadata and index are updated. An explicit PUT is an
	// admin action and always wins over the defer check.
	_, found, err := a.Store.SecretSetting(r.Context(), id, name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	if found {
		res, err := a.Store.RotateSecret(r.Context(), id, name, store.RotateOptions{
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
				"project", c.Param("project"), "secret", name)
		}
		return c.JSON(http.StatusOK, secretValueResponse{
			Name: name, Value: res.Value, UUID: res.UUID,
		})
	}
	// Legacy path: the secret has no rotation setting and stays manually
	// managed — the value is simply replaced.
	if _, err := a.Store.UpdateSecret(r.Context(), id, name, req.Value); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	if a.AuthLogger != nil {
		a.AuthLogger.Infow("secret rotated",
			"project", c.Param("project"), "secret", name)
	}
	return c.JSON(http.StatusOK, secretValueResponse{Name: name, Value: req.Value})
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
// @Failure 404 {object} apiError "unknown project, or no KV secret at the path (vault type)"
// @Failure 502 {object} apiError "Vault error (vault type)"
// @Failure 503 {object} apiError "vault is not configured (vault type)"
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
		if s.Type == store.SecretTypeVault {
			// A vault secret's value is read from the configured Vault KV
			// store, not from the row.
			value, status, verr := a.vaultValue(r.Context(), s)
			if verr != nil {
				return apiStatus(status, verr)
			}
			values[s.Name] = value
			continue
		}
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
