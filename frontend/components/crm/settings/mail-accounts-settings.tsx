"use client"

import { useState } from "react"
import { Loader2, Mail, Plus, RotateCw, Unplug } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { CrmEmpty } from "@/components/crm/crm-shell"
import { MailSetupProblem, useConnectGmail, useMailCallbackNotice } from "@/components/crm/inbox-shared"
import { ConfirmDialog, SettingsError, SettingsLoading, toastFailure } from "@/components/crm/settings/shared"
import { toast } from "@/hooks/use-toast"
import { formatDate, timeAgo, useCrmWrite } from "@/lib/crm/api"
import { useCrmMailAccounts, type CrmMailAccount } from "@/lib/crm/mail"

/**
 * The Gmail accounts a person has connected. Each is theirs alone; the CRM
 * reads it live for the inbox and keeps only threads linked to records.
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
      <div className="space-y-2 text-sm text-muted-foreground">
        <p>
          Only {domain} Google accounts can be connected, and you can connect several. Each one is yours alone: nobody else can open it,
          including a CRM admin viewing the CRM as you.
        </p>
        <p>
          The inbox reads your mail live from Gmail; it isn&apos;t copied into the CRM. A thread is saved only when you link it to a record,
          and then anyone who can see that record can read it.
        </p>
      </div>

      {!data.configured && <MailSetupProblem problem={data.setup_problem} />}

      {list.length === 0 ? (
        <CrmEmpty
          icon={Mail}
          title="No Gmail accounts connected"
          body={data.configured ? `Connect your ${domain} account to use the inbox and send mail from records.` : undefined}
          action={
            data.configured ? (
              <Button onClick={() => start()} disabled={pending}>
                {pending ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <Mail className="mr-1.5 h-4 w-4" />}
                Connect Gmail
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
                  </div>
                  <div className="flex shrink-0 items-center gap-2">
                    {stale && (
                      <Button size="sm" onClick={() => start(a.email)} disabled={pending || !data.configured}>
                        {pending && connectingFor === a.email ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <RotateCw className="mr-1.5 h-4 w-4" />}
                        Reconnect
                      </Button>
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
              <p>The CRM stops reading this mailbox, and its access is revoked at Google. Nothing in Gmail is changed or deleted.</p>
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
