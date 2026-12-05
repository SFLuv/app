package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/structs"
	"github.com/SFLuv/app/backend/utils"
)

// CRM access: who may open the CRM and do what there, and the screen that
// grants it.
//
// The CRM belongs to the house organization. Its permissions are a section of
// their own, granted per person and never inherited
// (structs.ResolveCRMPermissions). Platform admins hold all of it, through the
// same bypass every other capability has.

// CRMAccess is the resolved CRM standing of the person making a request. Every
// CRM route reads it from the request context, put there by RequireCRM.
type CRMAccess struct {
	// UserId is whose CRM this request works in: the caller, or the person a
	// CRM admin is working as.
	UserId string
	// ActorId is the real person making the request, always.
	ActorId string
	// Via is app, warp or agent.
	Via string
	// WarpId is the warp session, when a CRM admin is working as somebody.
	WarpId string
	// OrganizationId is the house organization, which owns every CRM row.
	OrganizationId int64
	// Permissions decide what the request may do. In a warp they are the
	// person's own, less mail, agents and warping: an admin never reads
	// someone's mailbox or opens a second warp from inside one.
	Permissions structs.CRMPermissions
	// HoldsUnowned is whether records nobody owns are held by this person,
	// which is the CRM admin rule of whoever's CRM this is.
	HoldsUnowned bool
	// WarpTarget is the person being worked as, during a warp.
	WarpTarget *structs.CRMPerson
	// WarpExpires is when the warp ends.
	WarpExpires time.Time
}

// Viewer is the standing as the data layer takes it.
func (c *CRMAccess) Viewer() db.CRMViewer {
	maxLevel := structs.CRMLevelManage
	if !c.Permissions.Edit {
		maxLevel = structs.CRMLevelView
	}
	via := c.Via
	if via == "" {
		via = "app"
	}
	actor := c.ActorId
	if actor == "" {
		actor = c.UserId
	}
	return db.CRMViewer{
		OrgId:    c.OrganizationId,
		UserId:   c.UserId,
		ActorId:  actor,
		Via:      via,
		CRMAdmin: c.HoldsUnowned,
		MaxLevel: maxLevel,
	}
}

type crmAccessKey struct{}

// CRMAccessFrom returns the CRM standing RequireCRM resolved for this request.
func CRMAccessFrom(ctx context.Context) (*CRMAccess, bool) {
	access, ok := ctx.Value(crmAccessKey{}).(*CRMAccess)
	return access, ok && access != nil
}

// ResolveCRMAccess works out one person's CRM standing. A person outside the
// house organization holds nothing, unless they are a platform admin.
func (a *AppService) ResolveCRMAccess(ctx context.Context, userId string) (*CRMAccess, error) {
	if a.IsAdmin(ctx, userId) {
		houseId, err := a.db.HouseOrganizationId(ctx)
		if err != nil {
			return nil, err
		}
		return &CRMAccess{UserId: userId, ActorId: userId, Via: "app", OrganizationId: houseId, Permissions: structs.CRMPermissionsAll(), HoldsUnowned: true}, nil
	}
	member, err := a.db.GetCRMMemberAccess(ctx, userId)
	if err != nil {
		return nil, err
	}
	return &CRMAccess{UserId: userId, ActorId: userId, Via: "app", OrganizationId: member.OrganizationId, Permissions: member.Permissions, HoldsUnowned: member.Permissions.Admin}, nil
}

// RequireCRM guards a CRM route on one capability. It resolves the caller's
// CRM standing once, refuses with 403 when the capability is missing, and
// hands the standing to the handler through the request context.
func (a *AppService) RequireCRM(capability string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userDid := utils.GetDid(r)
		if userDid == nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		access, err := a.ResolveCRMAccess(r.Context(), *userDid)
		if errors.Is(err, db.ErrNoHouseOrganization) {
			http.Error(w, "the CRM is not set up yet", http.StatusServiceUnavailable)
			return
		}
		if err != nil {
			a.logger.Logf("crm: error resolving access for %s: %s", *userDid, err)
			http.Error(w, "could not check your CRM access", http.StatusInternalServerError)
			return
		}
		// A warp: the request works in the person's CRM, as them. The warp
		// routes themselves always act as the admin.
		warpId := strings.TrimSpace(r.Header.Get(CRMWarpHeader))
		if warpId != "" && !strings.HasPrefix(r.URL.Path, "/crm/warp") {
			warped, problem := a.crmWarpAccess(r.Context(), access, warpId)
			if problem != "" {
				// 409 with a "warp:" prefix tells the screen to drop the
				// warp and go back to the admin's own CRM.
				http.Error(w, "warp: "+problem, http.StatusConflict)
				return
			}
			access = warped
		}
		if !access.Permissions.Has(capability) {
			http.Error(w, "you don't have access to this part of the CRM", http.StatusForbidden)
			return
		}
		ctx := context.WithValue(r.Context(), crmAccessKey{}, access)
		if access.Via == "warp" && r.Method != http.MethodGet && r.Method != http.MethodHead {
			// Every change made in a warp goes to the audit trail, whatever
			// it was, after it has run.
			rec := &crmStatusWriter{ResponseWriter: w, status: http.StatusOK}
			next(rec, r.WithContext(ctx))
			if err := a.db.CRMWarpLogRequest(context.Background(), access.OrganizationId, access.ActorId, access.UserId, access.WarpId, r.Method, r.URL.Path, rec.status); err != nil {
				a.logger.Logf("crm: error auditing a warp request: %s", err)
			}
			return
		}
		next(w, r.WithContext(ctx))
	}
}

// CRMWarpHeader carries the warp session on CRM requests.
const CRMWarpHeader = "X-CRM-Warp"

// crmWarpAccess turns an admin's standing into the person's, for one warp
// session, or says why it can't.
func (a *AppService) crmWarpAccess(ctx context.Context, admin *CRMAccess, warpId string) (*CRMAccess, string) {
	if !admin.Permissions.Admin {
		return nil, "you no longer have CRM admin"
	}
	session, err := a.db.CRMActiveWarp(ctx, warpId, admin.ActorId)
	if err != nil {
		a.logger.Logf("crm: error reading warp %s: %s", warpId, err)
		return nil, "couldn't check the view-as session"
	}
	if session == nil {
		return nil, "this view-as session has ended"
	}
	target, err := a.ResolveCRMAccess(ctx, session.Target.Id)
	if err != nil || !target.Permissions.View {
		return nil, "they can no longer open the CRM"
	}
	perms := target.Permissions
	perms.Mail = false
	perms.Agents = false
	// Mass email goes out under SFLuv's name to whole groups: an admin sends it
	// as themselves, never while working as somebody else.
	perms.MassEmail = false
	perms.Admin = false
	person := session.Target
	return &CRMAccess{
		UserId:         session.Target.Id,
		ActorId:        admin.ActorId,
		Via:            "warp",
		WarpId:         session.Id,
		OrganizationId: target.OrganizationId,
		Permissions:    perms,
		HoldsUnowned:   target.Permissions.Admin,
		WarpTarget:     &person,
		WarpExpires:    session.ExpiresAt,
	}, ""
}

// crmStatusWriter remembers the status a handler wrote.
type crmStatusWriter struct {
	http.ResponseWriter
	status int
}

func (w *crmStatusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// GetCRMAccess answers what the caller may do in the CRM. The sidebar shows
// the CRM tab when this succeeds, and the CRM's own screens read the set to
// decide which tabs and actions to offer. The server checks every request
// regardless.
func (a *AppService) GetCRMAccess(w http.ResponseWriter, r *http.Request) {
	access, ok := CRMAccessFrom(r.Context())
	if !ok {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	out := map[string]any{
		"can":          access.Permissions,
		"capabilities": access.Permissions.Keys(),
	}
	if access.Via == "warp" && access.WarpTarget != nil {
		out["warp"] = map[string]any{
			"id":         access.WarpId,
			"target":     access.WarpTarget,
			"expires_at": access.WarpExpires,
		}
	}
	writeJSON(w, http.StatusOK, out)
}

type setCRMPermissionsRequest struct {
	UserId string `json:"user_id"`
	// Granted is the complete stored CRM set, replacing what is there.
	Granted []string `json:"granted"`
}

// SetOrganizationMemberCRM configures one house member's CRM permissions.
//
// House admins and the superadmin may call it, with two limits:
//   - CRM admin changes only by the superadmin's hand, granted or taken away;
//   - an admin already holds every other CRM capability, so for an admin the
//     only thing to store is CRM admin itself.
//
// The superadmin holds everything and has nothing to configure.
func (a *AppService) SetOrganizationMemberCRM(w http.ResponseWriter, r *http.Request) {
	org, role, actor, ok := a.requireOrgRole(w, r, structs.OrgRoleAdmin)
	if !ok {
		return
	}
	if !org.IsHouse {
		http.Error(w, "the CRM exists only for the SFLuv organization", http.StatusForbidden)
		return
	}
	var req setCRMPermissionsRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	req.UserId = strings.TrimSpace(req.UserId)
	if req.UserId == "" {
		http.Error(w, "a user is required", http.StatusBadRequest)
		return
	}
	for _, capability := range req.Granted {
		if roleType, known := structs.CapabilityRoleType(capability); !known || roleType != structs.OrgRoleTypeCRM {
			http.Error(w, "not a CRM permission: "+capability, http.StatusBadRequest)
			return
		}
	}

	targetRole, err := a.db.GetOrganizationMemberRole(r.Context(), org.Id, req.UserId)
	if err != nil {
		a.logger.Logf("crm: error loading member role: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	switch targetRole {
	case "":
		http.Error(w, "they're not a member of this organization", http.StatusNotFound)
		return
	case structs.OrgRoleSuperadmin:
		http.Error(w, "the superadmin already holds every CRM permission", http.StatusBadRequest)
		return
	case structs.OrgRoleAdmin:
		for _, capability := range req.Granted {
			if capability != structs.CapCRMAdmin {
				http.Error(w, "admins already hold every CRM permission except CRM admin", http.StatusBadRequest)
				return
			}
		}
	}

	_, err = a.db.SetMemberCRMPermissions(r.Context(), org.Id, req.UserId, req.Granted, actor, role == structs.OrgRoleSuperadmin)
	if errors.Is(err, db.ErrCRMAdminChange) {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if err != nil {
		a.logger.Logf("crm: error setting permissions for %s: %s", req.UserId, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}
