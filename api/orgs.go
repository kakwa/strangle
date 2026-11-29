package api

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/labstack/echo/v5"
)

type orgInfo struct {
	Name        string           `json:"name"`
	Collections []collectionInfo `json:"collections"`
}

type collectionInfo struct {
	Name      string         `json:"name"`
	Org       string         `json:"org"`
	Playbooks []playbookInfo `json:"playbooks,omitempty"`
}

type orgCreateRequest struct {
	Name string `json:"name"`
}

type orgCreateResponse struct {
	Name        string           `json:"name"`
	Collections []collectionInfo `json:"collections"`
}

type collectionDetailResponse struct {
	Name      string            `json:"name"`
	Org       string            `json:"org"`
	Playbooks []playbookInfo    `json:"playbooks"`
	Links     map[string]string `json:"links"`
}

// orgNamePattern keeps API-created org names usable as URL segments and in
// configuration files.
var orgNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// ListOrgs godoc
//
// @ID      get_orgs
// @Summary List visible organizations and their collections
// @Tags    collections
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   limit query int false "Maximum number of entries" default(50)
// @Param   cursor query string false "Opaque pagination cursor"
// @Success 200 {object} orgListResponse "Organizations"
// @Failure 400 {object} apiError "invalid limit or cursor"
// @Failure 401 {object} apiError "not authenticated"
// @Router  /api/v1/orgs [get]
func (a *API) ListOrgs(c *echo.Context) error {
	page, err := paginate(c.Request(), a.visibleOrganizations(c.Request()), defaultListLimit,
		func(o orgInfo) cursorKey { return stringKey(o.Name) })
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, orgListResponse(page))
}

// CreateOrg godoc
//
// @ID      post_orgs
// @Summary Create an organization
// @Tags    collections
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   request body orgCreateRequest true "organization"
// @Success 201 {object} orgCreateResponse "Created organization"
// @Failure 400 {object} apiError "invalid name"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 409 {object} apiError "organization already exists"
// @Failure 503 {object} apiError "store unavailable"
// @Router  /api/v1/orgs [post]
func (a *API) CreateOrg(c *echo.Context) error {
	if len(FromRequest(c.Request()).TokenScopes) > 0 {
		return apiStatus(http.StatusForbidden, errors.New("a scoped token cannot create organizations"))
	}
	if a.Store == nil {
		return apiStatus(http.StatusServiceUnavailable, errors.New("organization storage is not configured"))
	}
	var req orgCreateRequest
	if err := c.Bind(&req); err != nil {
		return apiStatus(http.StatusBadRequest, err)
	}
	name := strings.TrimSpace(req.Name)
	if !orgNamePattern.MatchString(name) {
		return apiStatus(http.StatusBadRequest, errors.New("invalid organization name"))
	}
	org, err := a.Store.CreateOrg(c.Request().Context(), name)
	if err != nil {
		if strings.Contains(err.Error(), "already exists") {
			return apiStatus(http.StatusConflict, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	return c.JSON(http.StatusCreated, orgCreateResponse{Name: org.Name, Collections: []collectionInfo{}})
}

// GetOrg godoc
//
// @ID      get_orgs_org
// @Summary Describe one organization
// @Tags    collections
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Success 200 {object} orgInfo "Organization"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 404 {object} apiError "unknown org"
// @Router  /api/v1/orgs/{org} [get]
func (a *API) GetOrg(c *echo.Context) error {
	org := c.Param("org")
	for _, o := range a.visibleOrganizations(c.Request()) {
		if o.Name == org {
			return c.JSON(http.StatusOK, o)
		}
	}
	return apiStatus(http.StatusNotFound, fmt.Errorf("unknown org %q", org))
}

// ListCollections godoc
//
// @ID      get_orgs_org_collections
// @Summary List the collections of an organization
// @Tags    collections
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   limit query int false "Maximum number of entries" default(50)
// @Param   cursor query string false "Opaque pagination cursor"
// @Success 200 {object} collectionListResponse "Collections"
// @Failure 400 {object} apiError "invalid limit or cursor"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 404 {object} apiError "unknown org"
// @Router  /api/v1/orgs/{org}/collections [get]
func (a *API) ListCollections(c *echo.Context) error {
	org := c.Param("org")
	for _, o := range a.visibleOrganizations(c.Request()) {
		if o.Name == org {
			page, err := paginate(c.Request(), o.Collections, defaultListLimit,
				func(col collectionInfo) cursorKey { return stringKey(col.Name) })
			if err != nil {
				return err
			}
			return c.JSON(http.StatusOK, collectionListResponse(page))
		}
	}
	return apiStatus(http.StatusNotFound, fmt.Errorf("unknown org %q", org))
}

// GetCollection godoc
//
// @ID      get_orgs_org_collections_collection
// @Summary Describe one collection and its sub-resource links
// @Tags    collections
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Success 200 {object} collectionDetailResponse "Collection"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown collection"
// @Router  /api/v1/orgs/{org}/collections/{collection} [get]
func (a *API) GetCollection(c *echo.Context) error {
	t, err := a.requireCollection(c)
	if err != nil {
		return err
	}
	if !a.MayUse(c.Request().Context(), c.Request(), c.Param("org"), t.Name) {
		return apiStatus(http.StatusForbidden, errors.New("access to this collection is denied"))
	}
	return c.JSON(http.StatusOK, collectionDetailResponse{
		Name:      t.Name,
		Org:       orgOf(t),
		Playbooks: playbookInfos(t.Playbooks),
		Links:     collectionLinks(c.Param("org"), t.Name),
	})
}
