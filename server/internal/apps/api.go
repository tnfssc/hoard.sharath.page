package apps

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/auth"
)

// API serves the app routes of the core API. Tenant always comes from the
// caller's session or API key; app ids in URLs are looked up inside it.
type API struct {
	svc *Service
	// URLFor builds the public URL of an app from its label.
	URLFor func(label string) string
}

func NewAPI(svc *Service, urlFor func(string) string) *API { return &API{svc: svc, URLFor: urlFor} }

// Routes lists the routes to mount on the core API.
func (h *API) Routes() []api.Route {
	return []api.Route{
		{Pattern: "GET /apps", Handler: h.list},
		{Pattern: "POST /apps", Handler: h.create},
		{Pattern: "GET /apps/{id}", Handler: h.get},
		{Pattern: "PATCH /apps/{id}", Handler: h.update},
		{Pattern: "DELETE /apps/{id}", Handler: h.del},
		{Pattern: "GET /apps/{id}/deployments", Handler: h.deployments},
		{Pattern: "POST /apps/{id}/deployments", Handler: h.deploy},
		{Pattern: "POST /apps/{id}/rollback", Handler: h.rollback},
		{Pattern: "GET /apps/{id}/files", Handler: h.files},
		{Pattern: "PUT /apps/{id}/files/{path...}", Handler: h.putFile},
		{Pattern: "DELETE /apps/{id}/files/{path...}", Handler: h.deleteFile},
		{Pattern: "PUT /apps/{id}/access", Handler: h.setAccess},
	}
}

func (h *API) view(a *App) *App {
	if a != nil && h.URLFor != nil {
		a.URL = h.URLFor(a.Label)
	}
	return a
}

// mapErr turns data-plane errors into API errors; others pass through to the
// core API's mapping (not found, quota, auth).
func mapErr(err error) error {
	var ue *UserError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ue):
		return api.Error(http.StatusBadRequest, ue.Code, ue.Msg)
	case errors.Is(err, ErrTooLarge):
		return api.Error(http.StatusRequestEntityTooLarge, "too_large",
			"Upload too large: bundles and files are limited to 100 MB, extracted apps to 256 MB.")
	case errors.Is(err, ErrBundle):
		return api.Error(http.StatusBadRequest, "invalid_bundle", err.Error())
	}
	return err
}

func (h *API) list(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireActiveOrg(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	apps, err := h.svc.List(r.Context(), orgID)
	if err != nil {
		return err
	}
	for _, a := range apps {
		h.view(a)
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"apps": apps})
	return nil
}

type createBody struct {
	Label string `json:"label"`
	Name  string `json:"name"`
}

func (h *API) create(w http.ResponseWriter, r *http.Request) error {
	p := api.PrincipalOf(r)
	orgID, err := auth.RequireActiveOrg(p)
	if err != nil {
		return err
	}
	var b createBody
	if r.ContentLength != 0 {
		if err := api.Decode(r, &b); err != nil {
			return err
		}
	}
	b.Label = strings.TrimSpace(strings.ToLower(b.Label))
	b.Name = strings.TrimSpace(b.Name)
	if len(b.Name) > 100 {
		return api.Error(http.StatusBadRequest, "invalid", "Name must be at most 100 characters.")
	}
	a, txid, err := h.svc.Create(r.Context(), orgID, p.UserID, b.Label, b.Name)
	if err != nil {
		var ue *UserError
		if errors.As(err, &ue) && ue.Code == "label_taken" {
			return api.Error(http.StatusConflict, ue.Code, ue.Msg)
		}
		return mapErr(err)
	}
	api.WriteJSON(w, http.StatusCreated, map[string]any{"app": h.view(a), "txid": txid})
	return nil
}

func (h *API) get(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireActiveOrg(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	a, err := h.svc.Get(r.Context(), orgID, r.PathValue("id"))
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"app": h.view(a)})
	return nil
}

type updateBody struct {
	Name string `json:"name"`
}

func (h *API) update(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireActiveOrg(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	var b updateBody
	if err := api.Decode(r, &b); err != nil {
		return err
	}
	b.Name = strings.TrimSpace(b.Name)
	if b.Name == "" || len(b.Name) > 100 {
		return api.Error(http.StatusBadRequest, "invalid", "Enter a name (up to 100 characters).")
	}
	txid, err := h.svc.Rename(r.Context(), orgID, r.PathValue("id"), b.Name)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"txid": txid})
	return nil
}

func (h *API) del(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireOrgAdmin(api.PrincipalOf(r))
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

func (h *API) deployments(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireActiveOrg(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	ds, err := h.svc.Deployments(r.Context(), orgID, r.PathValue("id"))
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"deployments": ds})
	return nil
}

func tooLarge(r *http.Request) error {
	if r.ContentLength > MaxUploadBytes {
		return mapErr(ErrTooLarge)
	}
	return nil
}

func (h *API) writeResult(w http.ResponseWriter, status int, res *DeployResult) {
	h.view(res.App)
	api.WriteJSON(w, status, res)
}

func (h *API) deploy(w http.ResponseWriter, r *http.Request) error {
	p := api.PrincipalOf(r)
	orgID, err := auth.RequireActiveOrg(p)
	if err != nil {
		return err
	}
	if err := tooLarge(r); err != nil {
		return err
	}
	body := http.MaxBytesReader(w, r.Body, MaxUploadBytes)
	res, err := h.svc.DeployBundle(r.Context(), orgID, p.UserID, r.PathValue("id"), body)
	if err != nil {
		return mapErr(err)
	}
	h.writeResult(w, http.StatusCreated, res)
	return nil
}

type rollbackBody struct {
	DeploymentID string `json:"deploymentId"`
}

func (h *API) rollback(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireActiveOrg(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	var b rollbackBody
	if r.ContentLength != 0 {
		if err := api.Decode(r, &b); err != nil {
			return err
		}
	}
	res, err := h.svc.Rollback(r.Context(), orgID, r.PathValue("id"), b.DeploymentID)
	if err != nil {
		return mapErr(err)
	}
	h.writeResult(w, http.StatusOK, res)
	return nil
}

func (h *API) files(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireActiveOrg(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	files, err := h.svc.ActiveFiles(r.Context(), orgID, r.PathValue("id"))
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"files": files})
	return nil
}

func (h *API) putFile(w http.ResponseWriter, r *http.Request) error {
	p := api.PrincipalOf(r)
	orgID, err := auth.RequireActiveOrg(p)
	if err != nil {
		return err
	}
	if err := tooLarge(r); err != nil {
		return err
	}
	body := http.MaxBytesReader(w, r.Body, MaxUploadBytes)
	res, err := h.svc.PutFile(r.Context(), orgID, p.UserID, r.PathValue("id"), r.PathValue("path"), body)
	if err != nil {
		return mapErr(err)
	}
	h.writeResult(w, http.StatusOK, res)
	return nil
}

func (h *API) deleteFile(w http.ResponseWriter, r *http.Request) error {
	p := api.PrincipalOf(r)
	orgID, err := auth.RequireActiveOrg(p)
	if err != nil {
		return err
	}
	res, err := h.svc.DeleteFile(r.Context(), orgID, p.UserID, r.PathValue("id"), r.PathValue("path"))
	if err != nil {
		return mapErr(err)
	}
	h.writeResult(w, http.StatusOK, res)
	return nil
}

// setAccess stores an access policy: a JSON object with a string "mode"
// ("public" today; the access gateway defines the rest).
func (h *API) setAccess(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireOrgAdmin(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	var policy map[string]json.RawMessage
	if err := api.Decode(r, &policy); err != nil {
		return err
	}
	var mode string
	if err := json.Unmarshal(policy["mode"], &mode); err != nil || mode == "" {
		return api.Error(http.StatusBadRequest, "invalid_policy", `Access policy needs a string "mode", e.g. {"mode":"public"}.`)
	}
	raw, _ := json.Marshal(policy)
	txid, err := h.svc.SetAccessPolicy(r.Context(), orgID, r.PathValue("id"), raw)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"accessPolicy": json.RawMessage(raw), "txid": txid})
	return nil
}
