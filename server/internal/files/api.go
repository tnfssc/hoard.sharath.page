package files

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/auth"
)

// API serves the standalone file routes under /_hoard/api/v1.
type API struct{ svc *Service }

func NewAPI(svc *Service) *API { return &API{svc: svc} }

func (h *API) Routes() []api.Route {
	return []api.Route{
		{Pattern: "GET /files", Handler: h.list},
		{Pattern: "PUT /files/upload/{filename}", Handler: h.uploadRaw},
		{Pattern: "POST /files/uploads", Handler: h.chunkedInit},
		{Pattern: "PUT /files/uploads/{id}/chunks/{index}", Handler: h.chunkedPut},
		{Pattern: "POST /files/uploads/{id}/complete", Handler: h.chunkedComplete},
		{Pattern: "DELETE /files/uploads/{id}", Handler: h.chunkedAbort},
		{Pattern: "PATCH /files/{id}", Handler: h.updateExpiry},
		{Pattern: "DELETE /files/{id}", Handler: h.del},
		{Pattern: "PATCH /org/file-settings", Handler: h.setOrgDefaults},
	}
}

func mapErr(err error) error {
	var ue *UserError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ue):
		return api.Error(http.StatusBadRequest, ue.Code, ue.Msg)
	case errors.Is(err, ErrTooLarge):
		return api.Error(http.StatusRequestEntityTooLarge, "too_large", "File or chunk exceeds the server upload limit.")
	}
	return err
}

func writeUploadResponse(w http.ResponseWriter, r *http.Request, f *File, txid int64) {
	if r.URL.Query().Get("format") == "text" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, f.URL+"\n")
		return
	}
	api.WriteJSON(w, http.StatusCreated, map[string]any{"file": f, "txid": txid})
}

func (h *API) list(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireActiveOrg(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	list, err := h.svc.List(r.Context(), orgID)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"files": list})
	return nil
}

func (h *API) uploadRaw(w http.ResponseWriter, r *http.Request) error {
	p := api.PrincipalOf(r)
	orgID, err := auth.RequireActiveOrg(p)
	if err != nil {
		return err
	}
	maxSingle := h.svc.Config().MaxChunkBytes
	if r.ContentLength > maxSingle {
		return mapErr(ErrTooLarge)
	}
	f, txid, err := h.svc.Upload(r.Context(), orgID, p.UserID, r.PathValue("filename"),
		r.Header.Get("Content-Type"), r.URL.Query().Get("ttl"), http.MaxBytesReader(w, r.Body, maxSingle), maxSingle)
	if err != nil {
		return mapErr(err)
	}
	writeUploadResponse(w, r, f, txid)
	return nil
}

type chunkedInitBody struct {
	Filename    string `json:"filename"`
	Size        int64  `json:"size"`
	ContentType string `json:"contentType"`
	TTL         string `json:"ttl"`
}

func (h *API) chunkedInit(w http.ResponseWriter, r *http.Request) error {
	p := api.PrincipalOf(r)
	orgID, err := auth.RequireActiveOrg(p)
	if err != nil {
		return err
	}
	var b chunkedInitBody
	if err := api.Decode(r, &b); err != nil {
		return err
	}
	sess, err := h.svc.InitChunked(r.Context(), orgID, p.UserID, b.Filename, b.ContentType, b.TTL, b.Size)
	if err != nil {
		return mapErr(err)
	}
	api.WriteJSON(w, http.StatusCreated, map[string]any{
		"uploadId":  sess.UploadID,
		"chunkSize": sess.ChunkSize,
		"expiresAt": sess.ExpiresAt,
	})
	return nil
}

func (h *API) chunkedPut(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireActiveOrg(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	idx, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || idx < 0 {
		return api.Error(http.StatusBadRequest, "invalid", "Chunk index must be a non-negative integer.")
	}
	maxChunk := h.svc.Config().MaxChunkBytes
	if r.ContentLength > maxChunk {
		return mapErr(ErrTooLarge)
	}
	n, err := h.svc.PutChunk(r.Context(), orgID, r.PathValue("id"), idx, http.MaxBytesReader(w, r.Body, maxChunk))
	if err != nil {
		return mapErr(err)
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"index": idx, "bytes": n})
	return nil
}

type chunkedCompleteBody struct {
	Chunks int `json:"chunks"`
}

func (h *API) chunkedComplete(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireActiveOrg(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	var b chunkedCompleteBody
	if err := api.Decode(r, &b); err != nil {
		return err
	}
	f, txid, err := h.svc.CompleteChunked(r.Context(), orgID, r.PathValue("id"), b.Chunks)
	if err != nil {
		return mapErr(err)
	}
	writeUploadResponse(w, r, f, txid)
	return nil
}

func (h *API) chunkedAbort(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireActiveOrg(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	if err := h.svc.AbortChunked(r.Context(), orgID, r.PathValue("id")); err != nil {
		return mapErr(err)
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
	return nil
}

type updateFileBody struct {
	TTL string `json:"ttl"`
}

func (h *API) updateExpiry(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireActiveOrg(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	var b updateFileBody
	if err := api.Decode(r, &b); err != nil {
		return err
	}
	if b.TTL == "" {
		return api.Error(http.StatusBadRequest, "invalid", "Send ttl to update expiry.")
	}
	f, txid, err := h.svc.UpdateExpiry(r.Context(), orgID, r.PathValue("id"), b.TTL)
	if err != nil {
		return mapErr(err)
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"file": f, "txid": txid})
	return nil
}

func (h *API) del(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireActiveOrg(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	txid, err := h.svc.Delete(r.Context(), orgID, r.PathValue("id"))
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"txid": txid})
	return nil
}

type orgFileSettingsBody struct {
	DefaultTTL string `json:"defaultFileTtl"`
}

func (h *API) setOrgDefaults(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireOrgAdmin(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	var b orgFileSettingsBody
	if err := api.Decode(r, &b); err != nil {
		return err
	}
	spec, txid, err := h.svc.SetOrgDefaultTTL(r.Context(), orgID, b.DefaultTTL)
	if err != nil {
		return mapErr(err)
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"defaultFileTtl": spec, "txid": txid})
	return nil
}
