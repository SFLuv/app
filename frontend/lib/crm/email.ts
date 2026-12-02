"use client"

import { keepPreviousData, useQuery } from "@tanstack/react-query"

import { qs, useCrmApi, useCrmKey } from "@/lib/crm/client"
import type { CrmRecordRef } from "@/lib/crm/api"

/**
 * Email groups and mass email: types and queries.
 *
 * Email groups are lists of addresses kept for sending to. They belong to the
 * CRM as a whole, not to one person. Three keep themselves up to date
 * ("system" groups): everyone who agreed to email from SFLuv, the SFLuv team
 * (members of the SFLuv organization) and the volunteer email list. The rest
 * are made, imported and edited by hand.
 *
 * Anyone can be added to a group. Somebody who declined email from SFLuv, or
 * unsubscribed, stays in it but is shown as not receiving, and mass email
 * skips them.
 *
 * Mass email goes out through Mailgun from no_reply@sfluv.org. A mass email
 * is a draft until it is scheduled; sending now is scheduling it a few seconds
 * ahead.
 */

// ── Email groups ─────────────────────────────────────────────────────────────

export type EmailGroupSystemKey = "approved_email" | "sfluv_team" | "volunteer_list"

export interface EmailGroup {
  id: number
  name: string
  description: string
  /** "system" groups keep themselves up to date and can't be edited by hand. */
  kind: "manual" | "system"
  system_key?: EmailGroupSystemKey
  member_count: number
  /** Members a mass email would reach. */
  mailable_count: number
  /** Members a mass email skips: they declined email or unsubscribed. */
  excluded_count: number
  created_by?: { id: string; name: string; email: string }
  created_at: string
  updated_at: string
}

/**
 * Whether an address receives mass email.
 * - ok: it does.
 * - declined: it belongs to an SFLUV account whose owner said no to email from SFLuv.
 * - unsubscribed: someone unsubscribed it from a mass email or the volunteer list.
 * - invalid: it isn't a usable address.
 */
export type EmailConsent = "ok" | "declined" | "unsubscribed" | "invalid"

export interface EmailGroupMember {
  email: string
  name: string
  consent: EmailConsent
  /** Says why, in words: "Said no to email when signing up", "Unsubscribed on Nov 3, 2026"… */
  consent_note: string
  /** A CRM contact with this address that the viewer can see. */
  contact?: CrmRecordRef
  /** The SFLUV account with this address. */
  user?: { id: string; name: string }
  /** How they came to be in the group. System groups' members are always "system". */
  source: "manual" | "import" | "system"
  added_at?: string
  added_by?: { id: string; name: string; email: string }
}

export interface EmailGroupMembersPage {
  members: EmailGroupMember[]
  total: number
  page: number
  per: number
}

export type EmailGroupMemberFilter = "all" | "mailable" | "excluded"

export interface EmailGroupAddResult {
  added: number
  /** Already in the group. */
  already: number
  /** Not email addresses, as given. */
  invalid: string[]
}

export interface EmailGroupImportPreview {
  headers: string[]
  /** The first rows, as cells. */
  sample: string[][]
  rows: number
  /** The columns that look like the email and the name; "" when none does. */
  email_column: string
  name_column: string
  first_name_column: string
  last_name_column: string
}

export interface EmailGroupImportResult extends EmailGroupAddResult {
  rows: number
}

/** A group a contact is in, as their profile shows it. */
export interface ContactEmailGroup {
  id: number
  name: string
  kind: "manual" | "system"
  system_key?: EmailGroupSystemKey
  /** The contact's addresses that are in the group. */
  emails: string[]
  /** Manual groups: the viewer may take the contact out (crm.edit). */
  can_remove: boolean
}

export interface ContactEmailGroups {
  groups: ContactEmailGroup[]
  /** Each of the contact's addresses and whether it receives mass email. */
  addresses: { email: string; consent: EmailConsent; consent_note: string }[]
}

export function useEmailGroups(enabled = true) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("email-groups"),
    queryFn: () => crm.get<{ groups: EmailGroup[] }>("/crm/email-groups"),
    enabled,
  })
}

export function useEmailGroup(id: number | null) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("email-groups", id),
    queryFn: () => crm.get<EmailGroup>(`/crm/email-groups/${id}`),
    enabled: Boolean(id),
  })
}

export function useEmailGroupMembers(id: number | null, params: { q: string; filter: EmailGroupMemberFilter; page: number; per?: number }) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("email-groups", id, "members", params),
    queryFn: () =>
      crm.get<EmailGroupMembersPage>(
        `/crm/email-groups/${id}/members${qs({ q: params.q, filter: params.filter, page: params.page, per: params.per ?? 50 })}`,
      ),
    enabled: Boolean(id),
    placeholderData: keepPreviousData,
  })
}

export function useContactEmailGroups(contactId: number | null) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("email-groups", "contact", contactId),
    queryFn: () => crm.get<ContactEmailGroups>(`/crm/records/contact/${contactId}/email-groups`),
    enabled: Boolean(contactId),
  })
}

/**
 * Writes (use with useCrmWrite from @/lib/crm/api, which refreshes CRM queries after):
 *
 *   crm.post<{ id: number }>("/crm/email-groups", { name, description })                         crm.edit
 *   crm.put("/crm/email-groups/{id}", { name, description })                                     crm.edit, manual groups
 *   crm.del("/crm/email-groups/{id}")                                                            crm.delete, manual groups
 *   crm.post<EmailGroupAddResult>("/crm/email-groups/{id}/members",
 *     { members: [{ email, name }], contact_ids: [contactId] })                                  crm.edit, manual groups
 *        (a contact adds its first address, or the one named in `members`)
 *   crm.post<{ removed: number }>("/crm/email-groups/{id}/members/remove", { emails: [...] })    crm.edit, manual groups
 *   crm.post<EmailGroupImportPreview>("/crm/email-groups/import/preview", { csv })               crm.import
 *   crm.post<EmailGroupImportResult>("/crm/email-groups/{id}/import",
 *     { csv, email_column, name_column, first_name_column, last_name_column })                   crm.import, manual groups
 *   export: crm.raw("/crm/email-groups/{id}/export") → CSV (email,name,receives_mass_email,reason)   crm.export
 *
 * Errors come back as CrmError with the server's message; 409 means a system
 * group was asked to change by hand.
 */

// ── Mass email ───────────────────────────────────────────────────────────────

/** The pieces a mass email is built from, each drawn in SFLuv's email style. */
export type MassEmailBlock =
  | { type: "heading"; text: string; level?: 1 | 2 }
  /** Text: blank lines make paragraphs; **bold**, *italic*, [label](https://…) and lines starting "- " for lists. */
  | { type: "text"; text: string }
  | { type: "button"; label: string; url: string }
  | { type: "image"; url: string; alt?: string; link?: string }
  | { type: "divider" }
  /** Imported HTML, sent as it is (scripts, event handlers and javascript: links are removed). */
  | { type: "html"; html: string }

export type MassEmailStatus = "draft" | "scheduled" | "sending" | "sent" | "failed" | "cancelled"

export interface MassEmailCounts {
  /** Everyone the groups held when it went out. */
  recipients: number
  sent: number
  /** Skipped: declined, unsubscribed or not an address. */
  skipped: number
  failed: number
}

export interface MassEmail {
  id: number
  subject: string
  /** The line inboxes show after the subject. Hidden in the email itself. */
  preheader: string
  /** The title in the email's coloured header; the subject when empty. */
  headline: string
  blocks: MassEmailBlock[]
  group_ids: number[]
  /** Anyone in these groups is left out, even if another group includes them. */
  exclude_group_ids: number[]
  /** Where replies go; empty means no Reply-To (no_reply@ isn't read). */
  reply_to: string
  status: MassEmailStatus
  scheduled_at?: string
  started_at?: string
  finished_at?: string
  counts: MassEmailCounts
  last_error?: string
  /** From address and name, fixed by the server: SFLuv <no_reply@sfluv.org>. */
  from_email: string
  from_name: string
  created_by?: { id: string; name: string; email: string }
  updated_by?: { id: string; name: string; email: string }
  created_at: string
  updated_at: string
}

export interface MassEmailSummary {
  id: number
  subject: string
  status: MassEmailStatus
  scheduled_at?: string
  finished_at?: string
  groups: { id: number; name: string }[]
  counts: MassEmailCounts
  updated_at: string
  updated_by?: { id: string; name: string; email: string }
}

export interface MassEmailAudience {
  /** Distinct addresses across the groups, after exclusions. */
  total: number
  mailable: number
  declined: number
  unsubscribed: number
  invalid: number
  groups: { id: number; name: string; count: number }[]
}

export interface MassEmailRecipient {
  email: string
  name: string
  status: "queued" | "sent" | "skipped_declined" | "skipped_unsubscribed" | "skipped_invalid" | "failed"
  error?: string
  sent_at?: string
}

export interface MassEmailTestRecipient {
  user_id: string
  name: string
  email: string
}

/** The editable part of a mass email, as PUT and the live preview take it. */
export type MassEmailDraft = Pick<MassEmail, "subject" | "preheader" | "headline" | "blocks" | "group_ids" | "exclude_group_ids" | "reply_to">

export function useMassEmails() {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("mass-emails"),
    queryFn: () => crm.get<{ emails: MassEmailSummary[] }>("/crm/mass-emails"),
    // Scheduled and sending emails change on their own.
    refetchInterval: 20_000,
    refetchIntervalInBackground: false,
  })
}

export function useMassEmail(id: number | null) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("mass-emails", id),
    queryFn: () => crm.get<MassEmail>(`/crm/mass-emails/${id}`),
    enabled: Boolean(id),
  })
}

/** The email as it will be sent, for a thumbnail or a saved preview. */
export function useMassEmailHtml(id: number | null, version?: string) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("mass-emails", id, "html", version),
    queryFn: async () => {
      const res = await crm.raw(`/crm/mass-emails/${id}/html`)
      return res.text()
    },
    enabled: Boolean(id),
    staleTime: 60_000,
  })
}

export function useMassEmailAudience(groupIds: number[], excludeGroupIds: number[]) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("mass-emails", "audience", groupIds, excludeGroupIds),
    queryFn: () => crm.post<MassEmailAudience>("/crm/mass-emails/audience", { group_ids: groupIds, exclude_group_ids: excludeGroupIds }),
    placeholderData: keepPreviousData,
  })
}

export function useMassEmailRecipients(id: number | null, params: { status: string; page: number }) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("mass-emails", id, "recipients", params),
    queryFn: () =>
      crm.get<{ recipients: MassEmailRecipient[]; total: number; page: number; per: number }>(
        `/crm/mass-emails/${id}/recipients${qs({ status: params.status, page: params.page })}`,
      ),
    enabled: Boolean(id),
    placeholderData: keepPreviousData,
  })
}

export function useMassEmailTestRecipients(enabled = true) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("mass-emails", "test-recipients"),
    queryFn: () => crm.get<MassEmailTestRecipient[]>("/crm/mass-emails/test-recipients"),
    enabled,
    staleTime: 5 * 60_000,
  })
}

/**
 * Writes (crm.mass_email unless noted; use with useCrmWrite):
 *
 *   crm.post<{ id: number }>("/crm/mass-emails", Partial<MassEmailDraft>)     a new draft
 *   crm.put<MassEmail>("/crm/mass-emails/{id}", MassEmailDraft)               drafts and scheduled emails only
 *   crm.del("/crm/mass-emails/{id}")                                         not while sending
 *   crm.post<{ id: number }>("/crm/mass-emails/{id}/duplicate")              a new draft from any email
 *   crm.post<MassEmail>("/crm/mass-emails/{id}/schedule", { at: ISO })       at least a few seconds ahead is fine
 *   crm.post<MassEmail>("/crm/mass-emails/{id}/unschedule")                  back to a draft
 *   crm.post<{ sent_to: string }>("/crm/mass-emails/{id}/test", { user_id }) to an SFLuv team member; subject "TEST: …"
 *   crm.post<{ html: string }>("/crm/mass-emails/preview", MassEmailDraft)   the email as it will look, unsaved
 *   crm.post<{ id: string; url: string }>("/crm/mass-emails/images", FormData with "image")   an image to put in an email
 *
 * Merge fields, in the subject and any block: {{first_name}}, {{last_name}},
 * {{name}}, {{email}}, each with an optional fallback: {{first_name | there}}.
 */
export const MASS_EMAIL_MERGE_FIELDS = ["first_name", "last_name", "name", "email"]
