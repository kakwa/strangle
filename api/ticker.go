package api

import (
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/kakwa/strangle/model"
	"github.com/labstack/echo/v5"
)

// Ticker endpoint: clients report that they used a secret version by its
// UUID. The UUID is a handle, not a credential — the request still goes
// through normal authentication, and the handler re-checks project access
// because the route is not project-scoped. The endpoint never returns or
// touches the secret value.

const (
	// tickerLimit bounds how often one client may tick within tickerWindow.
	tickerLimit  = 10
	tickerWindow = time.Minute
)

// tickerLimiter is a per-client sliding-window rate limiter. It is in memory
// and per process: a restarted server forgets the window, which is fine for
// a watchdog that is debounced at the store level anyway.
type tickerLimiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}

func newTickerLimiter() *tickerLimiter {
	return &tickerLimiter{hits: map[string][]time.Time{}}
}

// allow reports whether key may tick at now, recording the tick when it may.
func (l *tickerLimiter) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-tickerWindow)
	hits := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if t.After(cutoff) {
			hits = append(hits, t)
		}
	}
	if len(hits) >= tickerLimit {
		l.hits[key] = hits
		return false
	}
	l.hits[key] = append(hits, now)
	if len(l.hits) > 1024 { // opportunistic prune of drained keys
		for k, v := range l.hits {
			if len(v) == 0 {
				delete(l.hits, k)
			}
		}
	}
	return true
}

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
// @ID      post_ticker_uuid
// @Summary Report usage of a secret version by its UUID
// @Tags    secrets
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   uuid path string true "UUID of the secret version in use"
// @Param   request body tickRequest true "client identity"
// @Success 204 {string} string "Version is current; tick recorded"
// @Success 200 {object} tickPreviousResponse "Newer version exists: re-fetch"
// @Failure 404 {object} apiError "unknown UUID"
// @Failure 410 {object} tickRetiredResponse "Version retired: re-fetch"
// @Failure 429 {object} apiError "rate limit exceeded"
// @Router  /api/v1/ticker/{uuid} [post]
func (a *API) TickSecret(c *echo.Context) error {
	r := c.Request()
	versionUUID := c.Param("uuid")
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
	if a.TickLimiter != nil && !a.TickLimiter.allow(req.Client, time.Now()) {
		return apiStatus(http.StatusTooManyRequests, errors.New("tick rate limit exceeded"))
	}
	projectID, name, err := a.Store.VersionOf(r.Context(), versionUUID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	project, err := a.Store.ProjectName(r.Context(), projectID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	if !a.MayUse(r.Context(), r, project) {
		return apiStatus(http.StatusForbidden, errors.New("access to this project is denied"))
	}
	res, err := a.Store.Tick(r.Context(), versionUUID, req.Client)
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
		if a.Logger != nil {
			a.Logger.Warnw("event", "version.stale",
				"project", project, "secret", name,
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
