"use client"

import { keepPreviousData, useInfiniteQuery, useQuery } from "@tanstack/react-query"

import { qs, useCrmApi, useCrmKey } from "@/lib/crm/client"
import type { CrmRecordRef } from "@/lib/crm/api"

/**
 * Gmail in the CRM: types and queries. Mailboxes are read live from Gmail
 * through the backend with each person's own connection; only threads someone
 * links to a record are kept. Every route needs `can.mail`, which is off
 * during a warp.
 */

/**
 * What a Google connection was allowed to use. One sign-in covers them all;
 * a connection made before Calendar and Contacts were asked for has only
 * mail until it's connected again.
 */
export interface CrmGoogleServices {
  mail: boolean
  calendar: boolean
  contacts: boolean
  other_contacts: boolean
  directory: boolean
}

export interface CrmMailAccount {
  id: number
  email: string
  status: "active" | "needs_auth"
  last_error?: string
  last_synced_at?: string
  created_at: string
  /** Absent from an older server, which only asked for mail. */
  services?: CrmGoogleServices
}

/** Whether a connection is missing something one more sign-in would add. */
export function lacksGoogleServices(account: CrmMailAccount) {
  const s = account.services
  return !s || !s.calendar || !s.contacts || !s.other_contacts
}

export interface CrmMailAccounts {
  accounts: CrmMailAccount[]
  /** Whether this server can connect Gmail at all (OAuth app and key set). */
  configured: boolean
  /** The Workspace domain accounts must be in (sfluv.org). */
  domain: string
  setup_problem?: string
  /** Set on a local stack using the mock Gmail: its control panel. */
  mock_url?: string
}

/** A Gmail folder, or one of the person's own labels by name: "label:Partners". */
export type CrmMailFolder = "inbox" | "starred" | "important" | "sent" | "drafts" | "spam" | "trash" | "all" | `label:${string}`

/**
 * Quick filters. The first three are Gmail searches; the rest are about the
 * CRM: threads linked to a record, not linked, or with a contact to link.
 */
export type CrmMailFilter = "unread" | "starred" | "attachments" | "linked" | "unlinked" | "suggested"

export interface CrmMailLabel {
  id: string
  name: string
  text_color?: string
  background_color?: string
}

/** One account in the inbox picker: its counts and its own labels. */
export interface CrmMailAccountOverview {
  account_id: number
  email: string
  inbox_unread: number
  spam_unread: number
  drafts: number
  labels: CrmMailLabel[]
  problem?: string
  code?: "needs_auth" | "rate_limited" | "error"
}

export interface CrmMailListItem {
  account_id: number
  account_email: string
  /** Gmail's thread id. */
  thread_id: string
  subject: string
  /** Display name of the latest message's sender. */
  from: string
  participants: string[]
  snippet: string
  date: string
  unread: boolean
  starred: boolean
  message_count: number
  labels: string[]
  /** Records the thread is linked to that the viewer can see. */
  linked: CrmRecordRef[]
  /** Contacts the viewer can see whose address is on the thread, not yet linked. */
  suggested: CrmRecordRef[]
}

export interface CrmMailThreadsPage {
  items: CrmMailListItem[]
  /** Accounts that couldn't be read this time. */
  problems: { account_id: number; email: string; problem: string; code?: "needs_auth" | "rate_limited" | "error" }[]
  next_page?: string
}

export interface CrmMailAttachmentInfo {
  id: string
  name: string
  mime: string
  size: number
}

export interface CrmMailParsedMessage {
  /** Gmail's message id. */
  id: string
  thread_id: string
  from: string
  from_email: string
  to: string[]
  cc: string[]
  /** Only on the sender's own copy, as on a draft. */
  bcc?: string[]
  subject: string
  date: string
  snippet: string
  body_text: string
  body_html: string
  attachments: CrmMailAttachmentInfo[]
  labels: string[]
}

export interface CrmMailThreadDetail {
  account_id: number
  account_email: string
  thread_id: string
  /** The CRM's id for the saved copy, when the thread is linked (0 otherwise). */
  crm_thread_id: number
  messages: CrmMailParsedMessage[]
  linked: CrmRecordRef[]
  suggested: CrmRecordRef[]
  /** Everyone on the thread except the account itself. */
  participants: string[]
}

export interface CrmMailSendAs {
  sendAsEmail: string
  displayName: string
  isDefault: boolean
  isPrimary: boolean
  verificationStatus?: string
  /** The address's Gmail signature, as HTML. */
  signature?: string
}

export interface CrmMailTemplate {
  id: number
  name: string
  subject: string
  body: string
  shared: boolean
  owner?: { id: string; name: string; email: string }
  mine: boolean
  updated_at: string
}

export interface CrmMailSendRequest {
  account_id: number
  from?: string
  to: string[]
  cc?: string[]
  bcc?: string[]
  subject: string
  body_text: string
  body_html?: string
  reply_to?: { thread_id: string; message_id: string }
  /** The Gmail draft this continues: saving replaces it, sending discards it. */
  draft?: { message_id: string }
  links?: { kind: string; id: number }[]
  attachments?: { name: string; mime: string; data: string }[]
}

export function useCrmMailAccounts(enabled = true) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({ queryKey: key("mail", "accounts"), queryFn: () => crm.get<CrmMailAccounts>("/crm/mail/accounts"), enabled })
}

/** One connection's Google Contacts sync, as its owner sees it. */
export interface CrmContactSync {
  account_id: number
  email: string
  enabled: boolean
  last_synced_at?: string
  last_error?: string
  /** CRM contacts tied to Google contacts in this account. */
  linked: number
}

/** What one pass of a contact sync did. */
export interface CrmContactSyncResult {
  added: number
  linked: number
  updated: number
  skipped: number
}

export function useCrmContactSyncs(enabled = true) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("google", "contact-syncs"),
    queryFn: () => crm.get<{ accounts: CrmContactSync[] }>("/crm/google/contacts"),
    enabled,
  })
}

/** Which of the person's Google accounts already hold this CRM contact. */
export function useCrmContactGoogle(contactId: number, enabled = true) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("google", "contact", contactId),
    queryFn: () => crm.get<{ accounts: number[] }>(`/crm/records/contact/${contactId}/google`),
    enabled: enabled && contactId > 0,
  })
}

/** Unread counts and labels for every account; the inbox picker and folder list. */
export function useCrmMailOverview(enabled = true) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("mail", "overview"),
    queryFn: () => crm.get<{ accounts: CrmMailAccountOverview[] }>("/crm/mail/overview"),
    enabled,
    refetchInterval: 60_000,
    refetchIntervalInBackground: false,
    staleTime: 20_000,
  })
}

export function useCrmMailThreads(params: { folder: CrmMailFolder; account: number | "all"; q: string; filter?: CrmMailFilter | "" }, enabled = true) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useInfiniteQuery({
    queryKey: key("mail", "threads", params),
    initialPageParam: "",
    queryFn: ({ pageParam }) =>
      crm.get<CrmMailThreadsPage>(
        `/crm/mail/threads${qs({ folder: params.folder, account: String(params.account), q: params.q, filter: params.filter || "", page: pageParam })}`,
      ),
    getNextPageParam: (last) => last.next_page || undefined,
    placeholderData: keepPreviousData,
    // New mail shows up without a reload while the inbox is open.
    refetchInterval: 45_000,
    refetchIntervalInBackground: false,
    enabled,
  })
}

export function useCrmMailThread(accountId: number | null, threadId: string | null) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("mail", "thread", accountId, threadId),
    queryFn: () => crm.get<CrmMailThreadDetail>(`/crm/mail/accounts/${accountId}/threads/${encodeURIComponent(threadId ?? "")}`),
    enabled: Boolean(accountId && threadId),
  })
}

export function useCrmMailSendAs(accountId: number | null) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({
    queryKey: key("mail", "send-as", accountId),
    queryFn: () => crm.get<CrmMailSendAs[]>(`/crm/mail/accounts/${accountId}/send-as`),
    enabled: Boolean(accountId),
    staleTime: 10 * 60_000,
  })
}

export function useCrmMailTemplates(enabled = true) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({ queryKey: key("mail", "templates"), queryFn: () => crm.get<CrmMailTemplate[]>("/crm/mail/templates"), enabled })
}

export function useCrmMailSettings(enabled = true) {
  const crm = useCrmApi()
  const key = useCrmKey()
  return useQuery({ queryKey: key("mail", "settings"), queryFn: () => crm.get<{ auto_link: boolean }>("/crm/mail/settings"), enabled })
}

/** The link that downloads one attachment through the backend. */
export function attachmentPath(accountId: number, messageId: string, att: CrmMailAttachmentInfo) {
  return `/crm/mail/accounts/${accountId}/messages/${encodeURIComponent(messageId)}/attachments/${encodeURIComponent(att.id)}${qs({ name: att.name })}`
}

/** Reads a file as base64 for an attachment. */
export function fileToBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => {
      const result = String(reader.result ?? "")
      resolve(result.slice(result.indexOf(",") + 1))
    }
    reader.onerror = () => reject(reader.error)
    reader.readAsDataURL(file)
  })
}

/**
 * Fills a template's merge fields from a record: {{contact.first_name}},
 * {{contact.last_name}}, {{contact.email}}, {{organization.name}},
 * {{deal.name}}, {{deal.amount}}, {{me.name}}, each with an optional fallback:
 * {{contact.first_name | there}}.
 */
export function fillMergeFields(text: string, values: Record<string, string | undefined>) {
  return text.replace(/\{\{\s*([a-z_.]+)\s*(?:\|\s*([^}]*?)\s*)?\}\}/gi, (_, key: string, fallback?: string) => {
    const value = values[key.toLowerCase()]
    return value && value.trim() ? value : (fallback ?? "")
  })
}

export const MERGE_FIELDS = [
  "contact.first_name",
  "contact.last_name",
  "contact.full_name",
  "contact.email",
  "organization.name",
  "deal.name",
  "deal.amount",
  "me.name",
  "me.email",
]
