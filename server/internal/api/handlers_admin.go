package api

import (
	"net/http"
	"strings"

	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/quota"
	"hoard.sharath.page/server/internal/store"
)

func (s *Server) adminStats(w http.ResponseWriter, r *http.Request) error {
	if err := auth.RequirePlatformAdmin(principal(r)); err != nil {
		return err
	}
	st, err := store.GetStats(r.Context(), s.st.DB(), s.now().UnixMilli())
	if err != nil {
		return err
	}
	return okNil(w, map[string]any{"stats": st})
}

type adminUserView struct {
	store.AdminUser
	AdminViaEnv bool `json:"adminViaEnv"`
}

func (s *Server) adminUsers(w http.ResponseWriter, r *http.Request) error {
	if err := auth.RequirePlatformAdmin(principal(r)); err != nil {
		return err
	}
	users, err := store.ListUsers(r.Context(), s.st.DB())
	if err != nil {
		return err
	}
	out := make([]adminUserView, len(users))
	for i, u := range users {
		envAdmin := s.cfg.IsAdminEmail(u.Email)
		u.PlatformAdmin = u.PlatformAdmin || envAdmin
		out[i] = adminUserView{u, envAdmin}
	}
	return okNil(w, map[string]any{"users": out})
}

type adminUserBody struct {
	Banned        *bool   `json:"banned"`
	BanReason     *string `json:"banReason"`
	PlatformAdmin *bool   `json:"platformAdmin"`
}

func (s *Server) adminUpdateUser(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := auth.RequirePlatformAdmin(p); err != nil {
		return err
	}
	var b adminUserBody
	if err := decode(r, &b); err != nil {
		return err
	}
	id := r.PathValue("id")
	// Self-lockout guard: the last thing an admin can do is remove their own access.
	if id == p.UserID && ((b.Banned != nil && *b.Banned) || (b.PlatformAdmin != nil && !*b.PlatformAdmin)) {
		return errForbidden("You can't ban or demote yourself.")
	}
	ctx := r.Context()
	now := s.now().UnixMilli()
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		u, err := store.UserByID(ctx, tx, id)
		if err != nil {
			return err
		}
		if b.PlatformAdmin != nil {
			if !*b.PlatformAdmin && s.cfg.IsAdminEmail(u.Email) {
				return errForbidden("This admin is set by ADMIN_EMAILS. Remove them there.")
			}
			if err := store.SetPlatformAdmin(ctx, tx, id, *b.PlatformAdmin, now); err != nil {
				return err
			}
		}
		if b.Banned != nil {
			reason := ""
			if b.BanReason != nil {
				reason = strings.TrimSpace(*b.BanReason)
			}
			if err := store.SetBanned(ctx, tx, id, *b.Banned, reason, now); err != nil {
				return err
			}
			if *b.Banned {
				if err := s.revokeUser(ctx, tx, id); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return okNil(w, map[string]any{"ok": true, "txid": txid})
}

func (s *Server) adminOrgs(w http.ResponseWriter, r *http.Request) error {
	if err := auth.RequirePlatformAdmin(principal(r)); err != nil {
		return err
	}
	orgs, err := store.ListOrgs(r.Context(), s.st.DB())
	if err != nil {
		return err
	}
	type view struct {
		store.AdminOrg
		Limits quota.Limits `json:"limits"`
	}
	out := make([]view, len(orgs))
	for i, o := range orgs {
		out[i] = view{o, quota.Effective(o.Overrides, s.cfg.QuotaDefaults)}
	}
	return okNil(w, map[string]any{"orgs": out, "defaults": s.cfg.QuotaDefaults})
}

func (s *Server) adminSetQuota(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := auth.RequirePlatformAdmin(p); err != nil {
		return err
	}
	var o quota.Overrides
	if err := decode(r, &o); err != nil {
		return err
	}
	if err := o.Validate(); err != nil {
		return errInvalid(err.Error())
	}
	id := r.PathValue("id")
	ctx := r.Context()
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		if _, err := store.OrgByID(ctx, tx, id); err != nil {
			return err
		}
		return store.SetOverrides(ctx, tx, id, o, p.UserID, s.now().UnixMilli())
	})
	if err != nil {
		return err
	}
	return okNil(w, map[string]any{"limits": quota.Effective(o, s.cfg.QuotaDefaults), "overrides": o, "txid": txid})
}
