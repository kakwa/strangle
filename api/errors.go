package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/kakwa/strangle/model"
	"github.com/labstack/echo/v5"
	"github.com/moogar0880/problems"
)

// defaultProblemDocsBase is the documentation base of the API's problem types
// when the server configuration does not set problem_docs_url.
const defaultProblemDocsBase = "https://github.com/kakwa/strangle/blob/main/docs/010-problems.md"

// problemDocsBase is the documentation base of the API's problem types: each
// problem carries a type URL pointing at the section of
// docs/010-problems.md that describes the condition, so a client can
// de-reference the type of any error it receives. New sets it from the
// configured problem_docs_url (falling back to the default), so a Server
// built from a raw ServerConfig literal that skipped config validation still
// gets a working base.
var problemDocsBase = defaultProblemDocsBase

func problemType(anchor string) string { return problemDocsBase + "#" + anchor }

// Every error the API answers with is an RFC 9457 problem document. The
// factories below return a fresh problem for each call: problems.Problem is
// mutable, so a shared package-level instance would be clobbered by the next
// request. The type identifies the condition (stable, machine-readable,
// documented at its type URL); the detail describes this occurrence.

// errInvalidRequest is the generic 400: a request that is malformed or fails
// validation. Used for JSON bind failures and field-level validation errors
// that no more specific condition covers.
func errInvalidRequest(detail string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusBadRequest, detail).
		WithType(problemType("invalid-request")).
		WithTitle("Invalid request")
}

// errInvalidLimitOrCursor reports a malformed `limit` or `cursor` query
// parameter on a list endpoint.
func errInvalidLimitOrCursor(detail string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusBadRequest, detail).
		WithType(problemType("invalid-limit-or-cursor")).
		WithTitle("Invalid limit or cursor")
}

// errInvalidRunID reports a {run} path parameter that is not a positive
// integer.
func errInvalidRunID(runID string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusBadRequest, fmt.Sprintf("invalid run ID %q", runID)).
		WithType(problemType("invalid-run-id")).
		WithTitle("Invalid run ID")
}

// errInvalidJSONPatch reports a JSON Patch body that is malformed, touches an
// unsupported path or operation, or carries an unknown status.
func errInvalidJSONPatch(detail string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusBadRequest, detail).
		WithType(problemType("invalid-json-patch")).
		WithTitle("Invalid JSON Patch")
}

// errSSHApprovalDisabled reports that host key approval is requested while
// SSH is not configured.
func errSSHApprovalDisabled() *problems.Problem {
	return problems.NewDetailedProblem(http.StatusBadRequest,
		"SSH host key approval is not enabled").
		WithType(problemType("ssh-approval-disabled")).
		WithTitle("SSH host key approval is disabled")
}

// errInvalidSecretName reports a secret name that is missing or does not match
// the allowed character set.
func errInvalidSecretName(detail string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusBadRequest, detail).
		WithType(problemType("invalid-secret-name")).
		WithTitle("Invalid secret name")
}

// errReservedSecretName reports use of a companion name, which is reserved for
// the store's internals.
func errReservedSecretName(name string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusBadRequest,
		fmt.Sprintf("secret %q: %s", name, store.ErrReservedSecretName.Error())).
		WithType(problemType("reserved-secret-name")).
		WithTitle("Reserved secret name")
}

// errUnknownSecretType reports a secret type other than "internal" or "vault".
func errUnknownSecretType(typ string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusBadRequest,
		fmt.Sprintf("unknown secret type %q (use %q or %q)", typ, store.SecretTypeInternal, store.SecretTypeVault)).
		WithType(problemType("unknown-secret-type")).
		WithTitle("Unknown secret type")
}

// errInvalidVaultSecret reports a vault-type secret request that violates the
// rules of that type: no stored value, no version management, a valid KV path
// only.
func errInvalidVaultSecret(detail string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusBadRequest, detail).
		WithType(problemType("invalid-vault-secret")).
		WithTitle("Invalid vault secret")
}

// errVaultSecretExternallyManaged reports an attempt to change the value of a
// vault-type secret, whose value lives in Vault and is managed there.
func errVaultSecretExternallyManaged() *problems.Problem {
	return problems.NewDetailedProblem(http.StatusBadRequest,
		store.ErrVaultSecretManagedExternally.Error()).
		WithType(problemType("vault-secret-externally-managed")).
		WithTitle("Vault secret is managed in Vault")
}

// errNoRotationSetting reports a generation-based rotation requested for a
// secret that has no rotation setting.
func errNoRotationSetting(name string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusBadRequest,
		fmt.Sprintf("secret %q: %s", name, store.ErrNoRotationSetting.Error())).
		WithType(problemType("no-rotation-setting")).
		WithTitle("Secret has no rotation setting")
}

// errInvalidSSHKey reports SSH private key material that cannot be parsed.
func errInvalidSSHKey() *problems.Problem {
	return problems.NewDetailedProblem(http.StatusBadRequest,
		"private_key is not a parseable SSH private key").
		WithType(problemType("invalid-ssh-key")).
		WithTitle("Unparseable SSH private key")
}

// errNotAuthenticated reports a request to an authenticated route that carries
// no usable session, user token or (on the hook route) machine token.
func errNotAuthenticated() *problems.Problem {
	return problems.NewDetailedProblem(http.StatusUnauthorized, "not authenticated").
		WithType(problemType("not-authenticated")).
		WithTitle("Not authenticated")
}

// errInvalidCredentials reports a login attempt with unknown or wrong
// credentials. Deliberately identical for unknown user and wrong password:
// the API must not allow account enumeration.
func errInvalidCredentials() *problems.Problem {
	return problems.NewDetailedProblem(http.StatusUnauthorized, "invalid username or password").
		WithType(problemType("invalid-credentials")).
		WithTitle("Invalid credentials")
}

// errAuthenticationDisabled reports a login attempt while authentication is
// turned off with auth_disable.
func errAuthenticationDisabled() *problems.Problem {
	return problems.NewDetailedProblem(http.StatusUnauthorized,
		"authentication is disabled by auth_disable").
		WithType(problemType("authentication-disabled")).
		WithTitle("Authentication is disabled")
}

// errLocalLoginDisabled reports a local login attempt while the local backend
// is not enabled.
func errLocalLoginDisabled() *problems.Problem {
	return problems.NewDetailedProblem(http.StatusUnauthorized,
		"local login is not enabled: set auth.local.enabled to true and create the first account with strangle-server user add <name> --password <pw>").
		WithType(problemType("local-login-disabled")).
		WithTitle("Local login is disabled")
}

// errLDAPNotConfigured reports a login attempt on the LDAP backend without a
// configured LDAP client.
func errLDAPNotConfigured() *problems.Problem {
	return problems.NewDetailedProblem(http.StatusUnauthorized, "LDAP login is not configured").
		WithType(problemType("ldap-not-configured")).
		WithTitle("LDAP login is not configured")
}

// errOAuth2NotConfigured reports a login attempt on the OAuth2/OIDC backend
// without a configured client.
func errOAuth2NotConfigured() *problems.Problem {
	return problems.NewDetailedProblem(http.StatusUnauthorized, "OAuth2 login is not configured").
		WithType(problemType("oauth2-not-configured")).
		WithTitle("OAuth2 login is not configured")
}

// errInsufficientRole reports a request whose identity does not carry the role
// the route requires.
func errInsufficientRole(required string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusForbidden,
		fmt.Sprintf("insufficient role: this action requires the %s role", required)).
		WithType(problemType("insufficient-role")).
		WithTitle("Insufficient role")
}

// errUnknownProject reports a request for a project that is not configured
// (or has no database row yet).
func errUnknownProject(name string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusNotFound, fmt.Sprintf("unknown project %q", name)).
		WithType(problemType("unknown-project")).
		WithTitle("Unknown project")
}

// errUnknownPlaybook reports a request for a playbook that is not configured
// for its project.
func errUnknownPlaybook(playbook, project string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusNotFound,
		fmt.Sprintf("unknown playbook %q for project %q", playbook, project)).
		WithType(problemType("unknown-playbook")).
		WithTitle("Unknown playbook")
}

// errUnknownSecret reports a request for a secret that does not exist in its
// project.
func errUnknownSecret(name string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusNotFound, fmt.Sprintf("unknown secret %q", name)).
		WithType(problemType("unknown-secret")).
		WithTitle("Unknown secret")
}

// errUnknownToken reports a request for a personal access token that does not
// exist for its owner.
func errUnknownToken(name string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusNotFound, fmt.Sprintf("unknown token %q", name)).
		WithType(problemType("unknown-token")).
		WithTitle("Unknown token")
}

// errUnknownRun reports a request for a run that does not exist or does not
// belong to the project, playbook or host named in the URL.
func errUnknownRun(detail string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusNotFound, detail).
		WithType(problemType("unknown-run")).
		WithTitle("Unknown run")
}

// errUnknownSSHKey reports a request for a stored SSH key that does not exist
// for its project.
func errUnknownSSHKey(name string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusNotFound, fmt.Sprintf("unknown SSH key %q", name)).
		WithType(problemType("unknown-ssh-key")).
		WithTitle("Unknown SSH key")
}

// errNoFileConfigured reports a playbook file request for a kind the playbook
// has no configured path for, or for a configured path that is missing on
// disk.
func errNoFileConfigured(detail string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusNotFound, detail).
		WithType(problemType("no-file-configured")).
		WithTitle("No file configured")
}

// errNoGitSyncConfigured reports the project hook while the server has no
// git syncer configured, so no project can be synchronized.
func errNoGitSyncConfigured() *problems.Problem {
	return problems.NewDetailedProblem(http.StatusNotFound,
		"no git-backed project is configured").
		WithType(problemType("no-git-sync-configured")).
		WithTitle("No git sync configured")
}

// errNoPendingHostKey reports a host key decision for a host that has no
// pending key awaiting a decision.
func errNoPendingHostKey(host string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusNotFound,
		fmt.Sprintf("no pending host key for host %q", host)).
		WithType(problemType("no-pending-host-key")).
		WithTitle("No pending host key")
}

// errConflict reports a request that would create a resource that already
// exists or a decision that contradicts the stored state.
func errConflict(detail string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusConflict, detail).
		WithType(problemType("conflict")).
		WithTitle("Conflict")
}

// errFileTooLarge reports a playbook or inventory file that exceeds the size
// limit the API serves.
func errFileTooLarge(detail string) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusRequestEntityTooLarge, detail).
		WithType(problemType("file-too-large")).
		WithTitle("File too large")
}

// errBadGateway reports a failure of an upstream dependency: the git sync of
// the project hook.
func errBadGateway(err error) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusBadGateway, err.Error()).
		WithType(problemType("bad-gateway")).
		WithTitle("Bad gateway")
}

// errTokenStorageNotConfigured reports a request to the personal access token
// endpoints while no token storage is configured.
func errTokenStorageNotConfigured() *problems.Problem {
	return problems.NewDetailedProblem(http.StatusServiceUnavailable, "token storage is not configured").
		WithType(problemType("token-storage-not-configured")).
		WithTitle("Token storage is not configured")
}

// errRunHistoryStoreUnavailable reports a request to a run-history endpoint
// while no store is configured.
func errRunHistoryStoreUnavailable() *problems.Problem {
	return problems.NewDetailedProblem(http.StatusServiceUnavailable, "run history store is unavailable").
		WithType(problemType("run-history-store-unavailable")).
		WithTitle("Run history store is unavailable")
}

// errRunTriggeringUnavailable reports a run trigger while no queue is
// configured.
func errRunTriggeringUnavailable() *problems.Problem {
	return problems.NewDetailedProblem(http.StatusServiceUnavailable, "run triggering is unavailable").
		WithType(problemType("run-triggering-unavailable")).
		WithTitle("Run triggering is unavailable")
}

// errInternal is the 500 pass-through for an unexpected error from the store,
// the queue or any other dependency. The raw message is kept in the detail to
// aid debugging, the same as before the problems migration.
func errInternal(err error) *problems.Problem {
	return problems.NewDetailedProblem(http.StatusInternalServerError, err.Error()).
		WithType(problemType("internal")).
		WithTitle("Internal server error")
}

// apiError mirrors the JSON shape of the problem documents the API answers
// errors with, for the OpenAPI description. The runtime body is a
// problems.Problem serialized by the server's error handler; this model keeps
// the generated spec readable without importing the library's type.
type apiError struct {
	Type     string `json:"type" example:"https://github.com/kakwa/strangle/blob/main/docs/010-problems.md#unknown-project"`
	Title    string `json:"title" example:"Unknown project"`
	Status   int    `json:"status" example:"404"`
	Detail   string `json:"detail" example:"unknown project \"acme\""`
	Instance string `json:"instance,omitempty"`
}

// apiErrorHandler writes the problem document for a problems.Problem (or an
// Echo HTTPError), with a 500 fallback for anything else. The fallback leaks
// the raw error in the detail, the same as before the problems migration.
func apiErrorHandler(c *echo.Context, err error) {
	p := new(problems.Problem)
	if errors.As(err, &p) {
		p.Instance = c.Request().URL.String()
		_ = c.JSON(p.Status, p)
		c.Response().Header().Set("Content-Type", problems.ProblemMediaType)
		return
	}
	var he *echo.HTTPError
	if errors.As(err, &he) {
		_ = c.JSON(he.Code, apiError{
			Type:   problems.DefaultURL,
			Title:  http.StatusText(he.Code),
			Status: he.Code,
			Detail: err.Error(),
		})
		c.Response().Header().Set("Content-Type", problems.ProblemMediaType)
		return
	}
	_ = c.JSON(http.StatusInternalServerError, apiError{
		Type:   problemType("internal"),
		Title:  "Internal server error",
		Status: http.StatusInternalServerError,
		Detail: err.Error(),
	})
	c.Response().Header().Set("Content-Type", problems.ProblemMediaType)
}
