"use client"

import { useState } from "react"
import Link from "next/link"
import { AlertTriangle, Loader2, Mails, Plus, Search, X } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { useToast } from "@/hooks/use-toast"
import { useCrmCan } from "@/components/crm/crm-shell"
import { crmErrorMessage } from "@/components/crm/parts"
import { AutomaticBadge, ConsentStatus, sortGroups } from "@/components/crm/email-group-parts"
import { useCrmWrite } from "@/lib/crm/api"
import { useContactEmailGroups, useEmailGroups, type ContactEmailGroup, type EmailGroupAddResult } from "@/lib/crm/email"

/** Picks a manual group the contact isn't in yet. */
function AddToGroupPicker({ exclude, onPick }: { exclude: number[]; onPick: (group: { id: number; name: string }) => void }) {
  const [open, setOpen] = useState(false)
  const [q, setQ] = useState("")
  const groups = useEmailGroups(open)
  const choices = sortGroups(groups.data?.groups ?? []).filter(
    (g) => g.kind === "manual" && !exclude.includes(g.id) && (!q || g.name.toLowerCase().includes(q.toLowerCase())),
  )

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next)
        if (!next) setQ("")
      }}
    >
      <PopoverTrigger asChild>
        <Button variant="ghost" size="sm" className="h-7 px-2">
          <Plus className="mr-1 h-3.5 w-3.5" /> Add to group
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-72 p-2">
        <div className="relative">
          <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
          <Input autoFocus className="h-9 pl-9" placeholder="Search groups" aria-label="Search groups" value={q} onChange={(e) => setQ(e.target.value)} />
        </div>
        <div className="mt-2 max-h-72 overflow-y-auto">
          {groups.isPending ? (
            <p className="flex items-center gap-2 px-2 py-3 text-sm text-muted-foreground">
              <Loader2 className="h-4 w-4 animate-spin" /> Loading groups…
            </p>
          ) : groups.isError ? (
            <p className="px-2 py-3 text-sm text-red-600">{crmErrorMessage(groups.error)}</p>
          ) : choices.length === 0 ? (
            <p className="px-2 py-3 text-sm text-muted-foreground">
              {q ? "No group matches." : "They're in every group that can be added to by hand."}
            </p>
          ) : (
            choices.map((g) => (
              <button
                key={g.id}
                type="button"
                className="flex w-full flex-col rounded-md px-2 py-1.5 text-left text-sm hover:bg-muted"
                onClick={() => {
                  onPick(g)
                  setOpen(false)
                  setQ("")
                }}
              >
                <span className="block w-full truncate font-medium">{g.name}</span>
                <span className="block text-xs text-muted-foreground">
                  {g.member_count.toLocaleString()} {g.member_count === 1 ? "member" : "members"}
                </span>
              </button>
            ))
          )}
        </div>
      </PopoverContent>
    </Popover>
  )
}

/**
 * A contact's email groups, and whether each of their addresses gets mass
 * email, so it's plain at a glance when someone won't.
 */
export function EmailGroupsPanel({ contactId }: { contactId: number }) {
  const can = useCrmCan()
  const { toast } = useToast()
  const data = useContactEmailGroups(contactId)
  const add = useCrmWrite((crm, groupId: number) =>
    crm.post<EmailGroupAddResult>(`/crm/email-groups/${groupId}/members`, { members: [], contact_ids: [contactId] }),
  )
  const remove = useCrmWrite((crm, group: ContactEmailGroup) =>
    crm.post<{ removed: number }>(`/crm/email-groups/${group.id}/members/remove`, { emails: group.emails }),
  )

  const groups = sortGroups(data.data?.groups ?? [])
  const addresses = data.data?.addresses ?? []

  const addTo = async (group: { id: number; name: string }) => {
    try {
      const res = await add.mutateAsync(group.id)
      if (res.added > 0) toast({ title: `Added to ${group.name}` })
      else if (res.already > 0) toast({ title: `Already in ${group.name}` })
      else toast({ title: `Not added to ${group.name}`, description: "The contact has no usable email address.", variant: "destructive" })
    } catch (err) {
      toast({ title: "Couldn't add them", description: crmErrorMessage(err), variant: "destructive" })
    }
  }

  const removeFrom = async (group: ContactEmailGroup) => {
    try {
      await remove.mutateAsync(group)
      toast({ title: `Removed from ${group.name}` })
    } catch (err) {
      toast({ title: "Couldn't remove them", description: crmErrorMessage(err), variant: "destructive" })
    }
  }

  return (
    <Card>
      <CardHeader className="flex flex-row items-center justify-between gap-2 space-y-0">
        <CardTitle className="flex items-center gap-2 text-lg">
          <Mails className="h-4 w-4 text-muted-foreground" aria-hidden />
          Email groups
        </CardTitle>
        {can.edit && addresses.length > 0 && <AddToGroupPicker exclude={groups.map((g) => g.id)} onPick={(g) => void addTo(g)} />}
      </CardHeader>
      <CardContent className="space-y-4">
        {data.isPending ? (
          <p className="text-sm text-muted-foreground">Loading…</p>
        ) : data.isError ? (
          <div className="flex items-center gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20">
            <AlertTriangle className="h-4 w-4 flex-shrink-0" />
            <span>{crmErrorMessage(data.error)}</span>
          </div>
        ) : (
          <>
            {addresses.length === 0 ? (
              <p className="text-sm text-muted-foreground">No email address, so they can&apos;t be in an email group.</p>
            ) : (
              <ul className="space-y-2">
                {addresses.map((a) => (
                  <li key={a.email} className="space-y-1">
                    <span className="block truncate text-sm font-medium">{a.email}</span>
                    <ConsentStatus consent={a.consent} note={a.consent_note} inline />
                  </li>
                ))}
              </ul>
            )}

            {groups.length === 0 ? (
              addresses.length > 0 && <p className="text-sm text-muted-foreground">Not in any email group.</p>
            ) : (
              <ul className="space-y-2 border-t pt-3">
                {groups.map((g) => {
                  const removable = g.kind === "manual" && g.can_remove && can.edit
                  return (
                    <li key={g.id} className="group flex items-start justify-between gap-2">
                      <span className="min-w-0">
                        <span className="flex flex-wrap items-center gap-1.5">
                          <Link href={`/crm/email-groups/${g.id}`} className="truncate text-sm font-medium hover:underline">
                            {g.name}
                          </Link>
                          {g.kind === "system" && <AutomaticBadge />}
                        </span>
                        {/* Which address is in it matters only when there's more than one. */}
                        {addresses.length > 1 && g.emails.length > 0 && (
                          <span className="block truncate text-xs text-muted-foreground">{g.emails.join(", ")}</span>
                        )}
                      </span>
                      {removable && (
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon"
                          aria-label={`Remove from ${g.name}`}
                          disabled={remove.isPending}
                          onClick={() => void removeFrom(g)}
                          className="h-7 w-7 shrink-0 text-muted-foreground opacity-0 hover:text-red-600 focus-visible:opacity-100 group-hover:opacity-100"
                        >
                          <X className="h-3.5 w-3.5" />
                        </Button>
                      )}
                    </li>
                  )
                })}
              </ul>
            )}
          </>
        )}
      </CardContent>
    </Card>
  )
}
