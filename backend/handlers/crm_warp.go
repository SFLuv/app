package handlers

import (
	"net/http"
	"strings"

	"github.com/SFLuv/app/backend/structs"
	"github.com/go-chi/chi/v5"
)

// Warp routes. They always act as the admin themselves: RequireCRM ignores
// the warp header under /crm/warp.

// StartCRMWarp opens a session working as somebody else. A CRM admin may
// open one for any CRM user except another CRM admin, whom only the
// superadmin (or a platform admin) may view as.
func (a *AppService) StartCRMWarp(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	if strings.TrimSpace(r.Header.Get(CRMWarpHeader)) != "" {
		http.Error(w, "end this view-as session before starting another", http.StatusConflict)
		return
	}
	var req struct {
		TargetId string `json:"target_id"`
		Reason   string `json:"reason"`
	}
	if !crmDecode(w, r, 8<<10, &req) {
		return
	}
	req.TargetId = strings.TrimSpace(req.TargetId)
	req.Reason = strings.TrimSpace(req.Reason)
	if len(req.Reason) > 500 {
		http.Error(w, "keep the reason under 500 characters", http.StatusBadRequest)
		return
	}
	if req.TargetId == "" || req.TargetId == access.ActorId {
		http.Error(w, "pick someone else", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	target, err := a.ResolveCRMAccess(ctx, req.TargetId)
	if err != nil || !target.Permissions.View {
		http.Error(w, "that person can't open the CRM", http.StatusBadRequest)
		return
	}
	if target.Permissions.Admin {
		top := a.IsAdmin(ctx, access.ActorId)
		if !top {
			member, err := a.db.GetCRMMemberAccess(ctx, access.ActorId)
			top = err == nil && member.MemberRole == structs.OrgRoleSuperadmin
		}
		if !top {
			http.Error(w, "only the superadmin can view the CRM as another CRM admin", http.StatusForbidden)
			return
		}
	}
	session, err := a.db.CRMStartWarp(ctx, access.OrganizationId, access.ActorId, req.TargetId, req.Reason)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, session)
}

// EndCRMWarp closes one of the caller's sessions.
func (a *AppService) EndCRMWarp(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	if err := a.db.CRMEndWarp(r.Context(), access.OrganizationId, chi.URLParam(r, "id"), access.ActorId); err != nil {
		a.crmFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetCRMWarpNotices lists sessions run as the caller that they haven't been
// shown, with what was changed, for the notice the CRM opens with.
func (a *AppService) GetCRMWarpNotices(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	sessions, err := a.db.CRMWarpsOfTarget(r.Context(), v, true)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": sessions})
}

// MarkCRMWarpNoticesSeen records that the caller has read the notice.
func (a *AppService) MarkCRMWarpNoticesSeen(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	if err := a.db.CRMMarkWarpsSeen(r.Context(), v); err != nil {
		a.crmFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetCRMWarpHistory is every session run as the caller.
func (a *AppService) GetCRMWarpHistory(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	sessions, err := a.db.CRMWarpsOfTarget(r.Context(), v, false)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": sessions})
}

// GetCRMWarpLog is recent sessions across the CRM, for CRM admins.
func (a *AppService) GetCRMWarpLog(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	sessions, err := a.db.CRMWarpLog(r.Context(), v.OrgId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": sessions})
}
