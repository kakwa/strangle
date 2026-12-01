package api

import (
	"errors"
	"net/http"

	"github.com/kakwa/strangle/model"
	"github.com/labstack/echo/v5"
	"golang.org/x/crypto/ssh"
)

type sshKeyCreateRequest struct {
	Name       string `json:"name"`
	PrivateKey string `json:"private_key"`
	Passphrase string `json:"passphrase,omitempty"`
}

type sshKeyInfo struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

// sshKeyFingerprint parses stored key material and returns the SHA256
// fingerprint of its public key. Material that fails to parse (e.g. added
// before validation existed) gets an empty fingerprint.
func sshKeyFingerprint(priv, passphrase string) string {
	var signer ssh.Signer
	var err error
	if passphrase != "" {
		signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(priv), []byte(passphrase))
	} else {
		signer, err = ssh.ParsePrivateKey([]byte(priv))
	}
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(signer.PublicKey())
}

// ListSSHKeys godoc
//
// @ID      get_orgs_org_collections_collection_ssh_keys
// @Summary List the SSH private keys stored for a collection
// @Tags    ssh_keys
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Param   limit query int false "Maximum number of entries" default(50)
// @Param   cursor query string false "Opaque pagination cursor"
// @Success 200 {object} sshKeyListResponse "Stored keys (material is never returned)"
// @Failure 400 {object} apiError "invalid limit or cursor"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown collection"
// @Router  /api/v1/orgs/{org}/collections/{collection}/ssh-keys [get]
func (a *API) ListSSHKeys(c *echo.Context) error {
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
	keys, err := a.Store.ListSSHKeys(r.Context(), id)
	if err != nil {
		return apiStatus(http.StatusInternalServerError, err)
	}
	items := make([]sshKeyInfo, 0, len(keys))
	for _, k := range keys {
		items = append(items, sshKeyInfo{
			Name:        k.Name,
			Fingerprint: sshKeyFingerprint(k.PrivateKey, k.Passphrase),
		})
	}
	page, err := paginate(r, items, defaultListLimit,
		func(i sshKeyInfo) cursorKey { return stringKey(i.Name) })
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, sshKeyListResponse(page))
}

// CreateSSHKey godoc
//
// @ID      post_orgs_org_collections_collection_ssh_keys
// @Summary Store an SSH private key for a collection
// @Tags    ssh_keys
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Param   request body sshKeyCreateRequest true "key details"
// @Success 201 {object} sshKeyInfo "Created"
// @Failure 400 {object} apiError "invalid request or unparseable key"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown collection"
// @Failure 409 {object} apiError "key name already exists"
// @Router  /api/v1/orgs/{org}/collections/{collection}/ssh-keys [post]
func (a *API) CreateSSHKey(c *echo.Context) error {
	r := c.Request()
	if _, err := a.requireCollection(c); err != nil {
		return err
	}
	var req sshKeyCreateRequest
	if err := c.Bind(&req); err != nil {
		return apiStatus(http.StatusBadRequest, err)
	}
	if req.Name == "" || req.PrivateKey == "" {
		return apiStatus(http.StatusBadRequest, errors.New("name and private_key are required"))
	}
	// Reject material the workers could not use, so a bad key never sits in
	// the store turning every dial of the collection into a failure.
	fingerprint := sshKeyFingerprint(req.PrivateKey, req.Passphrase)
	if fingerprint == "" {
		return apiStatus(http.StatusBadRequest, errors.New("private_key is not a parseable SSH private key"))
	}
	id, err := a.Store.CollectionID(r.Context(), c.Param("org"), c.Param("collection"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	key := store.SSHKeyRecord{CollectionID: id, Name: req.Name, PrivateKey: req.PrivateKey, Passphrase: req.Passphrase}
	if err := a.Store.AddSSHKey(r.Context(), key); err != nil {
		if errors.Is(err, store.ErrSSHKeyExists) {
			return apiStatus(http.StatusConflict, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	if a.AuthLogger != nil {
		a.AuthLogger.Infow("SSH key stored",
			"org", c.Param("org"), "collection", c.Param("collection"), "key", req.Name)
	}
	return c.JSON(http.StatusCreated, sshKeyInfo{Name: req.Name, Fingerprint: fingerprint})
}

// DeleteSSHKey godoc
//
// @ID      delete_orgs_org_collections_collection_ssh_keys_name
// @Summary Remove a stored SSH private key from a collection
// @Tags    ssh_keys
// @Produce json
// @Security sessionCookie
// @Security userBearer
// @Param   org path string true "Organization name"
// @Param   collection path string true "Collection (target) name"
// @Param   name path string true "Key name"
// @Success 204 {string} string "Removed"
// @Failure 401 {object} apiError "not authenticated"
// @Failure 403 {object} apiError "access denied"
// @Failure 404 {object} apiError "unknown collection or key"
// @Router  /api/v1/orgs/{org}/collections/{collection}/ssh-keys/{name} [delete]
func (a *API) DeleteSSHKey(c *echo.Context) error {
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
	if err := a.Store.DeleteSSHKey(r.Context(), id, c.Param("name")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return apiStatus(http.StatusNotFound, err)
		}
		return apiStatus(http.StatusInternalServerError, err)
	}
	return c.NoContent(http.StatusNoContent)
}
