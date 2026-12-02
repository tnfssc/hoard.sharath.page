package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/mail"
	"hoard.sharath.page/server/internal/quota"
	"hoard.sharath.page/server/internal/slug"
	"hoard.sharath.page/server/internal/store"
)

// Mutations return {"txid": n}: the change-log position the sync feed will
// reach once this write is visible to subscribers.

func (s *Server) listMyOrgs(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := auth.RequireUser(p); err != nil {
		return err
	}
	orgs, err := store.OrgsForUser(r.Context(), s.st.DB(), p.UserID)
	if err != nil {
		return err
	}
	return okNil(w, map[string]any{"orgs": orgs})
}

type createOrgBody struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

func (s *Server) createOrg(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := auth.RequireUser(p); err != nil {
		return err
	}
	if p.Via != auth.ViaSession {
		return errForbidden("Create organizations from the console.")
	}
	var b createOrgBody
	if err := decode(r, &b); err != nil {
		return err
	}
	b.Name = strings.TrimSpace(b.Name)
	if !validName(b.Name) {
		return errInvalid("Enter an organization name (up to 100 characters).")
	}
	if b.Slug == "" {
		b.Slug = slug.FromName(b.Name)
	}
	if err := slug.Validate(b.Slug); err != nil {
		return &apiError{http.StatusBadRequest, "invalid_slug", "Slug: " + err.Error() + "."}
	}
	// With nested hosts the slug is a DNS label under APPS_DOMAIN (apps at
	// <label>.<slug>.<APPS_DOMAIN>); it must not own the control host.
	if s.cfg.ReservedOrg(b.Slug) {
		return &apiError{http.StatusBadRequest, "invalid_slug", "Slug: " + slug.ErrReserved.Error() + "."}
	}
	ctx := r.Context()
	now := s.now().UnixMilli()
	org := &store.Org{ID: auth.NewID("org"), Slug: b.Slug, Name: b.Name}
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		if err := store.CreateOrg(ctx, tx, org, p.UserID, auth.NewID("mem"), now); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return &apiError{http.StatusConflict, "slug_taken", "That slug is taken. Pick another."}
			}
			return err
		}
		return store.SetActiveOrg(ctx, tx, p.SessionID, org.ID)
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, map[string]any{"org": store.Membership{Org: *org, Role: auth.RoleAdmin}, "txid": txid})
	return nil
}

func (s *Server) getOrg(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	orgID, err := auth.RequireActiveOrg(p)
	if err != nil {
		return err
	}
	org, err := store.OrgByID(r.Context(), s.st.DB(), orgID)
	if err != nil {
		return err
	}
	return okNil(w, map[string]any{"org": store.Membership{Org: *org, Role: p.Role}})
}

type renameOrgBody struct {
	Name string `json:"name"`
}

func (s *Server) renameOrg(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireOrgAdmin(principal(r))
	if err != nil {
		return err
	}
	var b renameOrgBody
	if err := decode(r, &b); err != nil {
		return err
	}
	b.Name = strings.TrimSpace(b.Name)
	if !validName(b.Name) {
		return errInvalid("Enter an organization name (up to 100 characters).")
	}
	ctx := r.Context()
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		return store.RenameOrg(ctx, tx, orgID, b.Name, s.now().UnixMilli())
	})
	if err != nil {
		return err
	}
	return okNil(w, map[string]any{"txid": txid})
}

func (s *Server) listMembers(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireActiveOrg(principal(r))
	if err != nil {
		return err
	}
	members, err := store.ListMembers(r.Context(), s.st.DB(), orgID)
	if err != nil {
		return err
	}
	return okNil(w, map[string]any{"members": members})
}

type roleBody struct {
	Role string `json:"role"`
}

var errLastAdmin = &apiError{http.StatusConflict, "last_admin", "An organization needs at least one admin. Promote someone else first."}

func (s *Server) setMemberRole(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireOrgAdmin(principal(r))
	if err != nil {
		return err
	}
	var b roleBody
	if err := decode(r, &b); err != nil {
		return err
	}
	role, valid := auth.NormalizeRole(b.Role)
	if !valid {
		return errInvalid("Role must be admin or member.")
	}
	userID := r.PathValue("userId")
	ctx := r.Context()
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		current, err := store.MemberRole(ctx, tx, orgID, userID)
		if err != nil {
			return err
		}
		if current == auth.RoleAdmin && role != auth.RoleAdmin {
			if n, err := store.CountAdmins(ctx, tx, orgID); err != nil {
				return err
			} else if n <= 1 {
				return errLastAdmin
			}
		}
		return store.SetMemberRole(ctx, tx, orgID, userID, role)
	})
	if err != nil {
		return err
	}
	return okNil(w, map[string]any{"txid": txid})
}

// removeMember: admins remove anyone; members may remove themselves (leave).
func (s *Server) removeMember(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	orgID, err := auth.RequireActiveOrg(p)
	if err != nil {
		return err
	}
	userID := r.PathValue("userId")
	if userID != p.UserID && p.Role != auth.RoleAdmin {
		return auth.ErrOrgAdmin
	}
	ctx := r.Context()
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		role, err := store.MemberRole(ctx, tx, orgID, userID)
		if err != nil {
			return err
		}
		if role == auth.RoleAdmin {
			if n, err := store.CountAdmins(ctx, tx, orgID); err != nil {
				return err
			} else if n <= 1 {
				return errLastAdmin
			}
		}
		return store.RemoveMember(ctx, tx, orgID, userID)
	})
	if err != nil {
		return err
	}
	return okNil(w, map[string]any{"txid": txid})
}

// Invitations ---------------------------------------------------------------

const invitationTTL = 7 * 24 * time.Hour

type invitationView struct {
	store.Invitation
	URL string `json:"url"`
}

func (s *Server) inviteURL(id string) string {
	return s.cfg.BaseURL.String() + "/invite/" + id
}

func (s *Server) listInvitations(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireOrgAdmin(principal(r))
	if err != nil {
		return err
	}
	invs, err := store.ListPendingInvitations(r.Context(), s.st.DB(), orgID, s.now().UnixMilli())
	if err != nil {
		return err
	}
	out := make([]invitationView, len(invs))
	for i, inv := range invs {
		out[i] = invitationView{inv, s.inviteURL(inv.ID)}
	}
	return okNil(w, map[string]any{"invitations": out})
}

type inviteBody struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

func (s *Server) createInvitation(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	orgID, err := auth.RequireOrgAdmin(p)
	if err != nil {
		return err
	}
	var b inviteBody
	if err := decode(r, &b); err != nil {
		return err
	}
	b.Email = store.NormalizeEmail(b.Email)
	if !validEmail(b.Email) {
		return errInvalid("Enter a valid email address.")
	}
	if b.Role == "" {
		b.Role = auth.RoleMember
	}
	role, valid := auth.NormalizeRole(b.Role)
	if !valid {
		return errInvalid("Role must be admin or member.")
	}
	ctx := r.Context()
	now := s.now()
	inv := &store.Invitation{
		ID: auth.NewID("inv"), OrgID: orgID, Email: b.Email, Role: role, InviterID: p.UserID,
		CreatedAt: now.UnixMilli(), ExpiresAt: now.Add(invitationTTL).UnixMilli(),
	}
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		if u, err := store.UserByEmail(ctx, tx, b.Email); err == nil {
			if _, err := store.MemberRole(ctx, tx, orgID, u.ID); err == nil {
				return errConflict("That person is already a member.")
			}
		}
		return store.CreateInvitation(ctx, tx, inv)
	})
	if err != nil {
		return err
	}
	// The link is always returned: it is what the admin shares if mail is off or fails.
	emailed := s.mailer.Enabled() && s.mailInvite(ctx, inv)
	writeJSON(w, http.StatusCreated, map[string]any{
		"invitation": invitationView{*inv, s.inviteURL(inv.ID)}, "txid": txid, "emailed": emailed,
	})
	return nil
}

// mailInvite emails the invite link synchronously so the admin sees whether
// it went out. Failures are logged without the link.
func (s *Server) mailInvite(ctx context.Context, inv *store.Invitation) bool {
	ctx = context.WithoutCancel(ctx)
	org, err := store.OrgByID(ctx, s.st.DB(), inv.OrgID)
	if err != nil {
		slog.ErrorContext(ctx, "invite email: org lookup failed", "invitation", inv.ID, "err", err)
		return false
	}
	if err := s.mailer.Send(ctx, mail.InviteMessage(inv.Email, s.inviteURL(inv.ID), org.Name, inv.Role)); err != nil {
		slog.ErrorContext(ctx, "invite email failed", "invitation", inv.ID, "err", err)
		return false
	}
	return true
}

func (s *Server) revokeInvitation(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireOrgAdmin(principal(r))
	if err != nil {
		return err
	}
	ctx := r.Context()
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		return store.RevokeInvitation(ctx, tx, orgID, r.PathValue("id"))
	})
	if err != nil {
		return err
	}
	return okNil(w, map[string]any{"txid": txid})
}

// getInvitation is public: the 128-bit id in the link is the credential.
func (s *Server) getInvitation(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	inv, err := store.InvitationByID(ctx, s.st.DB(), r.PathValue("id"))
	if err != nil {
		return err
	}
	org, err := store.OrgByID(ctx, s.st.DB(), inv.OrgID)
	if err != nil {
		return err
	}
	return okNil(w, map[string]any{
		"id": inv.ID, "email": inv.Email, "role": inv.Role, "status": inv.Status,
		"expired": inv.ExpiresAt <= s.now().UnixMilli(),
		"org":     map[string]string{"name": org.Name, "slug": org.Slug},
	})
}

// usableInvitation loads a pending, unexpired invitation addressed to email.
func usableInvitation(r *http.Request, q store.Q, id, email string, now time.Time) (*store.Invitation, error) {
	inv, err := store.InvitationByID(r.Context(), q, id)
	if err != nil {
		return nil, err
	}
	switch {
	case inv.Status != "pending":
		return nil, &apiError{http.StatusGone, "invitation_used", "This invitation was already used or revoked."}
	case inv.ExpiresAt <= now.UnixMilli():
		return nil, &apiError{http.StatusGone, "invitation_expired", "This invitation has expired. Ask for a new one."}
	case inv.Email != email:
		return nil, &apiError{http.StatusForbidden, "invitation_email", "This invitation is for a different email address."}
	}
	return inv, nil
}

func joinFromInvitation(r *http.Request, q store.Q, inv *store.Invitation, userID string, now time.Time) error {
	ctx := r.Context()
	if _, err := store.MemberRole(ctx, q, inv.OrgID, userID); errors.Is(err, store.ErrNotFound) {
		if err := store.AddMember(ctx, q, auth.NewID("mem"), inv.OrgID, userID, inv.Role, now.UnixMilli()); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	return store.MarkInvitationAccepted(ctx, q, inv.ID, userID)
}

func (s *Server) acceptInvitation(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := auth.RequireUser(p); err != nil {
		return err
	}
	if p.Via != auth.ViaSession {
		return errForbidden("Accept invitations from the console.")
	}
	ctx := r.Context()
	now := s.now()
	var orgID string
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		inv, err := usableInvitation(r, tx, r.PathValue("id"), p.Email, now)
		if err != nil {
			return err
		}
		orgID = inv.OrgID
		if err := joinFromInvitation(r, tx, inv, p.UserID, now); err != nil {
			return err
		}
		return store.SetActiveOrg(ctx, tx, p.SessionID, inv.OrgID)
	})
	if err != nil {
		return err
	}
	return okNil(w, map[string]any{"orgId": orgID, "txid": txid})
}

// API keys ------------------------------------------------------------------

func (s *Server) listAPIKeys(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireActiveOrg(principal(r))
	if err != nil {
		return err
	}
	keys, err := store.ListAPIKeys(r.Context(), s.st.DB(), orgID)
	if err != nil {
		return err
	}
	return okNil(w, map[string]any{"apiKeys": keys})
}

type createKeyBody struct {
	Name string `json:"name"`
}

func (s *Server) createAPIKey(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	orgID, err := auth.RequireActiveOrg(p)
	if err != nil {
		return err
	}
	if p.Via != auth.ViaSession {
		return errForbidden("Create API keys from the console.")
	}
	var b createKeyBody
	if err := decode(r, &b); err != nil {
		return err
	}
	b.Name = strings.TrimSpace(b.Name)
	if !validName(b.Name) {
		return errInvalid("Name the key (up to 100 characters), e.g. \"laptop CLI\".")
	}
	key, display := auth.NewAPIKey()
	k := &store.APIKey{ID: auth.NewID("key"), OrgID: orgID, UserID: p.UserID, Name: b.Name, Prefix: display, CreatedAt: s.now().UnixMilli()}
	ctx := r.Context()
	txid, err := s.st.Write(ctx, func(tx store.Tx) error { return store.CreateAPIKey(ctx, tx, k, auth.HashToken(key)) })
	if err != nil {
		return err
	}
	// The only time the full key is ever returned.
	writeJSON(w, http.StatusCreated, map[string]any{"apiKey": k, "key": key, "txid": txid})
	return nil
}

// revokeAPIKey: admins revoke any key in the org; members only their own.
func (s *Server) revokeAPIKey(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	orgID, err := auth.RequireActiveOrg(p)
	if err != nil {
		return err
	}
	id := r.PathValue("id")
	ctx := r.Context()
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		if p.Role != auth.RoleAdmin {
			keys, err := store.ListAPIKeys(ctx, tx, orgID)
			if err != nil {
				return err
			}
			owned := false
			for _, k := range keys {
				owned = owned || (k.ID == id && k.UserID == p.UserID)
			}
			if !owned {
				return auth.ErrOrgAdmin
			}
		}
		return store.RevokeAPIKey(ctx, tx, orgID, id, s.now().UnixMilli())
	})
	if err != nil {
		return err
	}
	return okNil(w, map[string]any{"txid": txid})
}

// Usage ---------------------------------------------------------------------

func (s *Server) getUsage(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireActiveOrg(principal(r))
	if err != nil {
		return err
	}
	ctx := r.Context()
	o, err := store.GetOverrides(ctx, s.st.DB(), orgID)
	if err != nil {
		return err
	}
	u, err := store.GetUsage(ctx, s.st.DB(), orgID)
	if err != nil {
		return err
	}
	return okNil(w, map[string]any{"limits": quota.Effective(o, s.cfg.QuotaDefaults), "usage": u})
}
