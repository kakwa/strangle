package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/kakwa/strangle/model"
	"github.com/labstack/echo/v5"
)

// runTriggerRequest is the optional body of a manual run trigger. An empty
// body is accepted and triggers a normal run of the scoped playbook.
type runTriggerRequest struct {
	Comment string `json:"comment,omitempty"`
	Check   bool   `json:"check,omitempty"`
	// Limit is an Ansible host pattern. The host-scoped endpoint ignores it
	// and always uses the host from the URL.
	Limit string `json:"limit,omitempty"`
}

// runTriggerResponse confirms that a run record was created and its queue job
// was inserted.
type runTriggerResponse struct {
	Status   string `json:"status"`
	RunID    uint64 `json:"run_id"`
	Target   string `json:"target"`
	Playbook string `json:"playbook"`
	Check    bool   `json:"check,omitempty"`
	Comment  string `json:"comment,omitempty"`
	Limit    string `json:"limit,omitempty"`
}

// bindRunTrigger decodes an optional JSON body. Missing bodies are valid; a
// malformed body is not.
func bindRunTrigger(c *echo.Context) (runTriggerRequest, error) {
	var req runTriggerRequest
	if err := c.Bind(&req); err != nil && !errors.Is(err, io.EOF) {
		return req, err
	}
	return req, nil
}

// triggerRun creates the run record before enqueueing its job, so a worker can
// mark that exact record as running. limit is normally empty; a host-scoped
// trigger passes the host from the URL.
func (a *API) triggerRun(c *echo.Context, limit string) error {
	if _, err := a.playbookScope(c); err != nil {
		return err
	}
	if a.Store == nil {
		return apiStatus(http.StatusServiceUnavailable, errors.New("run history store is unavailable"))
	}
	if a.Enqueuer == nil {
		return apiStatus(http.StatusServiceUnavailable, errors.New("run triggering is unavailable"))
	}

	req, err := bindRunTrigger(c)
	if err != nil {
		return apiStatus(http.StatusBadRequest, err)
	}
	req.Comment = strings.TrimSpace(req.Comment)
	req.Limit = strings.TrimSpace(req.Limit)
	if limit != "" {
		req.Limit = limit
	}

	target, playbook := c.Param("collection"), c.Param("playbook")
	record := store.RunRecord{
		Target:   target,
		Playbook: playbook,
		Comment:  req.Comment,
		Limit:    req.Limit,
		Check:    req.Check,
		State:    store.RunStateQueued,
	}
	if err := a.Store.CreateRun(c.Request().Context(), &record); err != nil {
		return apiStatus(http.StatusInternalServerError, err)
	}
	jobID, err := a.Enqueuer.EnqueueRun(c.Request().Context(), target, playbook, record.ID, req.Check)
	if err != nil {
		return apiStatus(http.StatusInternalServerError, err)
	}
	record.JobID = jobID
	if err := a.Store.UpdateRun(c.Request().Context(), record); err != nil {
		if a.Logger != nil {
			a.Logger.Warnw("failed to store job ID for manual run",
				"run", record.ID, "error", err)
		}
	}

	return c.JSON(http.StatusAccepted, runTriggerResponse{
		Status:   store.RunStateQueued,
		RunID:    record.ID,
		Target:   target,
		Playbook: playbook,
		Check:    req.Check,
		Comment:  req.Comment,
		Limit:    req.Limit,
	})
}

// scopedRunDetail loads one run and checks that it belongs to the current
// collection/playbook. When host is set, the run must also have a per-host
// result for that host.
func (a *API) scopedRunDetail(c *echo.Context, host string) (store.RunRecord, error) {
	if _, err := a.playbookScope(c); err != nil {
		return store.RunRecord{}, err
	}
	if a.Store == nil {
		return store.RunRecord{}, apiStatus(http.StatusServiceUnavailable, errors.New("run history store is unavailable"))
	}
	id, err := strconv.ParseUint(c.Param("run"), 10, 64)
	if err != nil {
		return store.RunRecord{}, apiStatus(http.StatusBadRequest, fmt.Errorf("invalid run ID %q", c.Param("run")))
	}
	run, err := a.Store.Run(c.Request().Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.RunRecord{}, apiStatus(http.StatusNotFound, err)
		}
		return store.RunRecord{}, apiStatus(http.StatusInternalServerError, err)
	}
	target, playbook := c.Param("collection"), c.Param("playbook")
	if run.Target != target || run.Playbook != playbook {
		return store.RunRecord{}, apiStatus(http.StatusNotFound, store.ErrNotFound)
	}
	if host != "" {
		// A host-scoped trigger stores the host as the run's limit, so a
		// queued run is already reachable before its per-host recap exists.
		found := run.Limit == host
		if !found {
			hostRuns, err := a.Store.HostRuns(c.Request().Context(), host, 0)
			if err != nil {
				return store.RunRecord{}, apiStatus(http.StatusInternalServerError, err)
			}
			for _, hr := range hostRuns {
				if hr.RunID == id && hr.Target == target && hr.Playbook == playbook {
					found = true
					break
				}
			}
		}
		if !found {
			return store.RunRecord{}, apiStatus(http.StatusNotFound, store.ErrNotFound)
		}
	}
	return run, nil
}

// TriggerPlaybookRun godoc
//
// @ID      post_playbooks_playbook_runs
// @Summary Trigger a run of one playbook
// @Tags    runs
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Param   playbook path string true "Playbook (job) name from strangle.yml"
// @Param   request body runTriggerRequest false "optional comment, check flag and host limit"
// @Success 202 {object} runTriggerResponse "Run queued"
// @Failure 400 {object} apiError "invalid request"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown collection or playbook"
// @Failure 500 {object} apiError "store or queue error"
// @Failure 503 {object} apiError "run triggering unavailable"
// @Router  /api/v1/orgs/{org}/collections/{collection}/playbooks/{playbook}/runs [post]
func (a *API) TriggerPlaybookRun(c *echo.Context) error {
	return a.triggerRun(c, "")
}

// PlaybookRuns godoc
//
// @ID      get_playbooks_playbook_runs
// @Summary Run history of one playbook, newest first
// @Tags    runs
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Param   playbook path string true "Playbook (job) name from strangle.yml"
// @Param   limit query int false "Maximum number of runs" default(50)
// @Param   cursor query string false "Opaque pagination cursor"
// @Success 200 {object} runListResponse "Runs"
// @Failure 400 {object} apiError "invalid limit or cursor"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown collection or playbook"
// @Failure 500 {object} apiError "store error"
// @Router  /api/v1/orgs/{org}/collections/{collection}/playbooks/{playbook}/runs [get]
func (a *API) PlaybookRuns(c *echo.Context) error {
	if _, err := a.playbookScope(c); err != nil {
		return err
	}
	if a.Store == nil {
		return apiStatus(http.StatusServiceUnavailable, errors.New("run history store is unavailable"))
	}
	runs, err := a.Store.ListRuns(c.Request().Context(), 0)
	if err != nil {
		return apiStatus(http.StatusInternalServerError, err)
	}
	target, playbook := c.Param("collection"), c.Param("playbook")
	infos := make([]runInfo, 0, len(runs))
	for _, run := range runs {
		if run.Target != target || run.Playbook != playbook {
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

// PlaybookRun godoc
//
// @ID      get_playbooks_playbook_runs_run
// @Summary One run of one playbook, including logs and errors
// @Tags    runs
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Param   playbook path string true "Playbook (job) name from strangle.yml"
// @Param   run path uint64 true "Run ID"
// @Success 200 {object} store.RunRecord "Run"
// @Failure 400 {object} apiError "invalid run ID"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown run"
// @Failure 500 {object} apiError "store error"
// @Router  /api/v1/orgs/{org}/collections/{collection}/playbooks/{playbook}/runs/{run} [get]
func (a *API) PlaybookRun(c *echo.Context) error {
	run, err := a.scopedRunDetail(c, "")
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, run)
}

// TriggerHostRun godoc
//
// @ID      post_playbooks_playbook_hosts_host_runs
// @Summary Trigger a playbook run restricted to one host
// @Tags    hosts
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Param   playbook path string true "Playbook (job) name from strangle.yml"
// @Param   host path string true "Inventory host name"
// @Param   request body runTriggerRequest false "optional comment and check flag"
// @Success 202 {object} runTriggerResponse "Run queued"
// @Failure 400 {object} apiError "invalid request"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown collection, playbook or host"
// @Failure 500 {object} apiError "store or queue error"
// @Failure 503 {object} apiError "run triggering unavailable"
// @Router  /api/v1/orgs/{org}/collections/{collection}/playbooks/{playbook}/hosts/{host}/runs [post]
func (a *API) TriggerHostRun(c *echo.Context) error {
	return a.triggerRun(c, c.Param("host"))
}

// HostRun godoc
//
// @ID      get_playbooks_playbook_hosts_host_runs_run
// @Summary One run of one host for one playbook
// @Tags    hosts
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Param   playbook path string true "Playbook (job) name from strangle.yml"
// @Param   host path string true "Inventory host name"
// @Param   run path uint64 true "Run ID"
// @Success 200 {object} store.RunRecord "Run"
// @Failure 400 {object} apiError "invalid run ID"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown run or host"
// @Failure 500 {object} apiError "store error"
// @Router  /api/v1/orgs/{org}/collections/{collection}/playbooks/{playbook}/hosts/{host}/runs/{run} [get]
func (a *API) HostRun(c *echo.Context) error {
	run, err := a.scopedRunDetail(c, c.Param("host"))
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, run)
}

// runTasks lists the per-task results of one run after verifying the scope of
// the run detail URL.
func (a *API) runTasks(c *echo.Context, host string) error {
	if _, err := a.scopedRunDetail(c, host); err != nil {
		return err
	}
	tasks, err := a.Store.RunTasks(c.Request().Context(), numericIDFrom(c))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	if tasks == nil {
		tasks = []store.TaskRunRecord{}
	}
	page, err := paginate(c.Request(), tasks, defaultListLimit,
		func(task store.TaskRunRecord) cursorKey { return numericKey(task.ID) })
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, taskRunListResponse(page))
}

// numericIDFrom parses the run ID of a scoped run URL. scopedRunDetail has
// already validated it before this helper is used.
func numericIDFrom(c *echo.Context) uint64 {
	id, _ := strconv.ParseUint(c.Param("run"), 10, 64)
	return id
}

// PlaybookRunTasks godoc
//
// @ID      get_playbooks_playbook_runs_run_tasks
// @Summary Task results of one playbook run, newest first
// @Tags    runs
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Param   playbook path string true "Playbook (job) name from strangle.yml"
// @Param   run path uint64 true "Run ID"
// @Param   limit query int false "Maximum number of tasks" default(50)
// @Param   cursor query string false "Opaque pagination cursor"
// @Success 200 {object} taskRunListResponse "Tasks"
// @Failure 400 {object} apiError "invalid limit, cursor or run ID"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown run"
// @Failure 500 {object} apiError "store error"
// @Router  /api/v1/orgs/{org}/collections/{collection}/playbooks/{playbook}/runs/{run}/tasks [get]
func (a *API) PlaybookRunTasks(c *echo.Context) error {
	return a.runTasks(c, "")
}

// HostRunTasks godoc
//
// @ID      get_playbooks_playbook_hosts_host_runs_run_tasks
// @Summary Task results of one host-scoped run, newest first
// @Tags    hosts
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Param   playbook path string true "Playbook (job) name from strangle.yml"
// @Param   host path string true "Inventory host name"
// @Param   run path uint64 true "Run ID"
// @Param   limit query int false "Maximum number of tasks" default(50)
// @Param   cursor query string false "Opaque pagination cursor"
// @Success 200 {object} taskRunListResponse "Tasks"
// @Failure 400 {object} apiError "invalid limit, cursor or run ID"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown run or host"
// @Failure 500 {object} apiError "store error"
// @Router  /api/v1/orgs/{org}/collections/{collection}/playbooks/{playbook}/hosts/{host}/runs/{run}/tasks [get]
func (a *API) HostRunTasks(c *echo.Context) error {
	return a.runTasks(c, c.Param("host"))
}
