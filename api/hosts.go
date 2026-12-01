package api

import (
	"errors"
	"fmt"
	"net/http"
	"sort"

	"github.com/kakwa/strangle/controller/ssh"
	"github.com/kakwa/strangle/model"
	"github.com/labstack/echo/v5"
)

// patchOperation is one RFC 6902 operation. Only `replace`/`add` on
// /status and /fingerprint are accepted by the host status handler.
type patchOperation struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	Value string `json:"value"`
}

type hostStatusResponse struct {
	Status string `json:"status"`
	Host   string `json:"host"`
}

// syntheticHostRun represents a host-scoped run that has no per-host recap
// yet. The run's host limit is the only evidence linking it to the host.
func syntheticHostRun(run store.RunRecord, host string) store.HostRunRecord {
	status := run.State
	if status == "" || status == store.RunStateCompleted {
		status = map[bool]string{true: "ok", false: "failed"}[run.Success]
	}
	return store.HostRunRecord{
		RunID: run.ID, Target: run.Target, Playbook: run.Playbook,
		Host: host, StartedAt: run.StartedAt,
		DurationMS: run.DurationMS, ExitCode: run.ExitCode,
		Success: run.Success, Status: status,
	}
}

// mergeLatestRun keeps the newest recap for both the whole host and its
// playbook. Host lists use it to fold in host-scoped runs from the runs table.
func mergeLatestRun(record *store.HostRecord, run store.HostRunRecord) {
	if record.LastRuns == nil {
		record.LastRuns = make(map[string]store.HostRunRecord)
	}
	if current, ok := record.LastRuns[run.Playbook]; !ok || run.RunID > current.RunID {
		record.LastRuns[run.Playbook] = run
	}
	if record.LastRun == nil || run.RunID > record.LastRun.RunID {
		latest := run
		record.LastRun = &latest
	}
}

// ListHosts godoc
//
// @ID      get_orgs_org_collections_collection_hosts
// @Summary Hosts of this collection
// @Tags    hosts
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Param   limit query int false "Maximum number of entries" default(50)
// @Param   cursor query string false "Opaque pagination cursor"
// @Param   match query string false "Case-insensitive substring match on host name"
// @Success 200 {object} hostListResponse "Hosts"
// @Failure 400 {object} apiError "invalid limit or cursor"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown collection"
// @Failure 500 {object} apiError "store error"
// @Router  /api/v1/orgs/{org}/collections/{collection}/hosts [get]
func (a *API) ListHosts(c *echo.Context) error {
	r := c.Request()
	coll, err := a.collectionScope(c)
	if err != nil {
		return err
	}
	hosts, err := a.Store.ListHosts(r.Context())
	if err != nil {
		return apiStatus(http.StatusInternalServerError, err)
	}
	allowed := map[string]bool{coll: true}
	if a.restricted(r.Context()) {
		allowed = a.accessibleTargets(r.Context(), r)
	}
	filtered := make([]store.HostRecord, 0, len(hosts))
	for _, h := range hosts {
		if h.Target == coll && targetVisible(allowed, h.Target) && matchFilter(r, h.Name) {
			filtered = append(filtered, h)
		}
	}
	// Host-scoped runs can be visible before their per-host recap is saved.
	// Fold those into the same last_run payload so clients do not have to
	// probe every host separately.
	allRuns, err := a.Store.ListRuns(r.Context(), 0)
	if err != nil {
		return apiStatus(http.StatusInternalServerError, err)
	}
	byName := make(map[string]int, len(filtered))
	for i := range filtered {
		byName[filtered[i].Name] = i
	}
	for _, run := range allRuns {
		if run.Limit == "" || run.Target != coll || !targetVisible(allowed, run.Target) {
			continue
		}
		pos, ok := byName[run.Limit]
		if !ok {
			continue
		}
		synthetic := syntheticHostRun(run, run.Limit)
		if current, exists := filtered[pos].LastRuns[synthetic.Playbook]; exists &&
			current.RunID >= synthetic.RunID {
			continue
		}
		mergeLatestRun(&filtered[pos], synthetic)
	}
	page, err := paginate(r, filtered, defaultListLimit,
		func(h store.HostRecord) cursorKey { return stringKey(h.Name) })
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, hostListResponse(page))
}

// HostRuns godoc
//
// @ID      get_playbooks_playbook_hosts_host_runs
// @Summary Run history of one host for one playbook
// @Tags    hosts
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Param   playbook path string true "Playbook (job) name from strangle.yml"
// @Param   host path string true "Inventory host name"
// @Param   limit query int false "Maximum number of entries" default(10)
// @Param   cursor query string false "Opaque pagination cursor"
// @Success 200 {object} hostRunListResponse "Host runs"
// @Failure 400 {object} apiError "invalid limit or cursor"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown collection or playbook"
// @Failure 500 {object} apiError "store error"
// @Router  /api/v1/orgs/{org}/collections/{collection}/playbooks/{playbook}/hosts/{host}/runs [get]
func (a *API) HostRuns(c *echo.Context) error {
	r := c.Request()
	if _, err := a.playbookScope(c); err != nil {
		return err
	}
	coll, playbook := c.Param("collection"), c.Param("playbook")
	// The store returns runs of this host across every collection, newest
	// first. Fetch them all, apply the route's scope and paginate afterwards:
	// a global store limit would hide matching runs behind newer runs of
	// another collection or playbook.
	runs, err := a.Store.HostRuns(r.Context(), c.Param("host"), 0)
	if err != nil {
		return apiStatus(http.StatusInternalServerError, err)
	}
	allowed := map[string]bool{coll: true}
	if a.restricted(r.Context()) {
		allowed = a.accessibleTargets(r.Context(), r)
	}
	filtered := make([]store.HostRunRecord, 0, len(runs))
	for _, run := range runs {
		if run.Target == coll && run.Playbook == playbook && targetVisible(allowed, run.Target) {
			filtered = append(filtered, run)
		}
	}
	// A host-scoped manual run has no per-host recap until it finishes, but
	// its stored limit already identifies the host. Include those queued runs
	// so the run list and detail endpoint agree as soon as the POST returns.
	allRuns, err := a.Store.ListRuns(r.Context(), 0)
	if err != nil {
		return apiStatus(http.StatusInternalServerError, err)
	}
	seen := make(map[uint64]bool, len(filtered))
	for _, run := range filtered {
		seen[run.RunID] = true
	}
	for _, run := range allRuns {
		if seen[run.ID] || run.Target != coll || run.Playbook != playbook ||
			run.Limit != c.Param("host") || !targetVisible(allowed, run.Target) {
			continue
		}
		filtered = append(filtered, syntheticHostRun(run, c.Param("host")))
	}
	sort.Slice(filtered, func(i, j int) bool { return filtered[i].RunID > filtered[j].RunID })
	page, err := paginate(r, filtered, 10,
		func(run store.HostRunRecord) cursorKey { return numericKey(run.RunID) })
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, hostRunListResponse(page))
}

// ListHostKeys godoc
//
// @ID      get_orgs_org_collections_collection_hostkeys
// @Summary SSH host keys of a collection awaiting a trust decision
// @Tags    ssh
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Param   limit query int false "Maximum number of entries" default(50)
// @Param   cursor query string false "Opaque pagination cursor"
// @Success 200 {object} hostKeyListResponse "Host keys awaiting a decision"
// @Failure 400 {object} apiError "invalid limit or cursor"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown collection"
// @Router  /api/v1/orgs/{org}/collections/{collection}/hostkeys [get]
func (a *API) ListHostKeys(c *echo.Context) error {
	r := c.Request()
	if _, err := a.requireCollection(c); err != nil {
		return err
	}
	id, err := a.Store.CollectionID(r.Context(), c.Param("org"), c.Param("collection"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	records, err := a.Store.ListHostKeys(r.Context(), id)
	if err != nil {
		return apiStatus(http.StatusInternalServerError, err)
	}
	// Approved keys are out of scope: only the keys that still need an
	// operator decision (pending or rejected) are listed.
	keys := make([]ssh.HostKey, 0, len(records))
	for _, rec := range records {
		if rec.Status == store.HostKeyApproved {
			continue
		}
		keys = append(keys, ssh.HostKey{
			Host:        rec.Host,
			Fingerprint: rec.Fingerprint,
			PublicKey:   rec.PublicKey,
			Status:      rec.Status,
			FirstSeen:   rec.FirstSeen,
		})
	}
	page, err := paginate(r, keys, defaultListLimit,
		func(k ssh.HostKey) cursorKey { return stringKey(k.Host + "\x00" + k.Fingerprint) })
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, hostKeyListResponse(page))
}

// PatchHost godoc
//
// @ID      patch_orgs_org_collections_collection_hosts_host
// @Summary Approve or reject a host's pending SSH key with JSON Patch
// @Tags    ssh
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Param   host path string true "Inventory host name"
// @Param   request body []patchOperation true "JSON Patch operations on /status and /fingerprint"
// @Success 200 {object} hostStatusResponse "Updated"
// @Failure 400 {object} apiError "invalid patch or status, or SSH approval disabled"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "no pending key or unknown collection"
// @Failure 409 {object} apiError "fingerprint mismatch"
// @Router  /api/v1/orgs/{org}/collections/{collection}/hosts/{host} [patch]
func (a *API) PatchHost(c *echo.Context) error {
	var ops []patchOperation
	if err := c.Bind(&ops); err != nil {
		return apiStatus(http.StatusBadRequest, fmt.Errorf("invalid JSON Patch: %w", err))
	}
	var status, fingerprint string
	for _, op := range ops {
		var value *string
		switch op.Path {
		case "/status":
			value = &status
		case "/fingerprint":
			value = &fingerprint
		default:
			return apiStatus(http.StatusBadRequest, fmt.Errorf("unsupported JSON Patch path %q", op.Path))
		}
		if op.Op != "replace" && op.Op != "add" {
			return apiStatus(http.StatusBadRequest, fmt.Errorf("unsupported operation %q on %s", op.Op, op.Path))
		}
		*value = op.Value
	}
	if status != "approved" && status != "rejected" {
		return apiStatus(http.StatusBadRequest, errors.New("status must be \"approved\" or \"rejected\""))
	}
	if a.SSH == nil {
		return apiStatus(http.StatusBadRequest, errors.New("SSH host key approval is not enabled"))
	}
	r := c.Request()
	id, err := a.Store.CollectionID(r.Context(), c.Param("org"), c.Param("collection"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	host := c.Param("host")
	if status == "approved" {
		err = a.Store.ApproveHostKey(r.Context(), id, host, fingerprint)
	} else {
		err = a.Store.RejectHostKey(r.Context(), id, host)
	}
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNoPendingHostKey):
			return apiStatus(http.StatusNotFound, err)
		case errors.Is(err, store.ErrHostKeyFingerprintMismatch):
			return apiStatus(http.StatusConflict, err)
		default:
			return apiStatus(http.StatusInternalServerError, err)
		}
	}
	return c.JSON(http.StatusOK, hostStatusResponse{Status: status, Host: host})
}
