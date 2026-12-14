"use client"

import { useState } from "react"
import { CalendarDays, Check, Contact, Loader2, Mail, Plus, RefreshCw, RotateCw, Unplug, Users, X } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Switch } from "@/components/ui/switch"
import { MailSetupProblem, useConnectGmail, useMailCallbackNotice } from "@/components/crm/inbox-shared"
import { ConfirmDialog, SettingsEmpty, SettingsError, SettingsLoading, toastFailure } from "@/components/crm/settings/shared"
import { toast } from "@/hooks/use-toast"
import { formatDate, timeAgo, useCrmWrite } from "@/lib/crm/api"
import { useCrmCan } from "@/components/crm/crm-shell"
import {
  lacksGoogleServices,
  useCrmContactSyncs,
  useCrmMailAccounts,
  type CrmContactSync,
  type CrmContactSyncResult,
  type CrmMailAccount,
} from "@/lib/crm/mail"

/**
 * The Google accounts a person has connected: Gmail, and since a later
 * sign-in, Calendar and Contacts on the same connection. Each is theirs
 * alone; the CRM reads it live for the inbox and keeps only threads linked
 * to records. Signing in again replaces a connection's sign-in, which is how
 * one made for mail alone gains the rest.
 */
export function MailAccountsSettings() {
  useMailCallbackNotice()
  const accounts = useCrmMailAccounts()
  const { connect, pending } = useConnectGmail()
  const [connectingFor, setConnectingFor] = useState<string | null>(null)
  const [disconnecting, setDisconnecting] = useState<CrmMailAccount | null>(null)
  const del = useCrmWrite((crm, id: number) => crm.del(`/crm/mail/accounts/${id}`))

  if (accounts.isPending) return <SettingsLoading rows={2} />
  if (accounts.isError) return <SettingsError error={accounts.error} onRetry={() => void accounts.refetch()} />

  const data = accounts.data
  const list = data.accounts ?? []
  const domain = data.domain || "sfluv.org"

  const start = (email?: string) => {
    setConnectingFor(email ?? "")
    void connect(email)
  }

  const confirmDisconnect = async () => {
    if (!disconnecting) return
    try {
      await del.mutateAsync(disconnecting.id)
      toast({ title: `Disconnected ${disconnecting.email}` })
      setDisconnecting(null)
    } catch (err) {
      toastFailure("Couldn't disconnect the account", err)
    }
  }

  return (
    <div className="space-y-4">
      {!data.configured && <MailSetupProblem problem={data.setup_problem} />}

      {list.length === 0 ? (
        <SettingsEmpty
          icon={Mail}
          title="No Google accounts connected"
          body={
            data.configured
              ? `Connect your ${domain} account to use the inbox, send mail from records, put meetings on your calendar and find people as you type.`
              : undefined
          }
          action={
            data.configured ? (
              <Button onClick={() => start()} disabled={pending}>
                {pending ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <Mail className="mr-1.5 h-4 w-4" />}
                Connect Google
              </Button>
            ) : undefined
          }
        />
      ) : (
        <>
          <div className="divide-y rounded-lg border">
            {list.map((a) => {
              const stale = a.status === "needs_auth"
              return (
                <div key={a.id} className="flex flex-wrap items-center gap-3 px-3 py-3 sm:px-4">
                  <Mail className="h-4 w-4 shrink-0 text-muted-foreground" />
                  <div className="min-w-0 flex-1 basis-48">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="truncate text-sm font-medium">{a.email}</span>
                      {stale ? <Badge variant="warning">Needs reconnecting</Badge> : <Badge variant="success">Connected</Badge>}
                    </div>
                    <p className="mt-0.5 text-xs text-muted-foreground">
                      Connected {formatDate(a.created_at)}
                      {a.last_synced_at ? ` · last checked for mail with contacts ${timeAgo(a.last_synced_at)}` : ""}
                    </p>
                    {stale && (
                      <p className="mt-0.5 text-xs text-amber-700 dark:text-amber-300">
                        {a.last_error || "Google no longer accepts this connection."} Its mail isn&apos;t shown until it&apos;s connected again.
                      </p>
                    )}
                    {!stale && <ServiceList account={a} />}
                  </div>
                  <div className="flex shrink-0 items-center gap-2">
                    {stale ? (
                      <Button size="sm" onClick={() => start(a.email)} disabled={pending || !data.configured}>
                        {pending && connectingFor === a.email ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <RotateCw className="mr-1.5 h-4 w-4" />}
                        Reconnect
                      </Button>
                    ) : (
                      lacksGoogleServices(a) && (
                        <Button
                          size="sm"
                          onClick={() => start(a.email)}
                          disabled={pending || !data.configured}
                          title="Sign in again to give this connection Calendar and Contacts too. It replaces the current sign-in."
                        >
                          {pending && connectingFor === a.email ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <Plus className="mr-1.5 h-4 w-4" />}
                          Add Calendar &amp; Contacts
                        </Button>
                      )
                    )}
                    <Button
                      size="sm"
                      variant="outline"
                      className="text-red-600 hover:bg-red-50 dark:hover:bg-red-950/30"
                      onClick={() => setDisconnecting(a)}
                      disabled={pending}
                    >
                      <Unplug className="mr-1.5 h-4 w-4" /> Disconnect
                    </Button>
                  </div>
                </div>
              )
            })}
          </div>
          {data.configured && (
            <Button variant="outline" onClick={() => start()} disabled={pending}>
              {pending && connectingFor === "" ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <Plus className="mr-1.5 h-4 w-4" />}
              Connect another account
            </Button>
          )}
        </>
      )}

      {disconnecting && (
        <ConfirmDialog
          open
          onOpenChange={(open) => !open && setDisconnecting(null)}
          title={`Disconnect ${disconnecting.email}?`}
          body={
            <>
              <p>
                The CRM stops reading this mailbox, calendar and contacts, and its access is revoked at Google. Nothing in Gmail, Calendar or
                Contacts is changed or deleted, and meetings already on the calendar stay there.
              </p>
              <p>
                Threads you already linked to records stay on them, and anyone who can see those records can still read them. You can connect
                the account again any time.
              </p>
            </>
          }
          confirmLabel="Disconnect"
          pending={del.isPending}
          onConfirm={() => void confirmDisconnect()}
        />
      )}
    </div>
  )
}

/** What a connection can be used for, each ticked or not. */
function ServiceList({ account }: { account: CrmMailAccount }) {
  const s = account.services
  const items = [
    { label: "Gmail", on: s ? s.mail : true, icon: Mail },
    { label: "Calendar", on: Boolean(s?.calendar), icon: CalendarDays },
    { label: "Contacts", on: Boolean(s?.contacts && s?.other_contacts), icon: Contact },
    { label: "Directory", on: Boolean(s?.directory), icon: Users },
  ]
  return (
    <ul className="mt-1.5 flex flex-wrap gap-x-3 gap-y-1 text-xs" aria-label="What this connection can use">
      {items.map((i) => (
        <li key={i.label} className={i.on ? "inline-flex items-center gap-1 text-foreground" : "inline-flex items-center gap-1 text-muted-foreground"}>
          {i.on ? <Check className="h-3 w-3 text-emerald-600" /> : <X className="h-3 w-3" />}
          <i.icon className="h-3 w-3" /> {i.label}
        </li>
      ))}
    </ul>
  )
}

function syncSummary(r: CrmContactSyncResult) {
  const parts = [
    r.added ? `${r.added} added` : "",
    r.linked ? `${r.linked} matched to contacts you had` : "",
    r.updated ? `${r.updated} updated` : "",
    r.skipped ? `${r.skipped} skipped` : "",
  ].filter(Boolean)
  return parts.length > 0 ? parts.join(", ") + "." : "Nothing new."
}

/** Each connection's Google Contacts sync: on or off, and run now. */
export function ContactSyncSettings() {
  const can = useCrmCan()
  const syncs = useCrmContactSyncs()
  const accounts = useCrmMailAccounts()
  const { connect, pending } = useConnectGmail()
  const [busy, setBusy] = useState<number | null>(null)
  const set = useCrmWrite((crm, args: { id: number; enabled: boolean }) =>
    crm.put<{ enabled: boolean; result?: CrmContactSyncResult; error?: string }>(`/crm/google/contacts/${args.id}`, { enabled: args.enabled }),
  )
  const run = useCrmWrite((crm, id: number) => crm.post<{ result: CrmContactSyncResult; error?: string }>(`/crm/google/contacts/${id}/sync`))

  if (syncs.isPending || accounts.isPending) return <SettingsLoading rows={1} />
  if (syncs.isError) return <SettingsError error={syncs.error} onRetry={() => void syncs.refetch()} />
  const list = syncs.data.accounts
  if (list.length === 0) {
    return <SettingsEmpty icon={Contact} title="No Google accounts connected" body="Connect one under Google accounts first." />
  }
  const accountOf = (s: CrmContactSync) => accounts.data?.accounts.find((a) => a.id === s.account_id)

  const report = (email: string, res: { result?: CrmContactSyncResult; error?: string }) => {
    if (res.error) toast({ title: `Contacts from ${email} didn't all come in`, description: res.error, variant: "destructive" })
    else if (res.result) toast({ title: `Synced ${email}`, description: syncSummary(res.result) })
  }

  return (
    <div className="divide-y rounded-lg border">
      {list.map((s) => {
        const account = accountOf(s)
        const capable = Boolean(account?.services?.contacts) && account?.status === "active"
        return (
          <div key={s.account_id} className="flex flex-wrap items-center gap-3 px-3 py-3 sm:px-4">
            <Contact className="h-4 w-4 shrink-0 text-muted-foreground" />
            <div className="min-w-0 flex-1 basis-48">
              <p className="truncate text-sm font-medium">{s.email}</p>
              <p className="mt-0.5 text-xs text-muted-foreground">
                {!capable
                  ? account?.status === "needs_auth"
                    ? "Needs connecting again."
                    : "This connection wasn't given Google Contacts. Sign in again to add it."
                  : s.enabled
                    ? `On · ${s.linked} contact${s.linked === 1 ? "" : "s"} linked${s.last_synced_at ? ` · last synced ${timeAgo(s.last_synced_at)}` : ""}`
                    : `Off${s.linked > 0 ? ` · ${s.linked} contact${s.linked === 1 ? "" : "s"} linked from before` : ""}`}
              </p>
              {s.last_error && <p className="mt-0.5 text-xs text-red-600">{s.last_error}</p>}
            </div>
            <div className="flex shrink-0 items-center gap-3">
              {capable ? (
                <>
                  {s.enabled && (
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={busy === s.account_id}
                      onClick={() => {
                        setBusy(s.account_id)
                        void run
                          .mutateAsync(s.account_id)
                          .then((res) => report(s.email, res ?? {}))
                          .catch((err) => toastFailure("Couldn't sync contacts", err))
                          .finally(() => setBusy(null))
                      }}
                    >
                      {busy === s.account_id ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <RefreshCw className="mr-1.5 h-4 w-4" />}
                      Sync now
                    </Button>
                  )}
                  <label className="flex items-center gap-2 text-sm">
                    <Switch
                      checked={s.enabled}
                      disabled={busy === s.account_id || (!s.enabled && !can.edit)}
                      onCheckedChange={(enabled) => {
                        setBusy(s.account_id)
                        void set
                          .mutateAsync({ id: s.account_id, enabled })
                          .then((res) => {
                            if (enabled && res) report(s.email, res)
                          })
                          .catch((err) => toastFailure("Couldn't change the sync", err))
                          .finally(() => setBusy(null))
                      }}
                      aria-label={`Sync contacts from ${s.email}`}
                    />
                    {busy === s.account_id && !run.isPending ? "Syncing…" : "Sync"}
                  </label>
                </>
              ) : (
                <Button size="sm" onClick={() => void connect(s.email)} disabled={pending}>
                  {pending ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <RotateCw className="mr-1.5 h-4 w-4" />}
                  Connect again
                </Button>
              )}
            </div>
          </div>
        )
      })}
    </div>
  )
}
