import { ClipboardCheck, ClipboardList, Handshake, ShieldCheck, type LucideIcon } from "lucide-react"

import type { OrgRoleType } from "@/types/organization"

/**
 * The panels that come with an organization's roles (affiliate, proposer,
 * issuer, supervisor), and who can open each. The sidebar lists them under My
 * Organization and the My Organization page links to them, both from here, so
 * the two never disagree. Improver and voter are a person's own roles, not an
 * organization's, and stay outside this list.
 */

export interface OrganizationPanel {
  role: OrgRoleType
  title: string
  /** The name inside My Organization, where "panel" goes without saying. */
  short: string
  description: string
  icon: LucideIcon
  path: string
}

interface PanelHolder {
  isAdmin?: boolean
  isAffiliate?: boolean
  isProposer?: boolean
  isIssuer?: boolean
  isSupervisor?: boolean
}

export function organizationPanels(user: PanelHolder | null | undefined): OrganizationPanel[] {
  if (!user) return []
  const panels: OrganizationPanel[] = []
  if (user.isAffiliate) {
    panels.push({ role: "affiliate", title: "Affiliates Panel", short: "Affiliates", description: "Volunteer events and their rewards.", icon: Handshake, path: "/affiliates" })
  }
  if (user.isProposer || user.isAdmin) {
    panels.push({ role: "proposer", title: "Proposer Panel", short: "Proposer", description: "Propose workflows and manage the ones you've proposed.", icon: ClipboardList, path: "/proposer" })
  }
  if (user.isIssuer || user.isAdmin) {
    panels.push({ role: "issuer", title: "Issuer Panel", short: "Issuer", description: "Grant and revoke credentials.", icon: ShieldCheck, path: "/issuer" })
  }
  if (user.isSupervisor || user.isAdmin) {
    panels.push({ role: "supervisor", title: "Supervisor Panel", short: "Supervisor", description: "The workflows you supervise.", icon: ClipboardCheck, path: "/supervisor" })
  }
  return panels
}
