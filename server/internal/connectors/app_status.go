package connectors

import (
	"errors"
	"net/http"
	"sort"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/store"
)

// Problem is an error code and a message to show.
type Problem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// BindingStatus is one hoard.json binding of an app's active deployment and
// whether a call through it would reach the upstream right now.
type BindingStatus struct {
	Name       string   `json:"name"`
	Connection string   `json:"connection"`
	Allow      []string `json:"allow"`
	ReadOnly   bool     `json:"readOnly"`
	// As is the Composio identity ("app" or "viewer"); empty otherwise.
	As string `json:"as,omitempty"`
	OK bool   `json:"ok"`
	// ConnectionID is set when the caller may see the resolved connection
	// (org connections, their own, or any for org admins).
	ConnectionID string   `json:"connectionId,omitempty"`
	Status       string   `json:"status,omitempty"`
	Error        *Problem `json:"error,omitempty"`
}

// AppConnectors is GET /apps/{id}/connectors.
type AppConnectors struct {
	DeploymentID *string `json:"deploymentId"`
	DeployerID   string  `json:"deployerId,omitempty"`
	PublicData   bool    `json:"publicData"`
	// Error is an app-wide problem that fails every call (a public app whose
	// deployment lacks publicData).
	Error    *Problem        `json:"error,omitempty"`
	Bindings []BindingStatus `json:"bindings"`
}

// appConnectors reports the active deployment's bindings, resolved with the
// same rules as a runtime call (ownership, departed deployer, status) minus
// the call itself. Any member may read it; no secret is involved.
func (s *Service) appConnectors(w http.ResponseWriter, r *http.Request) error {
	p := api.PrincipalOf(r)
	orgID, err := auth.RequireActiveOrg(p)
	if err != nil {
		return err
	}
	ctx := r.Context()
	app, err := s.opts.App(ctx, orgID, r.PathValue("id"))
	if err != nil {
		return err
	}
	out := AppConnectors{DeploymentID: app.ActiveDeploymentID, Bindings: []BindingStatus{}}
	if app.ActiveDeploymentID == nil {
		api.WriteJSON(w, http.StatusOK, out)
		return nil
	}
	d, err := loadDeploymentBindings(ctx, s.st.DB(), *app.ActiveDeploymentID)
	if errors.Is(err, store.ErrNotFound) {
		api.WriteJSON(w, http.StatusOK, out)
		return nil
	}
	if err != nil {
		return err
	}
	out.DeployerID, out.PublicData = d.DeployerID, d.Manifest.PublicData
	if IsPublic(app.AccessPolicy) && !d.Manifest.PublicData {
		out.Error = &Problem{"public_data_not_acknowledged", `This app is public and its deployment lacks "publicData": true, so every connector call fails. Protect the app with an access policy, or acknowledge it in hoard.json and redeploy.`}
	}
	admin := p.Role == auth.RoleAdmin
	for name, b := range d.Manifest.Connectors {
		st := BindingStatus{Name: name, Connection: b.Connection, Allow: b.Allow, ReadOnly: b.ReadOnly, As: b.As}
		if st.Allow == nil {
			st.Allow = []string{}
		}
		c, err := s.resolve(ctx, d, b)
		var ce *callError
		switch {
		case errors.As(err, &ce):
			st.Error = &Problem{ce.code, ce.msg}
		case err != nil:
			return err
		default:
			st.OK, st.Status = out.Error == nil, c.Status
			if c.OwnerID == "" || c.OwnerID == p.UserID || admin {
				st.ConnectionID = c.ID
			}
		}
		out.Bindings = append(out.Bindings, st)
	}
	sort.Slice(out.Bindings, func(i, j int) bool { return out.Bindings[i].Name < out.Bindings[j].Name })
	api.WriteJSON(w, http.StatusOK, out)
	return nil
}
