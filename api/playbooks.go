package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/kakwa/strangle/model"
	"github.com/labstack/echo/v5"
)

// Playbook files are small configuration sources. Cap reads so a misconfigured
// path pointing at a huge file cannot stall the API.
const maxPlaybookFileBytes = 1 << 20

type playbookInfo struct {
	Name        string     `json:"name"`
	Playbook    string     `json:"playbook"`
	Inventory   string     `json:"inventory"`
	LastStatus  string     `json:"last_status,omitempty"`
	LastRunID   uint64     `json:"last_run_id,omitempty"`
	LastRunAt   *time.Time `json:"last_run_at,omitempty"`
	Hosts       int        `json:"hosts"`
	FailedHosts int        `json:"failed_hosts"`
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
// @Param   limit query int false "Maximum number of entries" default(50)
// @Param   cursor query string false "Opaque pagination cursor"
// @Param   match query string false "Case-insensitive substring match on playbook name"
// @Success 200 {object} playbookListResponse "Playbooks"
// @Failure 400 {object} apiError "invalid limit or cursor"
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
	runs, err := a.Store.ListRuns(r.Context(), 0)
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
	infos := make([]playbookInfo, 0, len(t.Playbooks))
	for _, pb := range playbookInfos(t.Playbooks) {
		if !matchFilter(r, pb.Name) {
			continue
		}
		if run, ok := latest[pb.Name]; ok {
			pb.LastStatus = map[bool]string{true: "ok", false: "failed"}[run.Success]
			pb.LastRunID = run.ID
			at := run.FinishedAt
			pb.LastRunAt = &at
			pb.Hosts = run.Hosts
			pb.FailedHosts = run.FailedHosts
		}
		infos = append(infos, pb)
	}
	page, err := paginate(r, infos, defaultListLimit,
		func(pb playbookInfo) cursorKey { return stringKey(pb.Name) })
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, playbookListResponse(page))
}

// playbookFileResponse is the raw configuration source behind a playbook or
// inventory entry. Path is the configured path (as shown in the UI), not an
// absolute filesystem path.
type playbookFileResponse struct {
	Playbook string `json:"playbook"`
	Kind     string `json:"kind"`
	Path     string `json:"path"`
	Content  string `json:"content"`
}

// PlaybookFile godoc
//
// @ID      get_orgs_org_collections_collection_playbooks_playbook_files_kind
// @Summary Content of a playbook or inventory file
// @Description Reads a file configured for the named playbook. Only the configured playbook/inventory paths can be requested.
// @Tags    playbooks
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Param   playbook path string true "Playbook name"
// @Param   kind path string true "File kind" Enums(playbook, inventory)
// @Success 200 {object} playbookFileResponse
// @Failure 400 {object} apiError "invalid file kind"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown collection, playbook or file"
// @Failure 413 {object} apiError "file too large"
// @Failure 500 {object} apiError "could not read file"
// @Router  /api/v1/orgs/{org}/collections/{collection}/playbooks/{playbook}/files/{kind} [get]
func (a *API) PlaybookFile(c *echo.Context) error {
	t, err := a.requireCollection(c)
	if err != nil {
		return err
	}
	name := c.Param("playbook")
	pb, ok := t.Playbook(name)
	if !ok {
		return apiStatus(http.StatusNotFound,
			fmt.Errorf("unknown playbook %q for collection %q", name, t.Name))
	}

	kind := c.Param("kind")
	var configuredPath, resolvedPath string
	switch kind {
	case "playbook":
		configuredPath, resolvedPath = pb.Playbook, pb.PlaybookPath()
	case "inventory":
		configuredPath, resolvedPath = pb.Inventory, pb.InventoryPath()
	default:
		return apiStatus(http.StatusBadRequest, fmt.Errorf("unknown file kind %q", kind))
	}
	if resolvedPath == "" {
		return apiStatus(http.StatusNotFound, fmt.Errorf("no %s configured for playbook %q", kind, name))
	}

	f, err := os.Open(resolvedPath)
	if err != nil {
		if os.IsNotExist(err) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxPlaybookFileBytes+1))
	if err != nil {
		return apiStatus(http.StatusInternalServerError, err)
	}
	if len(data) > maxPlaybookFileBytes {
		return apiStatus(http.StatusRequestEntityTooLarge,
			fmt.Errorf("%s exceeds the %d byte limit", kind, maxPlaybookFileBytes))
	}

	return c.JSON(http.StatusOK, playbookFileResponse{
		Playbook: name,
		Kind:     kind,
		Path:     configuredPath,
		Content:  string(data),
	})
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
	Comment     string              `json:"comment,omitempty"`
	Limit       string              `json:"limit,omitempty"`
	Logs        []store.PlaybookLog `json:"logs,omitempty"`
	Errors      []store.PlaybookLog `json:"errors,omitempty"`
}

// newRunInfo copies a run record into the list summary, leaving out the full
// captured output (which the detail endpoints serve on demand).
func newRunInfo(run store.RunRecord) runInfo {
	return runInfo{
		ID: run.ID, Playbook: run.Playbook, StartedAt: run.StartedAt,
		FinishedAt: run.FinishedAt, DurationMS: run.DurationMS,
		ExitCode: run.ExitCode, Success: run.Success, State: run.State,
		Hosts: run.Hosts, FailedHosts: run.FailedHosts, Check: run.Check,
		Comment: run.Comment, Limit: run.Limit, Logs: run.Logs, Errors: run.Errors,
	}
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
// @Param   cursor query string false "Opaque pagination cursor"
// @Success 200 {object} runListResponse
// @Failure 400 {object} apiError "invalid limit or cursor"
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
	runs, err := a.Store.ListRuns(c.Request().Context(), 0)
	if err != nil {
		return apiStatus(http.StatusInternalServerError, err)
	}
	infos := make([]runInfo, 0, len(runs))
	for _, run := range runs {
		if run.Target != coll {
			continue
		}
		infos = append(infos, newRunInfo(run))
	}
	page, err := paginate(c.Request(), infos, defaultListLimit,
		func(run runInfo) cursorKey { return numericKey(run.ID) })
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, runListResponse(page))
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
