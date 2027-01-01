export type OrgMemberRole = "member" | "admin" | "superadmin"
export type OrgRoleType = "affiliate" | "proposer" | "supervisor" | "issuer"

export interface Organization {
  id: number
  name: string
  logo?: string | null
  /** SFLuv's own organization rather than a partner. Gates the administrative section. */
  is_house: boolean
  /**
   * The last day of the organization's fiscal year, if set. Teams' quarterly,
   * half-yearly and yearly reminders count from it. SFLuv's defaults to June 30.
   */
  fiscal_year_end?: FiscalYearEnd | null
  created_at: string
  updated_at: string
}

/** A day of the year, as the last day of a fiscal year. Month is 1 to 12. */
export interface FiscalYearEnd {
  month: number
  day: number
}

export interface OrganizationMember {
  organization_id: number
  user_id: string
  role: OrgMemberRole
  /**
   * "inherit" means the member holds everything the organization's roles carry,
   * which is what membership meant before fine-grained permissions existed.
   */
  permissions_mode: "inherit" | "custom"
  contact_email?: string
  contact_name?: string
  created_at: string
}

export interface OrganizationRole {
  organization_id: number
  role_type: OrgRoleType
  status: "pending" | "approved" | "rejected"
  email?: string
  primary_rewards_account?: string
  requested_by?: string
  created_at: string
  approved_at?: string | null
}

export interface OrganizationInvite {
  id: number
  organization_id: number
  email: string
  /** What the invitee becomes on accepting, so a pending row can say so. */
  role: OrgMemberRole
  invited_by: string
  expires_at: string
  accepted_at?: string | null
  created_at: string
}

export interface OrganizationView {
  organization: Organization
  my_role: OrgMemberRole
  members: OrganizationMember[]
  roles: OrganizationRole[]
  issuer_scopes?: string[]
  invites?: OrganizationInvite[]
}

// ── Fine-grained permissions ─────────────────────────────────────────────────

export interface Capability {
  key: string
  label: string
  hint: string
  /** Part of the Read-only preset. */
  read: boolean
}

export interface CapabilityGroup {
  role_type: OrgRoleType | "administrative" | "crm"
  label: string
  capabilities: Capability[]
}

export interface MemberPermissions {
  user_id: string
  mode: "inherit" | "custom"
  /** The member's effective capabilities, already resolved by the server. */
  granted: string[]
  /**
   * SFLuv only; absent for partner organizations. The stored set: an admin
   * holds every administrative permission whatever is stored here.
   */
  administrative?: string[]
  /** SFLuv only: every CRM permission the member holds, resolved. */
  crm?: string[]
  /**
   * SFLuv only: the CRM permissions stored for them, which is what the CRM
   * section edits. An admin holds every CRM permission, CRM admin included,
   * whatever is stored here.
   */
  crm_granted?: string[]
}

export interface OrganizationPermissionsView {
  /** Only the roles this organization actually holds. */
  catalog: CapabilityGroup[]
  /** Present only inside SFLuv. */
  administrative?: CapabilityGroup
  members: MemberPermissions[]
  can_edit: boolean
  can_edit_administrative: boolean
  /** Present only inside SFLuv. */
  crm?: CapabilityGroup
  /** SFLuv's admins and superadmin. */
  can_edit_crm?: boolean
  /** SFLuv's superadmin only: grants and removes CRM admin for a member. */
  can_grant_crm_admin?: boolean
}

/**
 * Where a member-management surface sends its writes.
 *
 * The same modals serve two places: an organization's own settings, which act
 * on /organizations/mine, and the platform admin panel, which acts on a
 * partner by id. Passing the paths in rather than branching inside the modal
 * keeps one implementation of "configure this member" instead of two that
 * drift.
 */
export interface OrgMemberEndpoints {
  /** GET and PUT the fine-grained permissions. */
  permissions: string
  /** PUT a member's role. */
  role: string
  /** POST an invite. */
  invites: string
  /** DELETE a member. */
  removeMember: (userId: string) => string
}
