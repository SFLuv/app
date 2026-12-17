package structs

// Fine-grained organization permissions.
//
// Until this existed, membership was all-or-nothing: every member of an
// organization inherited every platform role the organization had been
// approved for, in full. A volunteer coordinator who only needed to read the
// workflow list held the same power as the person who runs the organization.
//
// The model here narrows that without changing anything that works today:
//
//   - A member whose permissions_mode is "inherit" — the default, and what
//     every member carries after the migration — gets exactly what they got
//     before: the full set of every approved org role. No grants are read.
//   - A member set to "custom" gets only the capabilities granted to them.
//   - Organization admins and superadmins are always unrestricted, whatever
//     their grants say, because they are the people who hand the grants out.
//
// The catalog below is code, not data, deliberately: a capability is only
// meaningful if a route checks it, so adding one is a code change either way.
// Adding to it needs no migration — the grant table stores the key as text.

// Permission modes on organization_members.
const (
	// OrgPermissionsInherit is the default: the member has every capability of
	// every role the organization holds. This is the pre-existing behaviour.
	OrgPermissionsInherit = "inherit"
	// OrgPermissionsCustom means the member's grants are authoritative.
	OrgPermissionsCustom = "custom"
)

// OrgRoleTypeAdministrative is not an organization_roles role_type; it is the
// SFLuv-only administrative section, configurable only by SFLuv's superadmin.
// It is stored in the same grants table under this role_type.
const OrgRoleTypeAdministrative = "administrative"

// OrgRoleTypeCRM is the CRM section: like the administrative one, it is not an
// organization_roles role_type, exists only inside the house organization, and
// is stored in the same grants table under this role_type.
const OrgRoleTypeCRM = "crm"

// IsHouseOnlyRoleType reports whether a capability group exists only inside the
// house organization. Those groups are never inherited, never carried in on an
// invite, and never shown or written through a partner organization's
// permission screens.
func IsHouseOnlyRoleType(roleType string) bool {
	return roleType == OrgRoleTypeAdministrative || roleType == OrgRoleTypeCRM
}

// ── Capability keys ──────────────────────────────────────────────────────────

// Supervisor.
const (
	// One capability over one set of rows. The export is the same workflows the
	// view already lists, in a file, so splitting them offered a distinction
	// that does not exist — withholding the download while allowing the page
	// protects nothing. Merged onto this key in migration 1.71.
	CapSupervisorWorkflowsView = "supervisor.workflows.view"
)

// Affiliate.
const (
	CapAffiliateEventsView    = "affiliate.events.view"
	CapAffiliateEventsManage  = "affiliate.events.manage"
	CapAffiliateCodesDownload = "affiliate.codes.download"
	CapAffiliateVolunteersMsg = "affiliate.volunteers.message"
	CapAffiliateProfileManage = "affiliate.profile.manage"
)

// Proposer.
const (
	CapProposerWorkflowsView    = "proposer.workflows.view"
	CapProposerWorkflowsCreate  = "proposer.workflows.create"
	CapProposerWorkflowsPropose = "proposer.workflows.propose"
	CapProposerTemplatesManage  = "proposer.templates.manage"
)

// Issuer.
const (
	CapIssuerCredentialsView   = "issuer.credentials.view"
	CapIssuerCredentialsIssue  = "issuer.credentials.issue"
	CapIssuerCredentialsRevoke = "issuer.credentials.revoke"
)

// Administrative (SFLuv only).
const (
	CapAdminEventsApprove    = "admin.events.approve"
	CapAdminEventsAutoCreate = "admin.events.autocreate"
	CapAdminMerchantsApprove = "admin.merchants.approve"
	CapAdminSiteBanner       = "admin.site.banner"
	CapAdminSiteFinancials   = "admin.site.financials"
	CapAdminSiteForms        = "admin.site.forms"
	CapAdminSitePastEvents   = "admin.site.past_events"
	CapAdminSiteLiveEvents   = "admin.site.live_events"
	// Protocol signing keys. Split in two deliberately: seeing which Safe pays
	// for what is useful to anyone operating the platform, while minting a key
	// and handing a Safe over to it is the most consequential button in the
	// admin panel.
	CapAdminOrgMembers     = "admin.orgs.members"
	CapAdminProtocolView   = "admin.protocol.view"
	CapAdminProtocolRotate = "admin.protocol.rotate"
	// The photo gallery: every photo the platform holds, from every feature,
	// except what people send each other in chat. Not tied to workflows, so it
	// is its own grant rather than part of the supervisor's.
	CapAdminPhotoGallery = "admin.photos.view"
)

// CRM (SFLuv only). Records in the CRM are personal to whoever created them;
// these decide what a person may do there at all, and access to each record
// narrows it further.
const (
	// CapCRMAll is every CRM capability except CapCRMAdmin, which only the
	// superadmin hands to a member, one person at a time.
	CapCRMAll = "crm.all"
	// CapCRMView opens the CRM. Holding any CRM capability implies it, so a
	// person can never be granted something they have no way to reach.
	CapCRMView     = "crm.view"
	CapCRMEdit     = "crm.edit"
	CapCRMMail     = "crm.mail"
	CapCRMDelete   = "crm.delete"
	CapCRMImport   = "crm.import"
	CapCRMExport   = "crm.export"
	CapCRMSettings = "crm.settings"
	CapCRMAgents   = "crm.agents"
	// CapCRMMassEmail sends mail to whole email groups at once, from SFLuv's
	// own address: create, test and schedule mass email.
	CapCRMMassEmail = "crm.mass_email"
	// CapCRMAdmin lets someone open the CRM as another person and act with
	// that person's access, reassign a leaver's records and see who uses the
	// CRM. House admins hold it by being admins; a member holds it only if the
	// superadmin grants it.
	CapCRMAdmin = "crm.admin"
)

// ── The catalog ──────────────────────────────────────────────────────────────

// Capability is one togglable permission within a role.
type Capability struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Hint is the one-line explanation shown under the toggle.
	Hint string `json:"hint"`
	// Read marks a capability that only reads. The "Read-only" preset is
	// exactly the capabilities with this set, so the preset cannot drift from
	// what the capabilities actually do.
	Read bool `json:"read"`
}

// CapabilityGroup is a role's capabilities, as the dashboard renders them.
type CapabilityGroup struct {
	RoleType string       `json:"role_type"`
	Label    string       `json:"label"`
	Caps     []Capability `json:"capabilities"`
}

// OrgCapabilityCatalog is every capability an organization can delegate,
// grouped by the platform role that carries it. The dashboard shows a group
// only when the organization actually holds that role.
func OrgCapabilityCatalog() []CapabilityGroup {
	return []CapabilityGroup{
		{
			RoleType: OrgRoleTypeSupervisor,
			Label:    "Supervisor",
			Caps: []Capability{
				{Key: CapSupervisorWorkflowsView, Label: "View and export workflow data", Hint: "See the workflows assigned to this organization, and download them.", Read: true},
			},
		},
		{
			RoleType: OrgRoleTypeAffiliate,
			Label:    "Affiliate",
			Caps: []Capability{
				{Key: CapAffiliateEventsView, Label: "View events", Hint: "See the organization's volunteer events and their status.", Read: true},
				{Key: CapAffiliateCodesDownload, Label: "Download QR codes", Hint: "Download the printable codes for approved events.", Read: true},
				{Key: CapAffiliateEventsManage, Label: "Request and edit events", Hint: "Submit event requests and change the ones already submitted."},
				{Key: CapAffiliateVolunteersMsg, Label: "Message volunteers", Hint: "Send event blasts to the volunteer list."},
				{Key: CapAffiliateProfileManage, Label: "Edit the organization's logo", Hint: "Change the logo shown on cards and the public site."},
			},
		},
		{
			RoleType: OrgRoleTypeProposer,
			Label:    "Proposer",
			Caps: []Capability{
				{Key: CapProposerWorkflowsView, Label: "View workflows", Hint: "See the organization's workflows and proposals.", Read: true},
				{Key: CapProposerWorkflowsCreate, Label: "Create workflows", Hint: "Create new workflows from scratch or a template."},
				{Key: CapProposerWorkflowsPropose, Label: "Propose edits and deletions", Hint: "Raise edit and deletion proposals on existing workflows."},
				{Key: CapProposerTemplatesManage, Label: "Manage templates", Hint: "Create and delete the organization's workflow templates."},
			},
		},
		{
			RoleType: OrgRoleTypeIssuer,
			Label:    "Issuer",
			Caps: []Capability{
				{Key: CapIssuerCredentialsView, Label: "View credentials and requests", Hint: "See issuing scopes, pending requests and a user's credentials.", Read: true},
				{Key: CapIssuerCredentialsIssue, Label: "Grant credentials", Hint: "Issue credentials and decide pending requests."},
				{Key: CapIssuerCredentialsRevoke, Label: "Revoke credentials", Hint: "Take a credential back."},
			},
		},
	}
}

// AdministrativeCapabilityGroup is the SFLuv-only section. It is kept out of
// OrgCapabilityCatalog so it can never be rendered or granted for another
// organization by accident.
func AdministrativeCapabilityGroup() CapabilityGroup {
	return CapabilityGroup{
		RoleType: OrgRoleTypeAdministrative,
		Label:    "Administrative",
		Caps: []Capability{
			{Key: CapAdminEventsApprove, Label: "Approve volunteer events", Hint: "Review affiliate event requests; approving one reserves its rewards and mints its QR codes."},
			{Key: CapAdminEventsAutoCreate, Label: "Auto-create events", Hint: "Create events directly, without a request to approve."},
			{Key: CapAdminMerchantsApprove, Label: "Approve merchant status", Hint: "Approve merchants and their locations."},
			{Key: CapAdminSiteBanner, Label: "Edit the homepage banner", Hint: "The Spotlight carousel on sfluv.org."},
			{Key: CapAdminSiteFinancials, Label: "Edit financial documents", Hint: "Statements and impact reports on sfluv.org."},
			{Key: CapAdminSiteForms, Label: "Edit forms and waivers", Hint: "Authoring, opening and closing public forms."},
			{Key: CapAdminSitePastEvents, Label: "Edit past events", Hint: "The volunteer archive and its photo galleries."},
			{Key: CapAdminSiteLiveEvents, Label: "Edit live event photos", Hint: "Cover photos and galleries on upcoming volunteer events."},
			{Key: CapAdminOrgMembers, Label: "Manage other organizations' members", Hint: "Invite, remove and re-role members of any partner organization, which that organization's own admins would otherwise be the only ones able to do."},
			{Key: CapAdminProtocolView, Label: "View protocol wallets", Hint: "The Safes that pay rewards and grant redeemer access, and the signing key behind each.", Read: true},
			{Key: CapAdminProtocolRotate, Label: "Rotate protocol signing keys", Hint: "Mint a new key for a protocol Safe and remove the old one. The Safe's address never changes."},
			{Key: CapAdminPhotoGallery, Label: "View the photo gallery", Hint: "Every photo on the platform in one place: workflow, event, merchant and Bulletin photos, uploaded logos and app renderings. Photos sent in chat are never included.", Read: true},
		},
	}
}

// CRMCapabilityGroup is the CRM section. Like the administrative group it is
// kept out of OrgCapabilityCatalog, so a partner organization can never render
// or grant it.
func CRMCapabilityGroup() CapabilityGroup {
	return CapabilityGroup{
		RoleType: OrgRoleTypeCRM,
		Label:    "CRM",
		Caps: []Capability{
			{Key: CapCRMAll, Label: "Full CRM access", Hint: "Every CRM permission below except CRM admin."},
			{Key: CapCRMView, Label: "Open the CRM", Hint: "See the CRM tab and the records other people share with you.", Read: true},
			{Key: CapCRMEdit, Label: "Create and edit records", Hint: "Add your own contacts, organizations and deals, and edit what's shared with you at edit."},
			{Key: CapCRMMail, Label: "Use Gmail in the CRM", Hint: "Connect sfluv.org Gmail accounts, read and send mail, and link threads to records."},
			{Key: CapCRMDelete, Label: "Delete and merge records", Hint: "Only records they manage."},
			{Key: CapCRMImport, Label: "Import from CSV", Hint: "Bring contacts, organizations and deals in from a spreadsheet."},
			{Key: CapCRMExport, Label: "Export to CSV", Hint: "Download records they own or can see.", Read: true},
			{Key: CapCRMSettings, Label: "Manage CRM settings", Hint: "Pipelines, custom fields, tags and shared templates, which everyone in the CRM uses."},
			{Key: CapCRMAgents, Label: "Connect an AI agent", Hint: "Give an AI agent read-only access to what they can see in the CRM.", Read: true},
			{Key: CapCRMMassEmail, Label: "Send mass email", Hint: "Write, test and schedule mass email to email groups, sent from SFLuv's no_reply address."},
			{Key: CapCRMAdmin, Label: "CRM admin", Hint: "Open the CRM as anyone else and act with their access, recorded as an admin action; reassign a leaver's records. Admins hold this already; only the superadmin grants it to a member."},
		},
	}
}

// CRMPermissions is what one person may do in the CRM, resolved.
type CRMPermissions struct {
	View     bool `json:"view"`
	Edit     bool `json:"edit"`
	Mail     bool `json:"mail"`
	Delete   bool `json:"delete"`
	Import   bool `json:"import"`
	Export   bool `json:"export"`
	Settings bool `json:"settings"`
	Agents   bool `json:"agents"`
	// MassEmail sends to email groups (crm.mass_email).
	MassEmail bool `json:"mass_email"`
	Admin     bool `json:"admin"`
}

// Has reports one capability key.
func (p CRMPermissions) Has(capability string) bool {
	switch capability {
	case CapCRMView:
		return p.View
	case CapCRMEdit:
		return p.Edit
	case CapCRMMail:
		return p.Mail
	case CapCRMDelete:
		return p.Delete
	case CapCRMImport:
		return p.Import
	case CapCRMExport:
		return p.Export
	case CapCRMSettings:
		return p.Settings
	case CapCRMAgents:
		return p.Agents
	case CapCRMMassEmail:
		return p.MassEmail
	case CapCRMAdmin:
		return p.Admin
	case CapCRMAll:
		return p.Edit && p.Mail && p.Delete && p.Import && p.Export && p.Settings && p.Agents && p.MassEmail
	}
	return false
}

// Keys lists the capabilities held, for screens that show them as ticks.
func (p CRMPermissions) Keys() []string {
	keys := []string{}
	for _, capability := range CRMCapabilityGroup().Caps {
		if p.Has(capability.Key) {
			keys = append(keys, capability.Key)
		}
	}
	return keys
}

// CRMPermissionsAll is a platform admin's or house admin's set: everything,
// CRM admin included.
func CRMPermissionsAll() CRMPermissions {
	return CRMPermissions{View: true, Edit: true, Mail: true, Delete: true, Import: true, Export: true, Settings: true, Agents: true, MassEmail: true, Admin: true}
}

// ResolveCRMPermissions applies the CRM rules to one house member:
//
//	superadmin, admin   -> everything, CRM admin included
//	member              -> only what is granted; crm.all covers everything but
//	                       CRM admin, and any grant at all opens the CRM
//
// Unlike the platform roles there is no "inherit" here: nobody gains the CRM by
// being a member, so turning it on changes no one's access by itself.
// Callers must already have established the person is in the house
// organization; a partner organization's members hold nothing here.
func ResolveCRMPermissions(memberRole string, grants []string) CRMPermissions {
	if IsOrgAdminRole(memberRole) {
		return CRMPermissionsAll()
	}
	held := map[string]bool{}
	for _, grant := range grants {
		held[grant] = true
	}
	all := held[CapCRMAll]
	p := CRMPermissions{
		Edit:      all || held[CapCRMEdit],
		Mail:      all || held[CapCRMMail],
		Delete:    all || held[CapCRMDelete],
		Import:    all || held[CapCRMImport],
		Export:    all || held[CapCRMExport],
		Settings:  all || held[CapCRMSettings],
		Agents:    all || held[CapCRMAgents],
		MassEmail: all || held[CapCRMMassEmail],
		Admin:     held[CapCRMAdmin],
	}
	p.View = all || held[CapCRMView] || p.Edit || p.Mail || p.Delete || p.Import ||
		p.Export || p.Settings || p.Agents || p.MassEmail || p.Admin
	return p
}

// IsOrgAdminRole reports an organization admin or superadmin. Inside the house
// organization that means every administrative and CRM capability, without a
// grant; anywhere else, everything the organization holds.
func IsOrgAdminRole(memberRole string) bool {
	return memberRole == OrgRoleAdmin || memberRole == OrgRoleSuperadmin
}

// AdminSiteCapabilityCredentials maps the administrative website capabilities
// onto the credentials that actually gate site editing.
//
// Site editing is enforced by credentials (SiteCapabilitiesFor), with a pass
// for house admins, who hold every administrative capability by role and are
// never handed the credentials. For a member, the administrative section is a
// nicer place to set them from: granting here grants the credential, revoking
// here revokes it. A credential granted the old way, through the issuer panel,
// keeps working and shows up here as granted.
func AdminSiteCapabilityCredentials() map[string]string {
	return map[string]string{
		CapAdminSiteBanner:     SiteCapabilityBanner,
		CapAdminSiteFinancials: SiteCapabilityFinancials,
		CapAdminSiteForms:      SiteCapabilityForms,
		CapAdminSitePastEvents: SiteCapabilityPastEvents,
		CapAdminSiteLiveEvents: SiteCapabilityLiveEvents,
	}
}

// ── Lookups ──────────────────────────────────────────────────────────────────

// allCapabilityGroups is every group, the house-only ones included.
func allCapabilityGroups() []CapabilityGroup {
	return append(OrgCapabilityCatalog(), AdministrativeCapabilityGroup(), CRMCapabilityGroup())
}

// CapabilityRoleType returns the role a capability belongs to, and whether the
// key is one the catalog knows at all. Unknown keys are rejected on write so a
// typo cannot sit in the table looking like a grant.
func CapabilityRoleType(key string) (string, bool) {
	for _, group := range allCapabilityGroups() {
		for _, capability := range group.Caps {
			if capability.Key == key {
				return group.RoleType, true
			}
		}
	}
	return "", false
}

// CapabilitiesForRole returns a role's capability keys, optionally only the
// read-only ones. Used for the presets and for resolving an inheriting member.
func CapabilitiesForRole(roleType string, readOnly bool) []string {
	keys := []string{}
	for _, group := range allCapabilityGroups() {
		if group.RoleType != roleType {
			continue
		}
		for _, capability := range group.Caps {
			if readOnly && !capability.Read {
				continue
			}
			keys = append(keys, capability.Key)
		}
	}
	return keys
}

// OrganizationMemberPermissions is a member's configuration as the dashboard
// reads and writes it.
type OrganizationMemberPermissions struct {
	UserId string `json:"user_id"`
	// Mode is "inherit" or "custom".
	Mode string `json:"mode"`
	// Granted is every capability key the member holds. For an inheriting
	// member this is filled in with everything their organization's roles
	// carry, so the dashboard can show what they actually have today.
	Granted []string `json:"granted"`
	// Administrative is the SFLuv-only grant set as stored, kept separate so a
	// normal organization's payload never carries it. An admin holds every
	// administrative capability whatever is stored; the stored set is what
	// they go back to if they are made a member again.
	Administrative []string `json:"administrative,omitempty"`
	// CRM is the member's resolved CRM set, house organization only. Resolved,
	// not stored rows: an admin shows every CRM capability they hold by being
	// an admin.
	CRM []string `json:"crm,omitempty"`
	// CRMGranted is what is stored for them in the CRM section, which is what
	// the screen edits. For a member it matches CRM; an admin holds every CRM
	// capability whatever is stored, and goes back to the stored set if they
	// are made a member again.
	CRMGranted []string `json:"crm_granted,omitempty"`
}
