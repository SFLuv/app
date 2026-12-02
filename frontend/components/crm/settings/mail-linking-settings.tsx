"use client"

import { useState } from "react"
import Link from "next/link"
import { Info, Loader2 } from "lucide-react"

import { Label } from "@/components/ui/label"
import { Switch } from "@/components/ui/switch"
import { useCrmCan } from "@/components/crm/crm-shell"
import { SettingsAlert, SettingsError, SettingsLoading, toastFailure } from "@/components/crm/settings/shared"
import { toast } from "@/hooks/use-toast"
import { useCrmWrite } from "@/lib/crm/api"
import { useCrmMailAccounts, useCrmMailSettings } from "@/lib/crm/mail"

/**
 * Whether threads with your contacts are only suggested (the default) or
 * linked for you. Linking shares a thread with everyone who can see the
 * contact, so the choice is the person's own and says so plainly.
 */
export function MailLinkingSettings() {
  const can = useCrmCan()
  const settings = useCrmMailSettings()
  const accounts = useCrmMailAccounts()
  const [optimistic, setOptimistic] = useState<boolean | null>(null)
  const save = useCrmWrite((crm, autoLink: boolean) => crm.put<{ auto_link: boolean }>("/crm/mail/settings", { auto_link: autoLink }))

  if (settings.isPending) return <SettingsLoading rows={1} />
  if (settings.isError) return <SettingsError error={settings.error} onRetry={() => void settings.refetch()} />

  const on = optimistic ?? settings.data.auto_link
  const noAccounts = accounts.isSuccess && (accounts.data.accounts ?? []).length === 0

  const change = async (next: boolean) => {
    setOptimistic(next)
    try {
      await save.mutateAsync(next)
      toast({ title: next ? "Mail with your contacts is linked automatically" : "Mail with your contacts is only suggested now" })
    } catch (err) {
      toastFailure("Couldn't save the setting", err)
    } finally {
      setOptimistic(null)
    }
  }

  return (
    <div className="space-y-4">
      <div className="flex items-start justify-between gap-4 rounded-lg border p-4">
        <div className="min-w-0 space-y-1">
          <Label htmlFor="crm-mail-auto-link">Link mail with my contacts automatically</Label>
          <p className="text-sm text-muted-foreground">{on ? "On." : "Off: threads are only suggested."}</p>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          {save.isPending && <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" aria-label="Saving" />}
          <Switch id="crm-mail-auto-link" checked={on} onCheckedChange={(next) => void change(next)} disabled={save.isPending} />
        </div>
      </div>

      <div className="grid gap-3 sm:grid-cols-2">
        <div className={on ? "rounded-lg border p-3 opacity-70" : "rounded-lg border border-primary/30 bg-primary/5 p-3"}>
          <p className="text-sm font-medium">Off (the default)</p>
          <p className="mt-1 text-sm text-muted-foreground">
            When a thread in your inbox includes someone who&apos;s a contact you can see, it shows &ldquo;Suggested: their name&rdquo;.
            Nothing is saved in the CRM until you click it.
          </p>
        </div>
        <div className={on ? "rounded-lg border border-primary/30 bg-primary/5 p-3" : "rounded-lg border p-3 opacity-70"}>
          <p className="text-sm font-medium">On</p>
          <p className="mt-1 text-sm text-muted-foreground">
            Every ten minutes, threads from the last two days in your connected accounts are linked to any contact on them that you can
            edit. Anyone who can see those contacts can read those threads.
          </p>
        </div>
      </div>

      <ul className="space-y-1.5 text-sm text-muted-foreground">
        <li className="flex gap-2">
          <Info className="mt-0.5 h-4 w-4 shrink-0" />
          <span>It covers mail you send as well as mail you receive. Drafts, spam and trash are left out.</span>
        </li>
        <li className="flex gap-2">
          <Info className="mt-0.5 h-4 w-4 shrink-0" />
          <span>
            Unlinking a thread takes it off the contact, but while it&apos;s still under two days old the next pass can link it again.
          </span>
        </li>
        <li className="flex gap-2">
          <Info className="mt-0.5 h-4 w-4 shrink-0" />
          <span>It only links to contacts. Linking to organizations and deals is always done by hand, from the inbox.</span>
        </li>
      </ul>

      {on && !can.edit && (
        <SettingsAlert tone="warning">
          <p>You can&apos;t edit records in the CRM, so nothing will be linked automatically.</p>
        </SettingsAlert>
      )}
      {noAccounts && (
        <p className="text-sm text-muted-foreground">
          You haven&apos;t connected a Gmail account yet, so this has nothing to work on.{" "}
          <Link href="/crm/settings?section=mail" className="font-medium text-primary hover:underline">
            Connect one
          </Link>
          .
        </p>
      )}
    </div>
  )
}
