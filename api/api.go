package api

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/kakwa/strangle/common/auth"
	"github.com/kakwa/strangle/common/logging"
	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/controller"
	"github.com/kakwa/strangle/ui"
	"github.com/labstack/echo/v5"
	echoSwagger "github.com/swaggo/echo-swagger/v2"
	swag "github.com/swaggo/swag/v2"
	"go.uber.org/zap"

	_ "github.com/kakwa/strangle/api/docs" // swag-generated OpenAPI module
)

type Server struct {
	cfg        *cfg.ServerConfig
	ctl        *controller.Controller
	authn      *Authenticator
	e          *echo.Echo
	sessions   *auth.Sessions
	authOn     bool
	authToken  string
	logger     *zap.SugaredLogger
	authLogger *zap.SugaredLogger
}

// New returns a Server. The web UI is embedded in the binary; build it with
// `make ui` (or `make build`) before compiling. The listen address, TLS
// keypair, auth_disable flag and static hook token are read from serverCfg.
// ctl and authn may be nil (the empty macros); a nil field of either leaves
// the corresponding feature off (see Controller and Authenticator).
func New(serverCfg *cfg.ServerConfig, ctl *controller.Controller, authn *Authenticator, logger *zap.Logger) *Server {
	if ctl == nil {
		ctl = &controller.Controller{}
	}
	if authn == nil {
		authn = &Authenticator{}
	}
	// The problem documents' type URLs point at the configured docs page;
	// fall back to the repository default for configs that skipped
	// validation (e.g. raw ServerConfig literals in tests).
	docsBase := strings.TrimSpace(serverCfg.ProblemDocsURL)
	if docsBase == "" {
		docsBase = defaultProblemDocsBase
	}
	problemDocsBase = docsBase
	return &Server{
		cfg:        serverCfg,
		ctl:        ctl,
		authn:      authn,
		authToken:  serverCfg.Auth.Token,
		logger:     logging.WithComponent(logger, logging.ComponentAPI),
		authLogger: logging.WithComponent(logger, logging.ComponentAuth),
	}
}

// Routes builds the HTTP handler: the /api/v1 endpoints, the API docs and
// the embedded web UI, registered on an Echo instance (which implements
// http.Handler, so tests and the net/http server can use it directly).
//
// UI authentication is enforced unless auth_disable is set, which runs the
// API open. Otherwise at least one login backend (local, LDAP or OAuth2)
// must be enabled in the configuration; the process is fatal at startup
// without one. With authentication on, every /api/* request needs a valid
// session or user token, except the login endpoints, GET /api/v1/health
// (liveness), the docs and GET /api/v1/openapi.json.
func (s *Server) Routes() *echo.Echo {
	s.initAuth()

	e := echo.New()
	e.HTTPErrorHandler = apiErrorHandler
	e.Use(s.authMiddleware)

	s.registerAPIRoutes(e)

	// Machine-readable API description and Swagger UI. Both are public: the
	// spec describes the routes but exposes no project data itself.
	s.registerDocsRoutes(e)

	// The UI owns every path not claimed by an API route.
	e.Any("/*", echo.WrapHandler(spaHandler(uiFS)))
	s.e = e
	return e
}

// registerDocsRoutes serves the swag-generated OpenAPI 3.1 document and the
// embedded Swagger UI. Both are public: the spec describes the routes but
// exposes no project data itself.
func (s *Server) registerDocsRoutes(e *echo.Echo) {
	e.GET(apiPrefix+"/openapi.json", func(c *echo.Context) error {
		doc, err := swag.ReadDoc()
		if err != nil {
			return c.JSON(http.StatusInternalServerError, apiError{
				Type:   problemType("internal"),
				Title:  "Internal server error",
				Status: http.StatusInternalServerError,
				Detail: err.Error(),
			})
		}
		return c.Blob(http.StatusOK, "application/json", []byte(doc))
	})

	ui := echoSwagger.EchoWrapHandlerV3(echoSwagger.URL(apiPrefix + "/openapi.json"))
	// echo-swagger expects /api/docs/index.html; /api/docs is the documented
	// short form, so serve the same handler with a rewritten RequestURI.
	e.GET("/api/docs", func(c *echo.Context) error {
		r := c.Request()
		saved := r.RequestURI
		r.RequestURI = "/api/docs/index.html"
		defer func() { r.RequestURI = saved }()
		return ui(c)
	})
	e.GET("/api/docs/*", ui)
}

// ListenAndServe runs the HTTP server until ctx is canceled, then gracefully
// shuts it down. When TLS is enabled in the configuration it serves HTTPS
// instead of HTTP; an unreadable or malformed certificate or key then fails
// the ListenAndServeTLS call, and the process exits on the returned error.
func (s *Server) ListenAndServe(ctx context.Context) error {
	srv := &http.Server{
		Addr:              s.cfg.ListenAddr,
		Handler:           s.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	// The goroutine wakes when ctx is done, at which point ctx can no longer
	// be used, so the shutdown derives its own deadline from Background.
	go func() { //nolint:gosec // G118: ctx is canceled by the time the shutdown runs
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	var err error
	if s.cfg.TLS.Enabled {
		err := srv.ListenAndServeTLS(s.cfg.TLS.CertFile, s.cfg.TLS.KeyFile) //nolint:gosec // G118: TLS enabled by configuration
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
	} else {
		err := srv.ListenAndServe()
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
	}
	return err
}

// uiFS is the built web UI, embedded in the binary at compile time
// (see package ui), rooted at ui/dist.
var uiFS = func() fs.FS {
	ui, err := fs.Sub(ui.FS, "dist")
	if err != nil {
		// dist is embedded at compile time and always present.
		panic(err)
	}
	return ui
}()

// spaHandler serves static files from fsys, falling back to index.html
// so client-side routing works.
func spaHandler(fsys fs.FS) http.Handler {
	files := http.FileServer(http.FS(fsys))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := path.Clean(strings.TrimPrefix(r.URL.Path, "/"))
		if name == "" {
			name = "."
		}
		if f, err := fsys.Open(name); err == nil {
			defer f.Close() //nolint:errcheck // best-effort close of the probe file
			if st, err := f.Stat(); err == nil && !st.IsDir() {
				files.ServeHTTP(w, r)
				return
			}
		}
		http.ServeFileFS(w, r, fsys, "index.html")
	})
}
