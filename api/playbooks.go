package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/kakwa/strangle/model"
	"github.com/labstack/echo/v5"
)

type playbookInfo struct {
	Name       string     `json:"name"`
	Playbook   string     `json:"playbook"`
	Inventory  string     `json:"inventory"`
	LastStatus string     `json:"last_status,omitempty"`
	LastRunAt  *time.Time `json:"last_run_at,omitempty"`
}

// CollectionPlaybooks godoc
//
// @ID      get_orgs_org_collections_collection_playbooks
// @Summary Playbooks of this collection
// @Tags    playbooks
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Success 200 {object} map[string][]playbookInfo "Playbooks keyed by collection"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown collection"
// @Failure 500 {object} apiError "store error"
// @Router  /api/v1/orgs/{org}/collections/{collection}/playbooks [get]
func (a *API) CollectionPlaybooks(c *echo.Context) error {
	r := c.Request()
	coll, err := a.collectionScope(c)
	if err != nil {
		return err
	}
	t, _ := a.collectionIn(c.Param("org"), coll)
	runs, err := a.Store.ListRuns(r.Context(), 1000)
	if err != nil {
		return apiStatus(http.StatusInternalServerError, err)
	}
	latest := map[string]store.RunRecord{}
	for _, run := range runs {
		if run.Target != coll {
			continue
		}
		if cur, ok := latest[run.Playbook]; !ok || run.FinishedAt.After(cur.FinishedAt) {
			latest[run.Playbook] = run
		}
	}
	infos := playbookInfos(t.Playbooks)
	for i := range infos {
		if run, ok := latest[infos[i].Name]; ok {
			infos[i].LastStatus = map[bool]string{true: "ok", false: "failed"}[run.Success]
			at := run.FinishedAt
			infos[i].LastRunAt = &at
		}
	}
	return c.JSON(http.StatusOK, map[string][]playbookInfo{coll: infos})
}

// runInfo is the run summary used by the collection run list. The full output
// is intentionally left out: the detail endpoint serves it on demand.
type runInfo struct {
	ID          uint64              `json:"id"`
	Playbook    string              `json:"playbook"`
	StartedAt   time.Time           `json:"started_at"`
	FinishedAt  time.Time           `json:"finished_at"`
	DurationMS  int64               `json:"duration_ms"`
	ExitCode    int                 `json:"exit_code"`
	Success     bool                `json:"success"`
	State       string              `json:"state,omitempty"`
	Hosts       int                 `json:"hosts"`
	FailedHosts int                 `json:"failed_hosts"`
	Check       bool                `json:"check,omitempty"`
	Logs        []store.PlaybookLog `json:"logs,omitempty"`
	Errors      []store.PlaybookLog `json:"errors,omitempty"`
}

// CollectionRuns godoc
//
// @ID      get_orgs_org_collections_collection_runs
// @Summary Playbook runs of this collection, newest first
// @Tags    runs
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Param   limit query int false "Maximum number of runs" default(50)
// @Success 200 {array} runInfo
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown collection"
// @Failure 500 {object} apiError "store error"
// @Router  /api/v1/orgs/{org}/collections/{collection}/runs [get]
func (a *API) CollectionRuns(c *echo.Context) error {
	coll, err := a.collectionScope(c)
	if err != nil {
		return err
	}
	limit := intQuery(c.Request(), "limit", 50)
	if limit > 200 {
		limit = 200
	}
	runs, err := a.Store.ListRuns(c.Request().Context(), 1000)
	if err != nil {
		return apiStatus(http.StatusInternalServerError, err)
	}
	infos := make([]runInfo, 0, limit)
	for _, run := range runs {
		if run.Target != coll {
			continue
		}
		infos = append(infos, runInfo{
			ID: run.ID, Playbook: run.Playbook, StartedAt: run.StartedAt,
			FinishedAt: run.FinishedAt, DurationMS: run.DurationMS,
			ExitCode: run.ExitCode, Success: run.Success, State: run.State,
			Hosts: run.Hosts, FailedHosts: run.FailedHosts, Check: run.Check,
			Logs: run.Logs, Errors: run.Errors,
		})
		if len(infos) == limit {
			break
		}
	}
	return c.JSON(http.StatusOK, infos)
}

// CollectionRun godoc
//
// @ID      get_orgs_org_collections_collection_runs_run
// @Summary One playbook run of this collection, including logs and errors
// @Tags    runs
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Param   run path uint64 true "Run ID"
// @Success 200 {object} store.RunRecord
// @Failure 400 {object} apiError "invalid run ID"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown run"
// @Failure 500 {object} apiError "store error"
// @Router  /api/v1/orgs/{org}/collections/{collection}/runs/{run} [get]
func (a *API) CollectionRun(c *echo.Context) error {
	coll, err := a.collectionScope(c)
	if err != nil {
		return err
	}
	id, err := strconv.ParseUint(c.Param("run"), 10, 64)
	if err != nil {
		return apiStatus(http.StatusBadRequest, err)
	}
	run, err := a.Store.Run(c.Request().Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	if run.Target != coll {
		return apiStatus(http.StatusNotFound, store.ErrNotFound)
	}
	return c.JSON(http.StatusOK, run)
}
