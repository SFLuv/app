"use client"

import { useState } from "react"
import Link from "next/link"
import { useRouter } from "next/navigation"
import { AlertTriangle, FileUp, Mails, MailX, Plus } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { InfoTip } from "@/components/ui/info-tip"
import { Skeleton } from "@/components/ui/skeleton"
import { CrmEmpty, CrmNoAccess, useCrmCan } from "@/components/crm/crm-shell"
import { crmErrorMessage } from "@/components/crm/parts"
import { AutomaticBadge, GroupFormDialog, ImportCsvDialog, sortGroups } from "@/components/crm/email-group-parts"
import { formatDate } from "@/lib/crm/api"
import { useEmailGroups } from "@/lib/crm/email"

const groupHref = (id: number) => `/crm/email-groups/${id}`

/** Every email group, automatic ones first, with how many each would reach. */
export function EmailGroups() {
  const can = useCrmCan()
  const router = useRouter()
  const groups = useEmailGroups(can.view)
  const [creating, setCreating] = useState(false)
  const [importing, setImporting] = useState(false)

  if (!can.view) return <CrmNoAccess what="email groups" />

  const items = sortGroups(groups.data?.groups ?? [])

  const actions = (
    <div className="flex flex-wrap items-center gap-2">
      {can.edit && can.import && (
        <Button variant="outline" onClick={() => setImporting(true)}>
          <FileUp className="mr-2 h-4 w-4" /> New group from CSV
        </Button>
      )}
      {can.edit && (
        <Button onClick={() => setCreating(true)}>
          <Plus className="mr-2 h-4 w-4" /> New group
        </Button>
      )}
    </div>
  )

  return (
    <div className="space-y-6">
      {groups.isError ? (
        <div className="flex items-center gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20">
          <AlertTriangle className="h-4 w-4 flex-shrink-0" />
          <span>Couldn&apos;t load email groups: {crmErrorMessage(groups.error)}</span>
        </div>
      ) : groups.isPending ? (
        <Card>
          <CardContent className="space-y-2 p-4">
            {Array.from({ length: 5 }).map((_, i) => (
              <Skeleton key={i} className="h-12 w-full" />
            ))}
          </CardContent>
        </Card>
      ) : items.length === 0 ? (
        <CrmEmpty
          icon={Mails}
          title="No email groups yet"
          body="Groups are lists of addresses for mass email. Make one by hand or from a CSV."
          action={can.edit ? actions : undefined}
        />
      ) : (
        <Card className="overflow-hidden">
          <CardHeader>
            <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2">
              <div className="min-w-0 space-y-1.5">
                <CardTitle role="heading" aria-level={2} className="flex items-center gap-2">
                  <Mails className="h-5 w-5 shrink-0" aria-hidden />
                  Email groups
                  <InfoTip>
                    Lists of addresses for mass email. Automatic groups keep themselves up to date; the rest are kept by hand. People
                    who declined email or unsubscribed stay in their groups, but mass email skips them.
                  </InfoTip>
                </CardTitle>
              </div>
              {actions}
            </div>
          </CardHeader>
          {/* The table runs edge to edge, straight under the header's rule. */}
          <CardContent className="overflow-x-auto p-0 [[data-card-header]+&]:pt-0">
            <table className="w-full min-w-[640px] text-sm">
              <thead>
                <tr>
                  <th className="py-3 pl-card pr-3 text-left text-xs font-medium text-muted-foreground">Group</th>
                  <th className="px-3 py-3 text-left text-xs font-medium text-muted-foreground">Members</th>
                  <th className="px-3 py-3 text-left text-xs font-medium text-muted-foreground">Will receive</th>
                  <th className="px-3 py-3 text-left text-xs font-medium text-muted-foreground">Won&apos;t receive</th>
                  <th className="py-3 pl-3 pr-card text-left text-xs font-medium text-muted-foreground">Updated</th>
                </tr>
              </thead>
              <tbody className={groups.isFetching ? "opacity-70" : undefined}>
                {items.map((g) => (
                  <tr
                    key={g.id}
                    className="cursor-pointer border-t transition-colors hover:bg-muted/30"
                    onClick={(e) => {
                      if ((e.target as HTMLElement).closest("a,button")) return
                      router.push(groupHref(g.id))
                    }}
                  >
                    <td className="max-w-[26rem] py-2.5 pl-card pr-3">
                      <span className="flex min-w-0 flex-wrap items-center gap-2">
                        <Link href={groupHref(g.id)} className="truncate font-medium hover:underline">
                          {g.name}
                        </Link>
                        {g.kind === "system" && <AutomaticBadge />}
                      </span>
                      {g.description ? <span className="mt-0.5 block truncate text-xs text-muted-foreground">{g.description}</span> : null}
                    </td>
                    <td className="px-3 py-2.5 tabular-nums">{g.member_count.toLocaleString()}</td>
                    <td className="px-3 py-2.5 tabular-nums">{g.mailable_count.toLocaleString()}</td>
                    <td className="px-3 py-2.5 tabular-nums">
                      {g.excluded_count > 0 ? (
                        <span className="inline-flex items-center gap-1 text-red-700 dark:text-red-300">
                          <MailX className="h-3.5 w-3.5" aria-hidden />
                          {g.excluded_count.toLocaleString()}
                        </span>
                      ) : (
                        <span className="text-muted-foreground">0</span>
                      )}
                    </td>
                    <td className="whitespace-nowrap py-2.5 pl-3 pr-card text-muted-foreground">{formatDate(g.updated_at)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </CardContent>
        </Card>
      )}

      <GroupFormDialog open={creating} onOpenChange={setCreating} onSaved={(id) => router.push(groupHref(id))} />
      <ImportCsvDialog open={importing} onOpenChange={setImporting} onCreated={(id) => router.push(groupHref(id))} />
    </div>
  )
}
