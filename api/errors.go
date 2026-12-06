package api

import (
	"errors"
	"net/http"

	"github.com/labstack/echo/v5"
)

// apiError is the uniform error body of the versioned API.
type apiError struct {
	Error string `json:"error"`
}

// statusError pairs an HTTP status with the error to report. Handlers return
// it; the server's error handler writes the uniform error body.
type statusError struct {
	code int
	err  error
}

func (e *statusError) Error() string { return e.err.Error() }

func (e *statusError) Unwrap() error { return e.err }

func apiStatus(code int, err error) *statusError {
	return &statusError{code: code, err: err}
}

// apiErrorHandler writes the uniform error body for a statusError (or an
// Echo HTTPError), with a 500 fallback for anything else.
func apiErrorHandler(c *echo.Context, err error) {
	code := http.StatusInternalServerError
	var se *statusError
	if errors.As(err, &se) {
		code = se.code
	} else if he, ok := err.(*echo.HTTPError); ok {
		code = he.Code
	}
	_ = c.JSON(code, apiError{Error: err.Error()})
}
