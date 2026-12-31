package router

import (
	"context"
	"encoding/json"
	stdlog "log"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/SFLuv/app/backend/handlers"
	"github.com/SFLuv/app/backend/structs"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	m "github.com/SFLuv/app/backend/utils/middleware"
)

func isProduction() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("IN_PRODUCTION")), "true")
}

// prankForwardingMiddleware swaps the authenticated user id in the request
// context for a "prankee" user id when a local-dev prank has been set for the
// caller, so the rest of the stack — role guards, data lookups, everything —
// treats the request as if the prankee made it. This is what lets a developer
// see exactly what another user sees.
//
// Safety: this is only mounted when !isProduction() (see New). As a second,
// independent guard it re-checks IN_PRODUCTION on every request and no-ops in
// production regardless of how it was wired, and it only forwards when the
// pranks table exists AND holds a matching row — a table created solely by the
// local dev CLI. It never fails a request: a missing table or any db error is
// treated as "no prank" (handled in ResolvePrankTarget).
func prankForwardingMiddleware(a *handlers.AppService) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isProduction() {
				next.ServeHTTP(w, r)
				return
			}

			prankerUserID, ok := r.Context().Value("userDid").(string)
			if !ok || prankerUserID == "" {
				next.ServeHTTP(w, r)
				return
			}

			if prankeeUserID, forwarded := a.ResolvePrankTarget(r.Context(), prankerUserID); forwarded {
				r = r.WithContext(context.WithValue(r.Context(), "userDid", prankeeUserID))
			}
			next.ServeHTTP(w, r)
		})
	}
}

func parseOrigins(value string) []string {
	entries := strings.Split(value, ",")
	origins := make([]string, 0, len(entries))
	for _, entry := range entries {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		if parsed, err := url.Parse(trimmed); err == nil && parsed.Scheme != "" && parsed.Host != "" {
			origins = append(origins, parsed.Scheme+"://"+parsed.Host)
			continue
		}
		origins = append(origins, trimmed)
	}
	return origins
}

func appendUnique(values []string, additions ...string) []string {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		seen[value] = struct{}{}
	}

	for _, addition := range additions {
		trimmed := strings.TrimSpace(addition)
		if trimmed == "" {
			continue
		}
		if parsed, err := url.Parse(trimmed); err == nil && parsed.Scheme != "" && parsed.Host != "" {
			trimmed = parsed.Scheme + "://" + parsed.Host
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		values = append(values, trimmed)
		seen[trimmed] = struct{}{}
	}

	return values
}

func allowedOrigins() []string {
	if configured := parseOrigins(os.Getenv("CORS_ALLOWED_ORIGINS")); len(configured) > 0 {
		return configured
	}

	origins := []string{}
	if appBaseURL := strings.TrimSpace(os.Getenv("APP_BASE_URL")); appBaseURL != "" {
		origins = appendUnique(origins, appBaseURL)
	}

	if !isProduction() {
		origins = appendUnique(
			origins,
			"http://localhost:3000",
			"http://127.0.0.1:3000",
			"https://localhost:3000",
			"https://127.0.0.1:3000",
		)
	}

	return origins
}

// redactSignedURLs keeps signed notification URLs, pictures and threads, out of
// the access log.
//
// A /push-image URL is a bearer link: its query is the signature, and anybody
// holding it can fetch that picture until it expires. The access logger prints
// the full RequestURI, so every notification picture fetched would otherwise
// leave a working link in the logs and wherever they are forwarded. The
// handler reads r.URL, not RequestURI, so blanking the latter for the logger
// changes nothing it sees.
func redactSignedURLs(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/push-image" && r.URL.RawQuery != "" {
			r = r.WithContext(r.Context())
			r.RequestURI = "/push-image?(signed)"
		}
		// The same for a notification's thread URL, which can post as the
		// person it was signed for.
		if strings.HasPrefix(r.URL.Path, "/push-thread/") && r.URL.RawQuery != "" {
			r = r.WithContext(r.Context())
			r.RequestURI = r.URL.Path + "?(signed)"
		}
		next.ServeHTTP(w, r)
	})
}

func New(s *handlers.BotService, a *handlers.AppService, p *handlers.PonderService, mcpRegister func(chi.Router)) *chi.Mux {
	r := chi.NewRouter()

	// Before the logger, so every access-log line starts with the request id.
	r.Use(requestID)
	r.Use(redactSignedURLs)
	r.Use(middleware.Logger)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   allowedOrigins(),
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-CSRF-Token", "Access-Token", "X-Admin-Key", "X-SFLUV-Client-Platform", "X-SFLUV-Client-Version", "X-SFLUV-Client-Build", "X-SFLUV-Client-Installation", "X-Request-Id", "X-CRM-Warp"},
		ExposedHeaders:   []string{"Link", "X-SFLUV-Auth-Reason", "X-Request-Id"},
		AllowCredentials: false,
		MaxAge:           300,
	}))
	r.Use(m.AuthMiddleware)

	// Local-dev "prank" forwarding: lets a developer act as another user to see
	// exactly what that user sees. It is wired ONLY when not in production, and
	// even then only takes effect when a pranks table has been hand-populated by
	// the local dev CLI (./scripts/dev-up/dev-up.sh menu) — the middleware itself creates
	// nothing. Two independent gates (this !isProduction() check AND the manual
	// db write) must both be true for any forwarding to happen, so an accidental
	// production build cannot be exploited without direct database access.
	if !isProduction() {
		r.Use(prankForwardingMiddleware(a))
	}

	// Read-only until a merchant has listed their shop. Mounted after prank
	// forwarding so a developer pranking into a merchant sees the gate that
	// merchant sees, which is the only way to look at it without an account.
	r.Use(merchantOnboardingGate(a))

	// After every middleware: chi refuses middleware added after a route.
	mountMockGmail(r)

	// Admin MCP endpoint + its OAuth authorization server. It authenticates
	// itself (OAuth access token bound to a SFLUV user DID + live admin check)
	// independently of the header-based AuthMiddleware above, so
	// unauthenticated/non-admin callers never reach a tool.
	if mcpRegister != nil {
		mcpRegister(r)
	}

	AddBotRoutes(r, s, a)
	AddVolunteerEventRoutes(r, s)
	AddVolunteerListRoutes(r, a)
	AddPartnerRoutes(r, a)
	AddSiteRoutes(r, a)
	AddOrganizationRoutes(r, a, s)
	AddClientConfigRoutes(r, a)
	AddEngineProxyRoutes(r)
	AddUserRoutes(r, a)
	AddAdminRoutes(r, a)
	AddAffiliateRoutes(r, s, a)
	AddWorkflowRoutes(r, s, a)
	AddWalletRoutes(r, a)
	AddLocationRoutes(r, a)
	AddContactRoutes(r, a)
	AddBulletinRoutes(r, a)
	AddMerchantModeRoutes(r, a)
	AddPonderRoutes(r, a, p)
	AddW9Routes(r, a)
	AddUnwrapRoutes(r, a)
	AddMerchantPayoutRoutes(r, a)
	AddNotificationRoutes(r, a)
	AddSupportRoutes(r, a)
	AddProtocolRoutes(r, a)
	AddCRMRoutes(r, a)

	return r
}

// AddProtocolRoutes is the Protocol tab: the backend's own Safes and the keys
// that sign for them.
//
// withActiveAuth rather than withAdmin, because access is not admin-only. The
// handler resolves it: a platform admin has it outright, and anyone else needs
// the admin.protocol.view capability, with rotation gated separately on
// admin.protocol.rotate. Guarding the route with withAdmin would make the
// capability unreachable.
//
// The sweep is the exception and checks for an admin itself: it is the
// irreversible half of the cutover and is not something a capability grant
// should confer.
func AddProtocolRoutes(r *chi.Mux, a *handlers.AppService) {
	r.Get("/admin/protocol", withActiveAuth(a.GetProtocolPanel, a))
	r.Post("/admin/protocol/accounts/{key}/rotate", withActiveAuth(a.RotateProtocolAccount, a))
	r.Post("/admin/protocol/rotate-all", withActiveAuth(a.RotateAllProtocolAccounts, a))
	r.Post("/admin/protocol/deploy", withActiveAuth(a.DeployProtocolAccounts, a))
	r.Post("/admin/protocol/sweep", withActiveAuth(a.SweepProtocolFunds, a))
}

func AddOrganizationRoutes(r *chi.Mux, a *handlers.AppService, s *handlers.BotService) {
	// Membership-scoped org management. Fine-grained authorization (member vs
	// admin vs superadmin) is enforced inside each handler via requireOrgRole,
	// always resolved live from organization_members.
	r.Get("/organizations/mine", withActiveAuth(a.GetMyOrganization, a))
	r.Put("/organizations/mine/name", withActiveAuth(a.UpdateMyOrganizationName, a))
	r.Put("/organizations/mine/logo", withActiveAuth(a.UpdateMyOrganizationLogo, a))
	r.Post("/organizations/mine/invites", withActiveAuth(a.InviteOrganizationMember, a))
	r.Delete("/organizations/mine/members/{user_id}", withActiveAuth(a.RemoveOrganizationMember, a))
	r.Put("/organizations/mine/members/role", withActiveAuth(a.SetOrganizationMemberRole, a))
	r.Post("/organizations/mine/transfer-superadmin", withActiveAuth(a.TransferOrganizationSuperadmin, a))
	r.Post("/organizations/mine/leave", withActiveAuth(a.LeaveOrganization, a))
	r.Post("/organizations/mine/roles/request", withActiveAuth(a.RequestOrganizationRole, a))

	// Fine-grained member permissions. Reading is open to any member so a
	// member can see their own access; writing needs org admin, and the
	// administrative section needs the house organization's superadmin.
	r.Get("/organizations/mine/permissions", withActiveAuth(a.GetOrganizationPermissions, a))
	r.Put("/organizations/mine/permissions", withActiveAuth(a.SetOrganizationMemberPermissions, a))
	r.Put("/organizations/mine/permissions/administrative", withActiveAuth(a.SetOrganizationMemberAdministrative, a))
	// The CRM section of the same screen: house admins grant it, and only the
	// superadmin grants or removes CRM admin. The handler enforces both.
	r.Put("/organizations/mine/permissions/crm", withActiveAuth(a.SetOrganizationMemberCRM, a))

	// Which members receive which sets of internal alerts. Same shape as the
	// permissions pair above, and for the same reason: a member may read this
	// to see what they themselves are signed up for, and only an org admin may
	// change anyone's.
	// The notification hub: teams of house-organization members and the topics
	// routed to them. Members read; organization admins write.
	r.Get("/organizations/mine/notification-hub", withActiveAuth(a.GetNotificationHub, a))
	r.Get("/organizations/mine/notification-hub/access", withActiveAuth(a.GetNotificationHubAccess, a))
	r.Post("/organizations/mine/notification-teams", withActiveAuth(a.CreateNotificationTeam, a))
	r.Put("/organizations/mine/notification-teams/{id}", withActiveAuth(a.UpdateNotificationTeam, a))
	r.Delete("/organizations/mine/notification-teams/{id}", withActiveAuth(a.DeleteNotificationTeam, a))
	r.Put("/organizations/mine/notification-teams/{id}/members", withActiveAuth(a.SetNotificationTeamMembers, a))
	r.Put("/organizations/mine/notification-routes", withActiveAuth(a.SetNotificationRoute, a))
	r.Put("/organizations/mine/notification-teams/{id}/lead", withActiveAuth(a.SetNotificationTeamLead, a))
	r.Put("/organizations/mine/notification-teams/{id}/admins", withActiveAuth(a.SetNotificationTeamAdmins, a))
	r.Put("/organizations/mine/notification-teams/{id}/resources", withActiveAuth(a.SetNotificationTeamResources, a))
	r.Put("/organizations/mine/notification-teams/{id}/rules", withActiveAuth(a.SetNotificationTeamRule, a))
	r.Post("/organizations/mine/notification-hub/test", withActiveAuth(a.SendTestNotification, a))
	r.Get("/organizations/mine/notification-hub/chats", withActiveAuth(a.SearchNotificationChats, a))
	// My Team: the teams a member is on. Any member reads and can leave; a
	// team's lead and admins manage its custom notifications. The handlers
	// check which.
	r.Get("/organizations/mine/my-teams", withActiveAuth(a.GetMyTeams, a))
	r.Get("/organizations/mine/my-teams/access", withActiveAuth(a.GetMyTeamsAccess, a))
	r.Post("/organizations/mine/notification-teams/{id}/leave", withActiveAuth(a.LeaveNotificationTeam, a))
	r.Post("/organizations/mine/notification-teams/{id}/custom-notifications", withActiveAuth(a.CreateCustomNotification, a))
	r.Put("/organizations/mine/notification-teams/{id}/custom-notifications/{cid}", withActiveAuth(a.UpdateCustomNotification, a))
	r.Delete("/organizations/mine/notification-teams/{id}/custom-notifications/{cid}", withActiveAuth(a.DeleteCustomNotification, a))
	// The fiscal year end: organization admins. Teams' quarterly, half-yearly
	// and yearly reminders count from it.
	r.Put("/organizations/mine/fiscal-year-end", withActiveAuth(a.SetMyOrganizationFiscalYearEnd, a))
	r.Post("/organizations/join", withActiveAuth(a.JoinOrganization, a))

	// Platform-admin org controls.
	r.Get("/admin/organizations", withAdmin(a.AdminListOrganizations, a))

	// Protocol account balances, and a manual top-up trigger. Admin only: these
	// expose the operational accounts and can move funds.
	r.Get("/admin/balances", withAdmin(s.GetFundingBalances, a))
	r.Post("/admin/balances/sweep", withAdmin(s.RunFundingSweep, a))
	r.Put("/admin/organizations/superadmin", withAdmin(a.AdminSetOrganizationSuperadmin, a))
	r.Put("/admin/organizations/roles", withAdmin(a.AdminSetOrganizationRoleStatus, a))
	r.Put("/admin/organizations/issuer-scopes", withAdmin(a.AdminSetOrganizationIssuerScopes, a))
	r.Get("/admin/organizations/{id}/events", withAdmin(s.AdminGetOrganizationEvents, a))
	// Managing a partner organization's members. Guarded inside the handlers
	// rather than by withAdmin, because the point of them is that the house
	// organization's superadmin can delegate this to a member who is not a
	// platform admin — see crossOrgMemberActor.
	r.Get("/admin/organizations/member-access", withActiveAuth(a.AdminOrganizationMemberAccess, a))
	r.Post("/admin/organizations/{id}/members/invites", withActiveAuth(a.AdminInviteOrganizationMember, a))
	r.Delete("/admin/organizations/{id}/members/{user_id}", withActiveAuth(a.AdminRemoveOrganizationMember, a))
	r.Put("/admin/organizations/{id}/members/role", withActiveAuth(a.AdminSetOrganizationMemberRole, a))
	r.Get("/admin/organizations/{id}/permissions", withActiveAuth(a.AdminGetOrganizationPermissions, a))
	r.Put("/admin/organizations/{id}/permissions", withActiveAuth(a.AdminSetOrganizationMemberPermissions, a))
}

func AddClientConfigRoutes(r *chi.Mux, s *handlers.AppService) {
	r.Get("/config", s.GetClientConfig)
	r.Get("/client-version", s.GetClientVersion)
}

// AddEngineProxyRoutes mounts the temporary bridge around the Citizen Wallet
// engine's expired TLS certificate. Off unless ENGINE_PROXY_ENABLED=true, and
// intended to be deleted once the upstream renews — see handlers/engine_proxy.go.
//
// Unauthenticated on purpose: the engine is a public endpoint and the requests
// carry their own signatures. Putting auth in front of it would break the
// mobile app without adding a guarantee.
func AddEngineProxyRoutes(r *chi.Mux) {
	if !handlers.EngineProxyEnabled() {
		return
	}

	proxy, err := handlers.NewEngineProxy()
	if err != nil {
		// Loud: a half-configured bridge that silently does nothing is worse
		// than one that never started, because the config rewrite may still be
		// pointing clients at a route that 404s.
		stdlog.Printf("engine proxy enabled but not usable: %v", err)
		return
	}

	stdlog.Printf("engine proxy mounted at /bundler — TEMPORARY, remove once the upstream certificate renews")
	r.Handle("/bundler/*", proxy)
	r.Handle("/bundler", proxy)
}

// AddVolunteerEventRoutes mounts the public volunteer portal API consumed by
// the mobile app and the marketing site.
//
// These routes are deliberately NOT under the /events prefix: that whole tree
// is admin-guarded, and hanging public reads inside it would put the
// public/private boundary one refactor away from flipping in either direction.
// Auth here is optional — the auth middleware passes through when no valid
// token is present, and handlers enrich the response (the viewer block) only
// when a caller is identified.
func AddVolunteerEventRoutes(r *chi.Mux, s *handlers.BotService) {
	r.Get("/volunteer-events", s.GetVolunteerEvents)
	r.Get("/volunteer-events/organizers", s.GetVolunteerEventOrganizers)
	r.Get("/volunteer-events/photos/{photo_id}", s.GetVolunteerEventPhoto)
	r.Get("/volunteer-events/{id}", s.GetVolunteerEvent)
	// The full text of the waivers an event requires, for the signup flow.
	r.Get("/volunteer-events/{id}/waivers", s.GetVolunteerEventWaivers)
	// Someone already signed up signing waivers the event asks for since.
	r.Post("/volunteer-events/{id}/waivers/sign", withAuth(s.SignVolunteerEventWaivers))
	r.Get("/organizers/{id}/logo", s.GetOrganizerLogo)

	// One signup path for both clients: auth is optional. Authenticated callers
	// get their identity from their profile; anonymous callers supply it.
	r.Post("/volunteer-events/{id}/signup", s.SignUpForVolunteerEvent)
	r.Delete("/volunteer-events/{id}/signup", withAuth(s.CancelVolunteerEventSignup))
	r.Get("/volunteer-events/mine", withAuth(s.GetMyVolunteerEvents))

	// Event surveys: the third scan of an event's QR code. Signed in only, and
	// matched to the person by their own wallets. See docs/features/event-surveys.md.
	r.Get("/event-surveys/by-code/{code}", withAuth(s.GetEventSurveyByCode))
	r.Get("/event-surveys/{event_id}", withAuth(s.GetEventSurvey))
	r.Post("/event-surveys/{event_id}/responses", withAuth(s.SubmitEventSurvey))
}

// AddVolunteerListRoutes mounts the volunteer email list token flows and the
// per-user reminder preferences.
//
// The token GETs are deliberately read-only and the mutations are POST: mail
// clients and corporate link scanners prefetch URLs in email, so a GET that
// mutated would unsubscribe — or silently complete a double opt-in for —
// people who never clicked.
func AddVolunteerListRoutes(r *chi.Mux, a *handlers.AppService) {
	// Inline blast images must be fetchable by an email client, which cannot
	// present credentials. Ids are unguessable UUIDs.
	r.Get("/volunteer-events/blast-images/{image_id}", a.GetEventBlastImage)

	// Signup confirmation for portal (anonymous) signups. Read-only GET, mutating
	// POST — same prefetch-safety rule as the email-list tokens.
	r.Get("/volunteer-events/signup/confirm", a.GetVolunteerSignupConfirmState)
	r.Post("/volunteer-events/signup/confirm", a.PostVolunteerSignupConfirm)

	// A waiver reminder link: read-only GET, signing POST.
	r.Get("/volunteer-events/signup/waivers", a.GetSignupWaiversState)
	r.Post("/volunteer-events/signup/waivers", a.PostSignupWaivers)

	r.Get("/volunteer-email-list/confirm", a.GetVolunteerListTokenState)
	r.Post("/volunteer-email-list/confirm", a.PostVolunteerListTokenAction)
	r.Get("/volunteer-email-list/unsubscribe", a.GetVolunteerListTokenState)
	r.Post("/volunteer-email-list/unsubscribe", a.PostVolunteerListTokenAction)

	// Cover photos staged before their event exists. Any signed-in user may
	// stage one — it is parked under their own name and invisible until an
	// event they are entitled to create claims it, so the authorisation that
	// matters stays on event creation.
	r.Post("/volunteer-events/staged-photos", withAuth(a.StageVolunteerEventPhoto))
	r.Delete("/volunteer-events/staged-photos/{photo_id}", withAuth(a.DeleteStagedVolunteerEventPhoto))

	r.Get("/volunteer-events/reminder-preferences", withAuth(a.GetVolunteerReminderPreferences))
	r.Put("/volunteer-events/reminder-preferences", withAuth(a.SetVolunteerReminderPreferences))
}

func AddBotRoutes(r *chi.Mux, s *handlers.BotService, a *handlers.AppService) {
	r.Post("/events", withAdmin(s.NewEvent, a))
	r.Post("/events/{event_id}/codes", withAdmin(s.NewCodesRequest, a))
	r.Get("/events/{event}", withAdmin(s.GetCodesRequest, a))
	r.Delete("/events/{event}", withAdmin(s.DeleteEvent, a))
	r.Get("/events", withAdmin(s.GetEvents, a))
	r.Post("/redeem", s.Redeem)

	// Event surveys, admin side: attach/replace/remove, and the responses.
	r.Get("/admin/volunteer-events/{id}/survey", withAdmin(a.AdminGetEventSurveyLink, a))
	// v1.1: an event links to a library survey ({survey_id, apply_to_series}).
	r.Put("/admin/volunteer-events/{id}/survey", withAdmin(a.AdminAttachEventSurvey, a))
	r.Delete("/admin/volunteer-events/{id}/survey", withAdmin(s.AdminDeleteEventSurvey, a))
	r.Get("/admin/volunteer-events/{id}/survey/responses", withAdmin(s.AdminGetEventSurveyResponses, a))
	r.Get("/admin/volunteer-events/{id}/survey/responses.csv", withAdmin(s.AdminDownloadEventSurveyResponses, a))
	r.Post("/drain", withAdmin(s.Drain, a))
	r.Get("/balance", withAdmin(s.RemainingBalance, a))
	r.Get("/faucet/balance", withAdmin(s.FaucetBalance, a))
	r.Post("/recovery/balance", s.RecoveryPreview)
	r.Post("/recovery/claim", withAuth(s.RecoveryClaim))

	// The photo gallery, for the house organization's members granted it and
	// for platform admins. On the bot service because event cover photos are in
	// the bot database and everything else in the app database.
	r.Get("/photo-gallery/access", withCapability(structs.CapAdminPhotoGallery, s.GetPhotoGalleryAccess, a))
	r.Get("/photo-gallery/photos", withCapability(structs.CapAdminPhotoGallery, s.GetPhotoGallery, a))
	r.Get("/photo-gallery/photos/{store}/{id}", withCapability(structs.CapAdminPhotoGallery, s.GetPhotoGalleryImage, a))
}

func AddUserRoutes(r *chi.Mux, s *handlers.AppService) {
	r.Post("/users", withAuth(s.AddUser))
	r.Get("/users/bootstrap", withAuth(s.GetUserBootstrap))
	r.Get("/users/policy-status", withAuth(s.GetUserPolicyStatus))
	r.Post("/users/policies/accept", withAuth(s.AcceptUserPolicies))
	r.Get("/users", withActiveAuth(s.GetUserAuthed, s))
	r.Put("/users", withActiveAuth(s.UpdateUserInfo, s))
	r.Put("/users/primary-wallet", withActiveAuth(s.UpdateUserPrimaryWallet, s))
	r.Get("/users/account-type/revert-eligibility", withActiveAuth(s.GetMerchantRevertEligibility, s))
	r.Put("/users/account-type", withActiveAuth(s.UpdateOwnAccountType, s))
	r.Post("/users/web-merchant-prompt-seen", withActiveAuth(s.MarkWebMerchantPromptSeen, s))
	r.Put("/paypaleth", withActiveAuth(s.UpdateUserPayPalEth, s))
	r.Post("/users/oauth/apple", withAuth(s.StoreAppleOAuthCredential))
	r.Get("/users/delete-account/preview", withActiveAuth(s.GetDeleteAccountPreview, s))
	r.Post("/users/delete-account", withActiveAuth(s.DeleteAccount, s))
	r.Post("/users/delete-account/cancel", withAuth(s.CancelDeleteAccount))
	r.Get("/users/delete-account/status", withAuth(s.GetDeleteAccountStatus))
	r.Get("/users/verified-emails", withActiveAuth(s.GetUserVerifiedEmails, s))
	r.Post("/users/verified-emails", withActiveAuth(s.RequestUserEmailVerification, s))
	r.Post("/users/verified-emails/{email_id}/resend", withActiveAuth(s.ResendUserEmailVerification, s))
	r.Post("/users/verified-emails/verify", s.VerifyUserEmailToken)
}

func AddAdminRoutes(r *chi.Mux, s *handlers.AppService) {
	r.Get("/admin/users", withAdmin(s.GetUsers, s))
	r.Get("/admin/users/email-list.csv", withAdmin(s.ExportUserEmailList, s))
	r.Post("/admin/users/delete-account/purge", withAdmin(s.PurgeDeletedAccountsManual, s))
	r.Get("/admin/locations", withAdmin(s.GetAuthedLocations, s))
	r.Put("/admin/users", withActiveAuth(s.UpdateUserRole, s))
	r.Put("/admin/users/account-type", withAdmin(s.UpdateUserAccountType, s))
	r.Post("/admin/users/{user_id}/merchant-mode-pin", withAdmin(s.AdminResetMerchantModePIN, s))
	r.Put("/admin/locations", withAdmin(s.UpdateLocationApproval, s))
	r.Put("/admin/locations/{id}", withAdmin(s.AdminUpdateLocation, s))
	r.Put("/admin/locations/{id}/google-place", withAdmin(s.AdminUpdateLocationGooglePlace, s))
	r.Get("/admin/affiliates", withAdmin(s.GetAffiliates, s))
	r.Put("/admin/affiliates", withAdmin(s.UpdateAffiliate, s))

	// Volunteer event management. Admin-created events are approved on creation,
	// so these mint codes and reserve the faucet allocation immediately.
	r.Get("/admin/volunteer-events", withAdmin(s.AdminListVolunteerEvents, s))
	r.Post("/admin/volunteer-events", withAdmin(s.AdminCreateVolunteerEvent, s))
	r.Put("/admin/volunteer-events/{id}", withAdmin(s.AdminUpdateVolunteerEvent, s))
	r.Post("/admin/volunteer-events/{id}/approve", withAdmin(s.AdminApproveVolunteerEvent, s))
	r.Post("/admin/volunteer-events/{id}/edit/approve", withAdmin(s.AdminApproveVolunteerEventEdit, s))
	r.Post("/admin/volunteer-events/{id}/edit/reject", withAdmin(s.AdminRejectVolunteerEventEdit, s))
	r.Post("/admin/volunteer-events/{id}/reject", withAdmin(s.AdminRejectVolunteerEvent, s))
	r.Post("/admin/volunteer-events/{id}/reopen", withAdmin(s.AdminReopenVolunteerEvent, s))
	r.Get("/admin/volunteer-events/{id}/codes.csv", withAdmin(s.AdminDownloadVolunteerEventCodes, s))
	// JSON for the printable-card export, CSV for a spreadsheet. Same codes,
	// same organization scoping — see loadVolunteerEventCodes.
	r.Get("/admin/volunteer-events/{id}/codes", withAdmin(s.AdminGetVolunteerEventCodes, s))
	r.Post("/admin/volunteer-events/{id}/cancel", withAdmin(s.AdminCancelVolunteerEvent, s))
	r.Post("/admin/volunteer-events/{id}/blast", withAdmin(s.AdminSendEventBlast, s))
	// Who is signed up and which required waivers each has signed; and an
	// email to everyone still missing one. See docs/features/event-waivers.md.
	r.Get("/admin/volunteer-events/{id}/signups", withAdmin(s.AdminGetVolunteerEventRoster, s))
	r.Post("/admin/volunteer-events/{id}/waivers/remind", withAdmin(s.AdminRemindVolunteerWaivers, s))
	r.Post("/admin/volunteer-events/{id}/blast/preview", withAdmin(s.PreviewEventBlast, s))
	r.Post("/admin/volunteer-events/{id}/blast/images", withAdmin(s.UploadEventBlastImage, s))
	r.Post("/admin/volunteer-events/{id}/photos", withAdmin(s.AdminUploadVolunteerEventPhoto, s))
	r.Delete("/admin/volunteer-events/photos/{photo_id}", withAdmin(s.AdminDeleteVolunteerEventPhoto, s))

	// Partner carousel shown on the public marketing site.
	// The survey library: every organization's surveys, and SFLuv's own.
	r.Get("/admin/surveys", withAdmin(s.AdminListSurveys, s))
	r.Post("/admin/surveys", withAdmin(s.AdminCreateSurvey, s))
	r.Get("/admin/surveys/{id}", withAdmin(s.AdminGetSurvey, s))
	r.Put("/admin/surveys/{id}", withAdmin(s.AdminUpdateSurvey, s))
	r.Post("/admin/surveys/{id}/archive", withAdmin(s.AdminArchiveSurvey, s))
	r.Post("/admin/surveys/{id}/bonus-review", withAdmin(s.AdminReviewSurveyBonus, s))
	r.Get("/admin/surveys/{id}/responses", withAdmin(s.AdminSurveyResponses, s))
	r.Get("/admin/surveys/{id}/responses.csv", withAdmin(s.AdminSurveyResponsesCSV, s))

	r.Get("/admin/partners", withAdmin(s.AdminGetPartners, s))
	r.Post("/admin/partners", withAdmin(s.AdminCreatePartner, s))
	r.Put("/admin/partners/order", withAdmin(s.AdminReorderPartners, s))
	r.Put("/admin/partners/{id}", withAdmin(s.AdminUpdatePartner, s))
	r.Delete("/admin/partners/{id}", withAdmin(s.AdminDeletePartner, s))
	r.Post("/admin/partners/{id}/logo", withAdmin(s.AdminUploadPartnerLogo, s))
}

// AddPartnerRoutes exposes the partner carousel publicly. Same data every
// visitor already sees rendered on sfluv.org, so it needs no auth — and the
// marketing site fetches it server-side at build/ISR time.
func AddPartnerRoutes(r *chi.Mux, s *handlers.AppService) {
	r.Get("/partners", s.GetPublicPartners)
	r.Get("/partners/{id}/logo", s.GetPartnerLogo)
}

func AddAffiliateRoutes(r *chi.Mux, s *handlers.BotService, a *handlers.AppService) {
	r.Post("/affiliates/request", withActiveAuth(a.RequestAffiliateStatus, a))
	r.Put("/affiliates/logo", withCapability(structs.CapAffiliateProfileManage, a.UpdateAffiliateLogo, a))
	// Volunteer events are request-only for affiliates: approval is what commits
	// faucet funds, so an affiliate can never mint codes on their own.
	r.Post("/affiliates/volunteer-events", withCapability(structs.CapAffiliateEventsManage, a.AffiliateRequestVolunteerEvent, a))
	r.Get("/affiliates/volunteer-events", withCapability(structs.CapAffiliateEventsView, a.AffiliateListVolunteerEvents, a))
	// Organizers still need their codes to print, even though they can no longer
	// create events unilaterally. Scoped to their own organization inside the
	// handler — these codes are bearer tokens for faucet funds.
	r.Get("/affiliates/volunteer-events/{id}/codes.csv", withCapability(structs.CapAffiliateCodesDownload, a.AffiliateDownloadVolunteerEventCodes, a))
	r.Get("/affiliates/volunteer-events/{id}/codes", withCapability(structs.CapAffiliateCodesDownload, a.AffiliateGetVolunteerEventCodes, a))
	r.Put("/affiliates/volunteer-events/{id}", withCapability(structs.CapAffiliateEventsManage, a.AffiliateUpdateVolunteerEvent, a))
	r.Post("/affiliates/volunteer-events/{id}/blast", withCapability(structs.CapAffiliateVolunteersMsg, a.AffiliateSendEventBlast, a))
	r.Post("/affiliates/volunteer-events/{id}/blast/preview", withCapability(structs.CapAffiliateVolunteersMsg, a.PreviewEventBlast, a))
	r.Post("/affiliates/volunteer-events/{id}/blast/images", withCapability(structs.CapAffiliateVolunteersMsg, a.UploadEventBlastImage, a))

	// The survey library, scoped to the affiliate's organization.
	r.Get("/affiliates/surveys", withCapability(structs.CapAffiliateEventsView, a.AffiliateListSurveys, a))
	r.Post("/affiliates/surveys", withCapability(structs.CapAffiliateEventsManage, a.AffiliateCreateSurvey, a))
	r.Get("/affiliates/surveys/{id}", withCapability(structs.CapAffiliateEventsView, a.AffiliateGetSurvey, a))
	r.Put("/affiliates/surveys/{id}", withCapability(structs.CapAffiliateEventsManage, a.AffiliateUpdateSurvey, a))
	r.Post("/affiliates/surveys/{id}/archive", withCapability(structs.CapAffiliateEventsManage, a.AffiliateArchiveSurvey, a))
	r.Get("/affiliates/surveys/{id}/responses", withCapability(structs.CapAffiliateEventsView, a.AffiliateSurveyResponses, a))
	r.Get("/affiliates/surveys/{id}/responses.csv", withCapability(structs.CapAffiliateEventsView, a.AffiliateSurveyResponsesCSV, a))
	r.Get("/affiliates/volunteer-events/{id}/survey", withCapability(structs.CapAffiliateEventsView, a.AffiliateGetEventSurveyLink, a))
	r.Put("/affiliates/volunteer-events/{id}/survey", withCapability(structs.CapAffiliateEventsManage, a.AffiliateAttachEventSurvey, a))

	r.Get("/affiliates/{user_id}", withCapability(structs.CapAffiliateEventsView, a.GetAffiliate, a))
}

func AddWorkflowRoutes(r *chi.Mux, s *handlers.BotService, a *handlers.AppService) {
	r.Post("/proposers/request", withActiveAuth(a.RequestProposerStatus, a))
	r.Post("/improvers/request", withActiveAuth(a.RequestImproverStatus, a))
	r.Post("/issuers/request", withActiveAuth(a.RequestIssuerStatus, a))
	r.Post("/supervisors/request", withActiveAuth(a.RequestSupervisorStatus, a))
	r.Get("/supervisors/approved", withActiveAuth(a.GetApprovedSupervisors, a))
	r.Get("/credentials/types", withActiveAuth(a.GetCredentialTypes, a))
	r.Get("/issuers/users/by-address/{address}", withCapability(structs.CapIssuerCredentialsView, a.GetUserByAddress, a))

	r.Get("/proposers/workflow-templates", withCapability(structs.CapProposerWorkflowsView, a.GetProposerWorkflowTemplates, a))
	r.Post("/proposers/workflow-templates", withCapability(structs.CapProposerTemplatesManage, a.CreateProposerWorkflowTemplate, a))
	r.Delete("/proposers/workflow-templates/{template_id}", withCapability(structs.CapProposerTemplatesManage, a.DeleteProposerWorkflowTemplate, a))
	r.Post("/proposers/workflows", withCapability(structs.CapProposerWorkflowsCreate, a.CreateWorkflow, a))
	r.Get("/proposers/workflows", withCapability(structs.CapProposerWorkflowsView, a.GetProposerWorkflows, a))
	r.Get("/proposers/workflow-deletion-proposals", withCapability(structs.CapProposerWorkflowsView, a.GetProposerWorkflowDeletionProposals, a))
	r.Get("/proposers/workflows/{workflow_id}", withCapability(structs.CapProposerWorkflowsView, a.GetProposerWorkflow, a))
	r.Post("/proposers/workflows/{workflow_id}/edit-proposals", withCapability(structs.CapProposerWorkflowsPropose, a.ProposeWorkflowEdit, a))
	r.Delete("/proposers/workflows/{workflow_id}", withCapability(structs.CapProposerWorkflowsPropose, a.DeleteProposerWorkflow, a))
	r.Post("/proposers/workflow-deletion-proposals", withCapability(structs.CapProposerWorkflowsPropose, a.ProposeWorkflowDeletion, a))

	r.Get("/improvers/workflows", withImprover(a.GetImproverWorkflows, a))
	r.Get("/improvers/unpaid-workflows", withImprover(a.GetImproverUnpaidWorkflows, a))
	// The feed is no longer improver-only. It filters on assignment anyway
	// (assigned_improver_id / manager_improver_id), so a non-improver simply
	// gets no workflow rows — the role gate was access control, not
	// correctness. Opening it is what lets a volunteer see that they owe a W-9.
	//
	// The old paths stay as aliases so no shipped client breaks.
	r.Get("/notifications", withActiveAuth(a.GetImproverNotifications, a))
	r.Post("/notifications/seen", withActiveAuth(a.MarkImproverNotificationsSeen, a))
	r.Get("/improvers/notifications", withActiveAuth(a.GetImproverNotifications, a))
	r.Post("/improvers/notifications/seen", withActiveAuth(a.MarkImproverNotificationsSeen, a))
	r.Put("/improvers/primary-rewards-account", withImprover(a.UpdateImproverPrimaryRewardsAccount, a))
	r.Get("/improvers/credential-requests", withImprover(a.GetImproverCredentialRequests, a))
	r.Post("/improvers/credential-requests", withImprover(a.CreateImproverCredentialRequest, a))
	r.Get("/improvers/workflows/absence-periods", withImprover(a.GetImproverAbsencePeriods, a))
	r.Post("/improvers/workflows/absence-periods", withImprover(a.CreateImproverAbsencePeriod, a))
	r.Put("/improvers/workflows/absence-periods/{absence_id}", withImprover(a.UpdateImproverAbsencePeriod, a))
	r.Delete("/improvers/workflows/absence-periods/{absence_id}", withImprover(a.DeleteImproverAbsencePeriod, a))
	r.Post("/improvers/workflow-series/unclaim", withImprover(a.UnclaimImproverWorkflowSeries, a))
	r.Post("/improvers/workflows/{workflow_id}/steps/{step_id}/claim", withImprover(a.ClaimWorkflowStep, a))
	r.Post("/improvers/workflows/{workflow_id}/steps/{step_id}/start", withImprover(a.StartWorkflowStep, a))
	r.Post("/improvers/workflows/{workflow_id}/steps/{step_id}/photos", withImprover(a.UploadWorkflowStepPhoto, a))
	r.Post("/improvers/workflows/{workflow_id}/steps/{step_id}/complete", withImprover(a.CompleteWorkflowStep, a))
	r.Post("/improvers/workflows/{workflow_id}/steps/{step_id}/payout-request", withImprover(a.RequestWorkflowStepPayoutRetry, a))

	r.Get("/supervisors/workflows", withCapability(structs.CapSupervisorWorkflowsView, a.GetSupervisorWorkflows, a))
	// Same capability as the list above: the export is those rows in a file.
	r.Post("/supervisors/workflows/export", withCapability(structs.CapSupervisorWorkflowsView, a.ExportSupervisorWorkflowData, a))

	r.Get("/admin/proposers", withAdmin(a.GetProposers, a))
	r.Put("/admin/proposers", withAdmin(a.UpdateProposer, a))
	r.Get("/admin/improvers", withAdmin(a.GetImprovers, a))
	r.Put("/admin/improvers", withAdmin(a.UpdateImprover, a))
	r.Get("/admin/supervisors", withAdmin(a.GetSupervisors, a))
	r.Put("/admin/supervisors", withAdmin(a.UpdateSupervisor, a))
	r.Get("/admin/issuers", withAdmin(a.GetIssuers, a))
	// Per-user issuer credential scopes are owned by organizations now
	// (organization_issuer_scopes + syncMemberIssuerScopesTx). The legacy
	// full-replace writer (SetIssuerScopes) blind-deletes by issuer_id, which
	// would wipe org-derived rows, so its route is retired — issuance settings
	// are managed via PUT /admin/organizations/issuer-scopes.
	r.Get("/admin/issuer-requests", withAdmin(a.GetIssuerRequests, a))
	r.Put("/admin/issuer-requests", withAdmin(a.UpdateIssuerRequest, a))
	r.Get("/admin/credential-types", withAdmin(a.GetAdminCredentialTypes, a))
	r.Post("/admin/credential-types", withAdmin(a.CreateAdminCredentialType, a))
	r.Put("/admin/credential-types/{value}", withAdmin(a.UpdateAdminCredentialType, a))
	r.Delete("/admin/credential-types/{value}", withAdmin(a.DeleteAdminCredentialType, a))
	r.Post("/admin/workflow-templates/default", withAdmin(a.CreateDefaultWorkflowTemplate, a))
	r.Get("/admin/workflows", withAdmin(a.GetAdminWorkflows, a))
	r.Get("/admin/workflow-series/{series_id}/claimants", withAdmin(a.GetAdminWorkflowSeriesClaimants, a))
	r.Post("/admin/workflow-series/{series_id}/revoke-claim", withAdmin(a.RevokeAdminWorkflowSeriesImproverClaim, a))
	r.Post("/admin/workflows/{workflow_id}/force-approve", withAdmin(a.AdminForceApproveWorkflow, a))
	r.Post("/admin/workflow-edit-proposals/{proposal_id}/force-approve", withAdmin(a.AdminForceApproveWorkflowEditProposal, a))
	r.Post("/admin/workflow-deletion-proposals/{proposal_id}/force-approve", withAdmin(a.AdminForceApproveWorkflowDeletionProposal, a))
	r.Post("/admin/workflows/{workflow_id}/payout-lock-resolution", withAdmin(a.ResolveAdminWorkflowPayoutLock, a))

	r.Get("/voters/workflows", withVoter(a.GetVoterWorkflows, a))
	r.Get("/voters/workflows/{workflow_id}", withVoter(a.GetVoterWorkflow, a))
	r.Get("/voters/workflow-edit-proposals", withVoter(a.GetVoterWorkflowEditProposals, a))
	r.Get("/voters/workflow-deletion-proposals", withVoter(a.GetVoterWorkflowDeletionProposals, a))
	r.Post("/voters/workflow-deletion-proposals", withVoter(a.ProposeWorkflowDeletion, a))
	r.Get("/workflows/active", withActiveAuth(a.GetActiveWorkflows, a))
	r.Get("/workflows/{workflow_id}", withActiveAuth(a.GetWorkflow, a))
	r.Get("/workflow-photos/public/{photo_id}", a.GetPublicWorkflowPhoto)
	r.Get("/workflow-photos/{photo_id}", withActiveAuth(a.GetWorkflowPhoto, a))
	r.Post("/workflows/{workflow_id}/votes", withVoter(a.VoteWorkflow, a))
	r.Post("/workflow-edit-proposals/{proposal_id}/votes", withVoter(a.VoteWorkflowEditProposal, a))
	r.Post("/workflow-deletion-proposals/{proposal_id}/votes", withVoter(a.VoteWorkflowDeletionProposal, a))

	r.Get("/issuers/scopes", withCapability(structs.CapIssuerCredentialsView, a.GetMyIssuerScopes, a))
	r.Get("/issuers/credential-requests", withCapability(structs.CapIssuerCredentialsView, a.GetIssuerCredentialRequests, a))
	r.Post("/issuers/credential-requests/{request_id}/decision", withCapability(structs.CapIssuerCredentialsIssue, a.DecideIssuerCredentialRequest, a))
	r.Post("/issuers/credentials", withCapability(structs.CapIssuerCredentialsIssue, a.IssueCredential, a))
	r.Delete("/issuers/credentials", withCapability(structs.CapIssuerCredentialsRevoke, a.RevokeCredential, a))
	r.Get("/issuers/credentials/{user_id}", withCapability(structs.CapIssuerCredentialsView, a.GetIssuerUserCredentials, a))
}

func AddWalletRoutes(r *chi.Mux, s *handlers.AppService) {
	r.Get("/wallets", withActiveAuth(s.GetWalletsByUser, s))
	r.Get("/wallets/lookup/{address}", withActiveAuth(s.LookupWalletOwnerByAddress, s))
	r.Post("/wallets", withActiveAuth(s.AddWallet, s))
	r.Put("/wallets", withActiveAuth(s.UpdateWallet, s))
}

func AddLocationRoutes(r *chi.Mux, s *handlers.AppService) {
	r.Post("/locations", withActiveAuth(s.AddLocation, s))
	r.Get("/locations/{id}", s.GetLocation)
	r.Get("/locations", s.GetLocations)
	r.Get("/locations/user", withActiveAuth(s.GetLocationsByUser, s))
	r.Put("/locations", withActiveAuth(s.UpdateLocation, s))
	r.Delete("/locations/{id}", withActiveAuth(s.CancelLocationApplication, s))
	r.Put("/locations/{id}/wallet-settings", withActiveAuth(s.UpdateLocationWalletSettings, s))
	// Unhooking a wallet is always a swap: the picker needs to know which of the
	// merchant's wallets are free, and the replacement is one atomic call.
	r.Get("/locations/{id}/assignable-wallets", withActiveAuth(s.GetAssignableWallets, s))
	r.Put("/locations/{id}/wallets/{role}", withActiveAuth(s.ReplaceLocationWallet, s))
	r.Put("/locations/{id}/google-place", withActiveAuth(s.UpdateLocationGooglePlace, s))
	r.Put("/locations/{id}/hours", withActiveAuth(s.UpdateLocationHours, s))

	// The map is public on the app, the mobile client and the marketing site,
	// so the icon it draws has to be fetchable without a token. Writes stay
	// behind ownership (or admin) checks in the handler.
	r.Get("/locations/{id}/icon", s.GetLocationIcon)
	r.Post("/locations/{id}/icon", withActiveAuth(s.UploadLocationIcon, s))
	r.Delete("/locations/{id}/icon", withActiveAuth(s.DeleteLocationIcon, s))

	// The storefront photo is public on the same three surfaces, under the same
	// ownership rules for writes.
	r.Get("/locations/{id}/photo", s.GetLocationPhoto)
	r.Post("/locations/{id}/photo", withActiveAuth(s.UploadLocationPhoto, s))
	r.Delete("/locations/{id}/photo", withActiveAuth(s.DeleteLocationPhoto, s))
}

func AddContactRoutes(r *chi.Mux, s *handlers.AppService) {
	r.Post("/contacts", withActiveAuth(s.NewContact, s))
	r.Get("/contacts", withActiveAuth(s.GetContacts, s))
	r.Put("/contacts", withActiveAuth(s.UpdateContact, s))
	r.Delete("/contacts", withActiveAuth(s.DeleteContact, s))

	// The contact card: one contact's details, notes and picture. Everything
	// here is private to the contact's owner — see app_contact_detail.go.
	r.Get("/contacts/{id}", withActiveAuth(s.GetContactDetail, s))
	r.Patch("/contacts/{id}", withActiveAuth(s.PatchContactDetail, s))
	r.Put("/contacts/{id}/avatar", withActiveAuth(s.PutContactAvatar, s))
	r.Get("/contacts/{id}/avatar", withActiveAuth(s.GetContactAvatar, s))
	r.Delete("/contacts/{id}/avatar", withActiveAuth(s.DeleteContactAvatar, s))
}

func AddMerchantModeRoutes(r *chi.Mux, s *handlers.AppService) {
	r.Get("/merchant-mode/status", withActiveAuth(s.GetMerchantModeStatus, s))
	r.Get("/merchant-mode/today", withActiveAuth(s.GetMerchantToday, s))
	r.Get("/merchant-mode/devices", withActiveAuth(s.ListMerchantModeDevices, s))
	// Shops this merchant can put a device to work at — backs the picker on
	// enable and the location toggle on the till.
	r.Get("/merchant-mode/locations", withActiveAuth(s.ListMerchantModeLocations, s))
	r.Patch("/merchant-mode/devices/{device_id}", withActiveAuth(s.UpdateMerchantModeDevice, s))
	r.Post("/merchant-mode/pin", withActiveAuth(s.SetMerchantModePIN, s))
	r.Post("/merchant-mode/pin/help", withActiveAuth(s.RequestMerchantModePINHelp, s))
	r.Post("/merchant-mode/enable", withActiveAuth(s.EnableMerchantMode, s))
	r.Post("/merchant-mode/disable", withActiveAuth(s.DisableMerchantMode, s))
}

func AddPonderRoutes(r *chi.Mux, s *handlers.AppService, p *handlers.PonderService) {
	r.Post("/ponder", withActiveAuth(s.AddPonderMerchantSubscription, s))
	r.Get("/ponder", withActiveAuth(s.GetPonderSubscriptions, s))
	r.Delete("/ponder", withActiveAuth(s.DeletePonderMerchantSubscription, s))
	r.Get("/ponder/push", withActiveAuth(s.GetPonderPushSubscriptions, s))
	r.Put("/ponder/push", withActiveAuth(s.SyncPonderPushSubscriptions, s))
	r.Delete("/ponder/push", withActiveAuth(s.DeletePonderPushSubscription, s))
	r.Get("/ponder/callback", s.PonderPingCallback)
	r.Post("/ponder/callback", s.PonderHookHandler)
	r.Get("/transactions", p.GetTransactionHistory)
	r.Post("/transactions/memo", withActiveAuth(p.UpsertTransactionMemo, s))
	r.Get("/transactions/balance", withActiveAuth(p.GetBalanceAtTimestamp, s))
	r.Get("/admin/analytics/dashboard", withAdmin(p.GetAdminAnalyticsDashboard, s))
}

func AddW9Routes(r *chi.Mux, s *handlers.AppService) {
	// The old surface is gone. POST /w9/submit was unauthenticated, so anyone
	// could file a submission for any wallet with any email — and that email
	// then received the approval notice. There is no approve/reject here either:
	// the vendor validates the form, so an admin eyeballing a wallet address
	// added delay without adding assurance.
	r.Get("/w9/status", withActiveAuth(s.GetW9Status, s))
	r.Post("/w9/start", withActiveAuth(s.StartW9, s))
	r.Post("/w9/tier/{tier}/ack", withActiveAuth(s.AcknowledgeW9Tier, s))

	// The vendor's Form W-9 Status Change callback.
	//
	// Outside withAuth because there is no session behind a machine-to-machine
	// delivery, but not unauthenticated: the handler refuses anything whose
	// HMAC does not verify before it reads a byte of the body. A provider that
	// does not sign its callbacks makes this a 404.
	//
	// Completion is still discovered by the maintenance sweep as well. That is
	// the backstop for a delivery lost past all nine of the vendor's retries,
	// which nothing else would ever tell us about.
	r.Post("/w9/webhook/taxbandits", s.ReceiveW9Webhook)

	// Where the vendor drops somebody after they submit the form. Public and
	// carries no identifiers: it is reached in whatever browser they had open,
	// and the URL can end up in history or a referrer.
	r.Get("/w9/complete", s.ServeW9CompletePage)

	// The local stand-in for the vendor's hosted form, mounted only when the
	// fake provider is selected. It is what makes an end-to-end run possible on
	// a laptop, deep link included.
	if handlers.FakeW9FormEnabled() {
		r.Get("/w9/fake/form/{request_id}", s.ServeFakeW9Form)
		r.Post("/w9/fake/form/{request_id}", s.ServeFakeW9Form)
		// Lets the reset script clear what the stand-in is holding in memory,
		// which no amount of deleting database rows can reach.
		r.Post("/w9/fake/forget", withAdmin(s.ForgetFakeW9, s))
	}

	r.Post("/admin/w9/precheck", withAdmin(s.PrecheckW9ForRecipient, s))
	r.Get("/admin/w9/overview", withAdmin(s.GetW9AdminOverview, s))
	// Year-end 1099-NEC data. Reachable now so it is not discovered in January.
	r.Get("/admin/w9/1099", withAdmin(s.Get1099Report, s))
	r.Post("/admin/w9/{user_id}/clear", withAdmin(s.ClearW9Filing, s))
	r.Post("/admin/w9/{user_id}/resend", withAdmin(s.ResendW9Request, s))
	r.Get("/admin/w9/{user_id}/status", withAdmin(s.GetW9StatusForUser, s))
	r.Post("/admin/w9/{user_id}/request", withAdmin(s.RequestW9FromUser, s))
}

func AddUnwrapRoutes(r *chi.Mux, s *handlers.AppService) {
	r.Post("/unwrap/eligibility", withActiveAuth(s.CheckUnwrapEligibility, s))
	r.Post("/unwrap/record", withActiveAuth(s.RecordUnwrap, s))
	r.Get("/unwrap/history", withActiveAuth(s.GetUnwrapHistory, s))
}

// Merchant bank payouts. Merchants verify with Bridge, connect a bank through
// Plaid, and get a liquidation address per location — all from settings. The
// manual address override is admin-only; merchants never type a destination.
func AddMerchantPayoutRoutes(r *chi.Mux, s *handlers.AppService) {
	r.Get("/merchant/payout/status", withActiveAuth(s.GetMerchantPayoutStatus, s))
	r.Post("/merchant/payout/kyb-link", withActiveAuth(s.RequestMerchantKYBLink, s))
	r.Post("/merchant/payout/tos-link", withActiveAuth(s.RequestMerchantTOSLink, s))
	r.Post("/merchant/payout/plaid/link-token", withActiveAuth(s.CreateMerchantPlaidLinkToken, s))
	r.Post("/merchant/payout/plaid/exchange", withActiveAuth(s.CompleteMerchantPlaidLink, s))
	r.Post("/merchant/payout/provision", withActiveAuth(s.ProvisionMerchantLiquidationAddresses, s))
	r.Put("/locations/{id}/payout-bank", withActiveAuth(s.SetLocationPayoutBank, s))

	// A location's own transaction history, and the refunds taken against it.
	// Guarded by location ownership inside each handler rather than by role: a
	// merchant may read one shop's money, not every shop's.
	r.Get("/locations/{id}/transactions", withActiveAuth(s.GetLocationTransactions, s))
	r.Get("/locations/{id}/refundability", withActiveAuth(s.GetRefundability, s))
	r.Post("/locations/{id}/refunds", withActiveAuth(s.RecordRefund, s))

	r.Get("/admin/merchant-payouts", withAdmin(s.AdminListMerchantPayouts, s))
	r.Post("/admin/merchant-payouts/attach-customer", withAdmin(s.AdminAttachBridgeCustomer, s))
	r.Put("/admin/locations/{id}/liquidation-address", withAdmin(s.AdminSetLocationLiquidationAddress, s))

	// Signed by Bridge per delivery; verified before the body is read.
	r.Post("/bridge/webhook", s.ReceiveBridgeWebhook)
}

func withAuth(handlerFunc http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Context().Value("userDid").(string); !ok {
			w.WriteHeader(http.StatusForbidden)
			return
		}

		handlerFunc(w, r)
	}
}

func userDidFromContext(r *http.Request) (string, bool) {
	id, ok := r.Context().Value("userDid").(string)
	if !ok {
		return "", false
	}

	return id, true
}

func writePolicyRequired(w http.ResponseWriter) {
	w.Header().Set("X-SFLUV-Auth-Reason", structs.AuthReasonPrivacyPolicyRequired)
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write([]byte(structs.AuthReasonPrivacyPolicyRequired))
}

// merchantOnboardingChecker is the single question the read-only gate asks.
//
// It is an interface rather than *handlers.AppService because the gated state
// cannot be produced from real data: every merchant account in production
// finished onboarding before the gate existed, so the tests have to construct
// somebody who is behind it.
type merchantOnboardingChecker interface {
	MerchantOnboardingRequired(ctx context.Context, userId string) bool
}

func writeMerchantOnboardingRequired(w http.ResponseWriter) {
	w.Header().Set("X-SFLUV-Auth-Reason", structs.AuthReasonMerchantOnboardingRequired)
	// JSON, unlike the privacy-policy refusal above it, because GetUserBootstrap
	// re-dispatches handlers through an httptest recorder and drops any body
	// that does not parse — a plain-text reason reaches that client as a bare
	// status code with nothing to explain it.
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"reason": structs.AuthReasonMerchantOnboardingRequired,
		"error":  "List your business to finish setting up your merchant account.",
	})
}

// merchantOnboardingOpenRoutes are the writes a gated merchant must still be
// able to make. Each one is either the act that clears the gate or the way out
// of the app; anything else is a hole in it, so the list stays this short.
//
// POST /users and the policy acceptance are what write account_type in the
// first place, and the delete-account pair is what stops the gate from being a
// trap. Keyed by method as well as path because the difference between
// POST /locations and PUT /locations is the difference between listing your
// first shop and editing one — only the first belongs here.
var merchantOnboardingOpenRoutes = map[string]struct{}{
	"POST /locations":                   {},
	"POST /users":                       {},
	"POST /users/policies/accept":       {},
	"POST /users/delete-account":        {},
	"POST /users/delete-account/cancel": {},
	// Sign-in mirrors the Apple credential the deletion path later needs to
	// revoke with Apple. Refusing it would cost somebody a clean deletion for a
	// write they never asked to make.
	"POST /users/oauth/apple": {},
	// Registering a wallet is part of arriving, not of trading.
	//
	// The web client registers its Privy wallet on EVERY sign-in — _initWallets
	// posts any wallet the backend has no row for, and rethrows if that fails,
	// which makes _userLogin log the person straight back out. Gating it made
	// the gate unsatisfiable: a new merchant was signed out mid-signup, could
	// never reach the onboarding form, and so could never clear the gate. They
	// could not even delete the account, because that screen needs a session
	// they never got.
	//
	// A wallet row is a record of an address the person already controls. It
	// moves nothing, and a merchant needs one before a location can be paid
	// into anyway.
	"POST /wallets": {},
	// The companion write to POST /wallets, and gated it fails the same way:
	// the client designates its primary wallet on every sign-in and throws the
	// person out when the call refuses. Choosing which of your own registered
	// wallets is primary moves nothing either — it is part of arriving.
	"PUT /users/primary-wallet": {},
	// Saying "actually, this is a personal account" is the other way out of the
	// gate, and the one somebody who picked merchant by mistake needs. It is
	// refused on its own terms when a listing exists, so opening it here cannot
	// let anybody escape a gate they are genuinely behind.
	"PUT /users/account-type": {},
}

// merchantOnboardingGateAllows scopes the gate by method, not by a list of
// endpoints. An allowlist of routes is a list somebody forgets to extend, and
// the way that fails is a merchant quietly able to act.
func merchantOnboardingGateAllows(method string, path string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}

	trimmed := strings.TrimSuffix(path, "/")
	if trimmed == "" {
		trimmed = "/"
	}
	if _, open := merchantOnboardingOpenRoutes[method+" "+trimmed]; open {
		return true
	}

	// A prefix rather than a path: the client reads its configuration before it
	// knows anything at all, including whether it is gated.
	if trimmed == "/config" || strings.HasPrefix(trimmed, "/config/") {
		return true
	}

	// The temporary engine bridge. Exempt so that routing bundler traffic
	// through this backend stays behaviour-neutral: before the bridge, clients
	// posted user operations straight to the engine and this gate never saw
	// them. A gated merchant is already refused at the routes that authorize
	// the action; gating the transport as well would only turn a clear refusal
	// into a confusing bundler failure. Remove with the proxy.
	return trimmed == "/bundler" || strings.HasPrefix(trimmed, "/bundler/")
}

// merchantOnboardingGate holds a merchant who has not listed a shop yet to
// reads. They are meant to be able to open the app and look around — the map
// is most of what SFLUV is — so this refuses actions rather than access.
//
// It is mounted on the mux rather than folded into requireAcceptedAuthedUser
// because the withAuth-only routes mutate too, and the gate has to mean the
// same thing everywhere. A request with no identified caller passes through
// untouched: whatever authorizes those is not this.
func merchantOnboardingGate(check merchantOnboardingChecker) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if check == nil || merchantOnboardingGateAllows(r.Method, r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}

			id, ok := userDidFromContext(r)
			if !ok {
				next.ServeHTTP(w, r)
				return
			}

			if !check.MerchantOnboardingRequired(r.Context(), id) {
				next.ServeHTTP(w, r)
				return
			}

			writeMerchantOnboardingRequired(w)
		})
	}
}

// AddSiteRoutes mounts the admin-editable parts of the public site and Forms
// and Waivers. The first group is public (the same content any visitor sees);
// the second is for editors. See docs/features/website-editing-and-forms.md.
func AddSiteRoutes(r *chi.Mux, s *handlers.AppService) {
	r.Get("/site/spotlight", s.GetPublicSpotlight)
	r.Get("/site/resources", s.GetPublicResources)
	r.Get("/site/financials", s.GetPublicFinancials)
	r.Get("/site/files/{id}/{filename}", s.GetSiteFile)
	r.Get("/site/forms", s.GetPublicForms)
	r.Get("/site/forms/{slug}", s.GetPublicForm)
	r.Post("/site/forms/{slug}/sign", s.PostSignForm)
	r.Get("/site/past-events", s.GetPublicPastEvents)
	r.Get("/site/past-events/{slug}", s.GetPublicPastEvent)
	r.Get("/site/event-galleries/{event_id}", s.GetPublicEventGallery)

	// Anyone signed in may ask what they can edit; the answer is just "nothing".
	r.Get("/admin/site/me", withActiveAuth(s.GetSiteCapabilities, s))
	r.Get("/admin/site/activity", withSiteEditor("", s.GetSiteActivity, s))
	r.Post("/admin/site/files", withSiteEditor("", s.UploadSiteFile, s))

	banner, financials, forms, pastEvents := structs.SiteCapabilityBanner, structs.SiteCapabilityFinancials, structs.SiteCapabilityForms, structs.SiteCapabilityPastEvents

	liveEvents := structs.SiteCapabilityLiveEvents
	r.Get("/admin/site/live-events", withSiteEditor(liveEvents, s.GetAdminLiveEvents, s))
	r.Post("/admin/site/live-events/{id}/photos", withSiteEditor(liveEvents, s.PostAdminLiveEventPhoto, s))
	r.Put("/admin/site/live-events/{id}/photos/order", withSiteEditor(liveEvents, s.PutAdminLiveEventPhotoOrder, s))
	r.Delete("/admin/site/live-events/{id}/photos/{photoId}", withSiteEditor(liveEvents, s.DeleteAdminLiveEventPhoto, s))
	r.Post("/admin/site/live-events/{id}/gallery", withSiteEditor(liveEvents, s.PostAdminLiveEventGallery, s))
	r.Post("/admin/site/live-events/{id}/gallery/photos", withSiteEditor(liveEvents, s.PostAdminLiveEventGalleryPhotos, s))
	r.Put("/admin/site/live-events/{id}/gallery/photos/order", withSiteEditor(liveEvents, s.PutAdminLiveEventGalleryPhotoOrder, s))
	r.Put("/admin/site/live-events/{id}/gallery/photos/{photoId}", withSiteEditor(liveEvents, s.PutAdminLiveEventGalleryPhoto, s))
	r.Delete("/admin/site/live-events/{id}/gallery/photos/{photoId}", withSiteEditor(liveEvents, s.DeleteAdminLiveEventGalleryPhoto, s))

	r.Get("/admin/site/past-events", withSiteEditor(pastEvents, s.GetAdminPastEvents, s))
	r.Post("/admin/site/past-events", withSiteEditor(pastEvents, s.PostAdminPastEvent, s))
	r.Put("/admin/site/past-events/{id}", withSiteEditor(pastEvents, s.PutAdminPastEvent, s))
	r.Delete("/admin/site/past-events/{id}", withSiteEditor(pastEvents, s.DeleteAdminPastEvent, s))
	r.Post("/admin/site/past-events/{id}/restore", withSiteEditor(pastEvents, s.RestoreAdminPastEvent, s))
	r.Post("/admin/site/past-events/{id}/photos", withSiteEditor(pastEvents, s.PostAdminPastEventPhotos, s))
	r.Put("/admin/site/past-events/{id}/photos/order", withSiteEditor(pastEvents, s.PutAdminPastEventPhotoOrder, s))
	r.Put("/admin/site/past-events/{id}/photos/{photoId}", withSiteEditor(pastEvents, s.PutAdminPastEventPhoto, s))
	r.Delete("/admin/site/past-events/{id}/photos/{photoId}", withSiteEditor(pastEvents, s.DeleteAdminPastEventPhoto, s))

	r.Get("/admin/site/spotlight", withSiteEditor(banner, s.GetAdminSpotlight, s))
	r.Put("/admin/site/spotlight", withSiteEditor(banner, s.PutAdminSpotlight, s))
	r.Post("/admin/site/spotlight/restore", withSiteEditor(banner, s.RestoreAdminSpotlight, s))

	resources := structs.SiteCapabilityResources
	r.Get("/admin/site/resources", withSiteEditor(resources, s.GetAdminResources, s))
	r.Put("/admin/site/resources", withSiteEditor(resources, s.PutAdminResources, s))
	r.Post("/admin/site/resources/restore", withSiteEditor(resources, s.RestoreAdminResources, s))

	r.Get("/admin/site/financials", withSiteEditor(financials, s.GetAdminFinancials, s))
	r.Post("/admin/site/financials", withSiteEditor(financials, s.PostAdminFinancial, s))
	r.Put("/admin/site/financials/{id}", withSiteEditor(financials, s.PutAdminFinancial, s))
	r.Delete("/admin/site/financials/{id}", withSiteEditor(financials, s.DeleteAdminFinancial, s))
	r.Post("/admin/site/financials/{id}/restore", withSiteEditor(financials, s.RestoreAdminFinancial, s))

	r.Get("/admin/site/forms", withSiteEditor(forms, s.GetAdminForms, s))
	r.Post("/admin/site/forms", withSiteEditor(forms, s.PostAdminForm, s))
	r.Get("/admin/site/forms/{id}", withSiteEditor(forms, s.GetAdminForm, s))
	r.Put("/admin/site/forms/{id}", withSiteEditor(forms, s.PutAdminForm, s))
	r.Post("/admin/site/forms/{id}/open", withSiteEditor(forms, s.PostAdminFormOpen, s))
	r.Post("/admin/site/forms/{id}/close", withSiteEditor(forms, s.PostAdminFormClose, s))
	r.Get("/admin/site/forms/{id}/signatures", withSiteEditor(forms, s.GetAdminFormSignatures, s))
	r.Get("/admin/site/forms/{id}/signatures.csv", withSiteEditor(forms, s.GetAdminFormSignaturesCSV, s))
	r.Get("/admin/site/signatures/{sid}", withSiteEditor(forms, s.GetAdminSignature, s))
	r.Post("/admin/site/signatures/{sid}/withdraw", withSiteEditor(forms, s.PostAdminSignatureWithdraw, s))
}

// withSiteEditor admits an admin, or anyone holding the credential for the
// named capability (empty = any of them). It mirrors withAdmin, including the
// X-Admin-Key path for scripted calls, so the two behave alike.
func withSiteEditor(capability string, handlerFunc http.HandlerFunc, s *handlers.AppService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if handlers.AdminKeyAccepted(r) {
			if _, ok := r.Context().Value("userDid").(string); !ok {
				adminId := s.GetFirstAdminId(r.Context())
				if adminId != "" {
					ctx := context.WithValue(r.Context(), "userDid", adminId)
					r = r.WithContext(ctx)
				}
			}
			handlerFunc(w, r)
			return
		}

		id, ok := requireAcceptedAuthedUser(w, r, s)
		if !ok {
			return
		}
		if !s.CanEditSite(r.Context(), id, capability) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		s.RecordAnalyticsUserActivity(r.Context(), id, r)
		handlerFunc(w, r)
	}
}

func requireAcceptedAuthedUser(w http.ResponseWriter, r *http.Request, s *handlers.AppService) (string, bool) {
	id, ok := userDidFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusForbidden)
		return "", false
	}

	if !s.UserIsActive(r.Context(), id) {
		w.WriteHeader(http.StatusForbidden)
		return "", false
	}

	if !s.UserHasAcceptedPrivacyPolicy(r.Context(), id) {
		writePolicyRequired(w)
		return "", false
	}

	return id, true
}

func withActiveAuth(handlerFunc http.HandlerFunc, s *handlers.AppService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := requireAcceptedAuthedUser(w, r, s)
		if !ok {
			return
		}
		s.RecordAnalyticsUserActivity(r.Context(), id, r)

		handlerFunc(w, r)
	}
}

func withAdmin(handlerFunc http.HandlerFunc, s *handlers.AppService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if handlers.AdminKeyAccepted(r) {
			if _, ok := r.Context().Value("userDid").(string); !ok {
				adminId := s.GetFirstAdminId(r.Context())
				if adminId != "" {
					ctx := context.WithValue(r.Context(), "userDid", adminId)
					r = r.WithContext(ctx)
				}
			}
			handlerFunc(w, r)
			return
		}

		id, ok := requireAcceptedAuthedUser(w, r, s)
		if !ok {
			return
		}
		isAdmin := s.IsAdmin(r.Context(), id)
		if !isAdmin {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		s.RecordAnalyticsUserActivity(r.Context(), id, r)

		handlerFunc(w, r)
	}
}

func withImprover(handlerFunc http.HandlerFunc, s *handlers.AppService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := requireAcceptedAuthedUser(w, r, s)
		if !ok {
			return
		}
		if s.IsAdmin(r.Context(), id) {
			handlerFunc(w, r)
			return
		}

		isImprover := s.IsImprover(r.Context(), id)
		if !isImprover {
			w.WriteHeader(http.StatusForbidden)
			return
		}

		handlerFunc(w, r)
	}
}

func withVoter(handlerFunc http.HandlerFunc, s *handlers.AppService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := requireAcceptedAuthedUser(w, r, s)
		if !ok {
			return
		}
		if s.IsAdmin(r.Context(), id) {
			handlerFunc(w, r)
			return
		}

		isVoter := s.IsVoter(r.Context(), id)
		if !isVoter {
			w.WriteHeader(http.StatusForbidden)
			return
		}

		handlerFunc(w, r)
	}
}

// withCapability is the fine-grained form of the role guards below: instead of
// "is this user an affiliate", it asks "may this user do this one thing".
//
// It is not a new gate. A member whose permissions_mode is "inherit" — which is
// every member until an org admin changes it — holds every capability of every
// role their organization is approved for, so this resolves true in exactly the
// cases the role guard it replaced resolved true. The org-level role approval
// is still checked underneath, so a capability cannot outlive its role.
func withCapability(capability string, handlerFunc http.HandlerFunc, s *handlers.AppService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := requireAcceptedAuthedUser(w, r, s)
		if !ok {
			return
		}
		if !s.HasOrgCapability(r.Context(), id, capability) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		handlerFunc(w, r)
	}
}

// AddBulletinRoutes registers the neighborhood Bulletin, direct messages, and
// their safety endpoints. Everything requires a signed-in user; the moderation
// queue requires an admin.
//
// The Bulletin and the messages are each behind their own beta feature, and the
// gate is here rather than only in the clients: a tab the app hides is still one
// HTTP call away from being used. withBulletinBeta and withChatBeta wrap the
// active-auth guard, so a caller must be signed in, accepted, AND hold the
// grant — checked against the database on every request, so a revoke takes
// effect immediately rather than at the next app launch.
//
// Deliberately not gated: profiles, user search, blocks and reports. Profiles
// and search are used by surfaces outside the beta, and blocking or reporting
// somebody must keep working for a person who has just been removed from the
// beta — taking away the ability to report is the opposite of what a safety
// control is for.
func AddBulletinRoutes(r *chi.Mux, a *handlers.AppService) {
	withBulletinBeta := func(handlerFunc http.HandlerFunc) http.HandlerFunc {
		return withActiveAuth(a.RequireBetaFeature(structs.BetaFeatureBulletin, handlerFunc), a)
	}
	withChatBeta := func(handlerFunc http.HandlerFunc) http.HandlerFunc {
		return withActiveAuth(a.RequireBetaFeature(structs.BetaFeatureChat, handlerFunc), a)
	}

	r.Get("/me/profile", withActiveAuth(a.GetMyProfile, a))
	r.Put("/me/profile", withActiveAuth(a.PutMyProfile, a))
	r.Get("/users/search", withActiveAuth(a.SearchUsers, a))
	r.Get("/users/{userId}/public", withActiveAuth(a.GetPublicUserProfile, a))

	r.Get("/bulletin/posts", withBulletinBeta(a.GetBulletinFeed))
	r.Post("/bulletin/posts", withBulletinBeta(a.CreateBulletinPost))
	r.Get("/bulletin/posts/mine", withBulletinBeta(a.GetMyBulletinPosts))
	r.Get("/bulletin/posts/{id}", withBulletinBeta(a.GetBulletinPost))
	r.Patch("/bulletin/posts/{id}", withBulletinBeta(a.UpdateBulletinPost))
	r.Delete("/bulletin/posts/{id}", withBulletinBeta(a.DeleteBulletinPost))
	r.Post("/bulletin/posts/{id}/photos", withBulletinBeta(a.UploadBulletinPhoto))
	r.Delete("/bulletin/posts/{id}/photos/{photoId}", withBulletinBeta(a.DeleteBulletinPhoto))
	r.Post("/bulletin/posts/{id}/feedback", withBulletinBeta(a.PostBulletinFeedback))
	r.Get("/bulletin/photos/{photoId}", withBulletinBeta(a.GetBulletinPhoto))

	r.Get("/me/conversations", withChatBeta(a.ListMyConversations))
	r.Get("/me/messaging-summary", withChatBeta(a.GetMessagingSummary))
	r.Post("/conversations", withChatBeta(a.StartConversation))
	r.Get("/conversations/{id}", withChatBeta(a.GetConversation))
	r.Get("/conversations/{id}/messages", withChatBeta(a.GetConversationMessages))
	r.Post("/conversations/{id}/messages", withChatBeta(a.SendConversationMessage))
	// Search within one thread: newest match first, paged with before like the
	// thread itself. Same membership check as the thread read.
	r.Get("/conversations/{id}/messages/search", withChatBeta(a.SearchConversationMessages))
	r.Post("/conversations/{id}/payments", withChatBeta(a.AttachConversationPayment))
	r.Post("/conversations/{id}/read", withChatBeta(a.MarkConversationRead))
	// "Delete for me" is archiving, which already restores the thread intact
	// when a new message arrives — see the 1.76 migration.
	r.Post("/conversations/{id}/archive", withChatBeta(a.ArchiveConversation))
	r.Post("/conversations/{id}/mute", withChatBeta(a.MuteConversation))
	// A soft delete that hides the thread from everybody. Any member may do it.
	r.Delete("/conversations/{id}", withChatBeta(a.DeleteConversationForEveryone))
	r.Post("/conversations/{id}/group/leave", withChatBeta(a.LeaveGroup))

	// Replies and reactions.
	r.Post("/conversations/{id}/messages/{messageId}/reactions", withChatBeta(a.ToggleMessageReaction))
	// Editing and deleting your own message. Both are sender-only; an admin
	// removing reported content goes through the moderation path, which hides
	// the message rather than leaving the tombstone these leave.
	r.Patch("/conversations/{id}/messages/{messageId}", withChatBeta(a.EditConversationMessage))
	r.Delete("/conversations/{id}/messages/{messageId}", withChatBeta(a.DeleteConversationMessage))

	// Attachments. The upload is multipart; the reference route is JSON for the
	// kinds that carry a pointer rather than bytes.
	//
	// NOTE for the object-storage migration: the upload and fetch routes here
	// are two of the twelve listed in docs/DB_FILE_STORAGE.md. Add any new one
	// to that document in the same commit.
	r.Post("/conversations/{id}/attachments", withChatBeta(a.UploadConversationAttachment))
	r.Post("/conversations/{id}/references", withChatBeta(a.AttachConversationReference))
	// Scrapes a URL's metadata without posting it, so the composer can show the
	// card before the message is sent. Same fetcher and same SSRF guards as the
	// reference route — see PreviewLink for what exposing it separately costs.
	r.Post("/link-preview", withChatBeta(a.PreviewLink))
	r.Get("/conversations/{id}/attachments/{attachmentId}", withChatBeta(a.GetConversationAttachment))
	r.Get("/conversations/{id}/files", withChatBeta(a.SearchConversationFiles))

	// Group chats.
	r.Post("/conversations/groups", withChatBeta(a.CreateGroupConversation))
	r.Patch("/conversations/{id}/group", withChatBeta(a.UpdateGroupConversation))
	r.Post("/conversations/{id}/group/icon", withChatBeta(a.UploadGroupIcon))
	r.Post("/conversations/{id}/group/members", withChatBeta(a.AddGroupMember))
	r.Delete("/conversations/{id}/group/members/{userId}", withChatBeta(a.RemoveGroupMember))
	r.Put("/conversations/{id}/group/members/{userId}/role", withChatBeta(a.SetGroupMemberRole))

	// Profile pictures. The read is open to any signed-in user, matching the
	// public name it accompanies; the writes are the owner's own.
	r.Put("/me/profile/avatar", withActiveAuth(a.PutMyProfileAvatar, a))
	r.Delete("/me/profile/avatar", withActiveAuth(a.DeleteMyProfileAvatar, a))
	r.Get("/users/{userId}/avatar", withActiveAuth(a.GetUserAvatar, a))
	// The same pictures for a notification, fetched by the iOS extension that
	// has no session. Unauthenticated by design; every URL is signed, expires,
	// and names one picture — see push_images.go.
	r.Get("/push-image", a.GetPushImage)
	// A notification's thread: its history for the expanded banner, and a reply
	// typed into it. Unauthenticated the same way — see push_thread.go.
	r.Get("/push-thread/{id}", a.GetPushThread)
	r.Post("/push-thread/{id}", a.PostPushThreadReply)
	// A signed-out app reporting itself, so accounts no longer signed in on a
	// device stop notifying it. Unauthenticated by design; it needs both of the
	// device's own identifiers and can only switch notifications OFF.
	r.Post("/push/signed-out", a.ReportPushDeviceSignedOut)

	// The realtime socket. Not behind withChatBeta — see ServeRealtime for why
	// the event that says "you now have chat" cannot be gated on having chat.
	r.Get("/ws", a.ServeRealtime)

	r.Get("/blocks", withActiveAuth(a.ListBlockedUsers, a))
	r.Post("/blocks", withActiveAuth(a.BlockUser, a))
	r.Delete("/blocks/{userId}", withActiveAuth(a.UnblockUser, a))
	r.Post("/reports", withActiveAuth(a.ReportContent, a))

	r.Get("/admin/bulletin/reports", withAdmin(a.AdminListBulletinReports, a))
	r.Post("/admin/bulletin/reports/resolve", withAdmin(a.AdminResolveBulletinReport, a))

	// Which beta surfaces this client should show. Not itself gated — a client
	// has to be able to ask what it is allowed before it knows what to hide.
	r.Get("/me/beta", withActiveAuth(a.GetMyBetaFeatures, a))

	r.Get("/admin/beta/features", withAdmin(a.AdminListBetaFeatures, a))
	r.Get("/admin/beta/members", withAdmin(a.AdminListBetaFeatureMembers, a))
	r.Post("/admin/beta/grant", withAdmin(a.AdminGrantBetaFeature, a))
	r.Post("/admin/beta/revoke", withAdmin(a.AdminRevokeBetaFeature, a))
}

// AddNotificationRoutes mounts the notification screen.
//
// Everything here is scoped to the caller by the handler, from their own
// authenticated id, so there is no id in any path that a client could change to
// read somebody else's notifications.
func AddNotificationRoutes(r *chi.Mux, a *handlers.AppService) {
	r.Get("/notifications", withActiveAuth(a.GetNotifications, a))
	r.Post("/notifications/seen", withActiveAuth(a.MarkNotificationsSeen, a))
	// Pressing an alert's button. Authorization is layered inside the handler:
	// having been delivered it through one of your teams makes it yours, and
	// anything that changes platform state needs the role that endpoint
	// already requires.
	r.Post("/notifications/{id}/action", withActiveAuth(a.PressNotificationAction, a))
}

// AddSupportRoutes mounts the website "get in touch" form and its admin queue.
func AddSupportRoutes(r *chi.Mux, a *handlers.AppService) {
	// Public: the website proxies submissions server-side and presents a shared
	// key, which is what the rate limiter buckets on. Unauthenticated by
	// necessity — the people writing in do not have accounts.
	r.Post("/support/requests", a.CreateSupportRequest)
	// Mail to our receiving domain, forwarded by a Mailgun route. Public, and
	// verified by Mailgun's webhook signature instead.
	r.Post("/mailgun/inbound", a.ReceiveInboundEmail)

	r.Get("/admin/support-requests", withAdmin(a.ListSupportRequests, a))
	r.Post("/admin/support-requests/{id}/archive", withAdmin(a.SetSupportRequestArchived, a))
	// Opens a chat with the person who wrote in, for a request submitted from
	// the app. Refuses one from the website, which has no account to message.
	r.Post("/admin/support-requests/{id}/conversation", withAdmin(a.OpenSupportConversation, a))
}
