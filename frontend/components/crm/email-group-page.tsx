"use client"

import { useEffect, useMemo, useState } from "react"
import Link from "next/link"
import { useRouter } from "next/navigation"
import {
  AlertTriangle,
  ArrowLeft,
  CircleUserRound,
  Download,
  EllipsisVertical,
  Loader2,
  Mails,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  Trash2,
  Upload,
  UserPlus,
  Users,
  X,
} from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { InfoTip } from "@/components/ui/info-tip"
import { Checkbox } from "@/components/ui/checkbox"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Textarea } from "@/components/ui/textarea"
import { useToast } from "@/hooks/use-toast"
import { CrmEmpty, CrmNoAccess, useCrmCan } from "@/components/crm/crm-shell"
import { crmErrorMessage, RecordLink } from "@/components/crm/parts"
import { RecordPicker, useDebounced } from "@/components/crm/record-picker"
import {
  addSummary,
  AutomaticBadge,
  ConsentStatus,
  GroupFormDialog,
  ImportCsvDialog,
  parseAddresses,
  systemGroupSource,
} from "@/components/crm/email-group-parts"
import { CrmError, useCrmApi } from "@/lib/crm/client"
import { formatDate, useCrmWrite, type CrmRecordRef } from "@/lib/crm/api"
import {
  useEmailGroup,
  useEmailGroupMembers,
  type EmailGroup,
  type EmailGroupAddResult,
  type EmailGroupMember,
  type EmailGroupMemberFilter,
} from "@/lib/crm/email"
import { cn } from "@/lib/utils"

const PER_PAGE = 50

const SOURCE_LABEL: Record<EmailGroupMember["source"], string> = {
  manual: "Added by hand",
  import: "Imported",
  system: "Automatic",
}

function fileSlug(name: string) {
  return (
    name
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, "-")
      .replace(/^-+|-+$/g, "") || "group"
  )
}

// ── Adding members ───────────────────────────────────────────────────────────

/** Typed or pasted addresses, and CRM contacts, added in one go. */
function AddMembersDialog({
  open,
  onOpenChange,
  group,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  group: EmailGroup
}) {
  const { toast } = useToast()
  const [text, setText] = useState("")
  const [contacts, setContacts] = useState<CrmRecordRef[]>([])
  const [invalid, setInvalid] = useState<string[]>([])
  const add = useCrmWrite((crm, body: { members: { email: string; name: string }[]; contact_ids: number[] }) =>
    crm.post<EmailGroupAddResult>(`/crm/email-groups/${group.id}/members`, body),
  )
  const addresses = useMemo(() => parseAddresses(text), [text])

  useEffect(() => {
    if (!open) return
    setText("")
    setContacts([])
    setInvalid([])
  }, [open])

  const submit = async () => {
    try {
      const res = await add.mutateAsync({ members: addresses, contact_ids: contacts.map((c) => c.id) })
      toast({ title: `Added to ${group.name}`, description: addSummary(res) })
      if (res.invalid.length > 0) {
        // Leave only what didn't go in, so it can be fixed and tried again.
        setInvalid(res.invalid)
        setText(res.invalid.join("\n"))
        setContacts([])
      } else {
        onOpenChange(false)
      }
    } catch (err) {
      toast({ title: "Couldn't add them", description: crmErrorMessage(err), variant: "destructive" })
    }
  }

  const count = addresses.length + contacts.length

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Add to {group.name}</DialogTitle>
          <DialogDescription>
            Anyone can be added. People who declined email or unsubscribed are added too, and shown as not receiving.
          </DialogDescription>
        </DialogHeader>
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault()
            if (count > 0) void submit()
          }}
        >
          <div className="space-y-1.5">
            <Label htmlFor="add-addresses">Email addresses</Label>
            <Textarea
              id="add-addresses"
              autoFocus
              rows={5}
              value={text}
              onChange={(e) => {
                setText(e.target.value)
                setInvalid([])
              }}
              placeholder={"one@example.org, two@example.org\nor one per line"}
            />
            <p className="text-xs text-muted-foreground">
              Separate them with commas, spaces or new lines. &quot;Name &lt;address&gt;&quot; keeps the name.
              {addresses.length > 0 && ` ${addresses.length.toLocaleString()} ${addresses.length === 1 ? "address" : "addresses"}.`}
            </p>
          </div>

          <div className="space-y-2">
            <Label>CRM contacts</Label>
            <div className="flex flex-wrap items-center gap-2">
              {contacts.map((c) => (
                <Badge key={c.id} variant="outline" className="gap-1.5 font-medium">
                  {c.title}
                  <button
                    type="button"
                    aria-label={`Leave out ${c.title}`}
                    className="rounded-full hover:opacity-70"
                    onClick={() => setContacts(contacts.filter((x) => x.id !== c.id))}
                  >
                    <X className="h-3 w-3" />
                  </button>
                </Badge>
              ))}
              <RecordPicker
                kinds={["contact"]}
                exclude={contacts.map((c) => ({ kind: c.kind, id: c.id }))}
                onPick={(r) => setContacts([...contacts, r])}
                placeholder="Search contacts"
                trigger={
                  <Button type="button" variant="outline" size="sm">
                    <Plus className="mr-1 h-3.5 w-3.5" /> Pick a contact
                  </Button>
                }
              />
            </div>
            <p className="text-xs text-muted-foreground">Adds each contact&apos;s first email address.</p>
          </div>

          {invalid.length > 0 && (
            <div className="flex items-center gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20">
              <AlertTriangle className="h-4 w-4 flex-shrink-0" />
              <span>
                {invalid.length === 1 ? "This isn't an email address" : `These ${invalid.length} aren't email addresses`}, so{" "}
                {invalid.length === 1 ? "it wasn't" : "they weren't"} added. Fix {invalid.length === 1 ? "it" : "them"} above, or close.
              </span>
            </div>
          )}

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              {invalid.length > 0 ? "Close" : "Cancel"}
            </Button>
            <Button type="submit" disabled={count === 0 || add.isPending}>
              {add.isPending && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
              Add{count > 0 ? ` ${count.toLocaleString()}` : ""}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

// ── The page ─────────────────────────────────────────────────────────────────

/** One email group: what it is, who's in it and whether each of them gets mass email. */
export function EmailGroupPage({ id }: { id: number }) {
  const can = useCrmCan()
  const router = useRouter()
  const crm = useCrmApi()
  const { toast } = useToast()
  const valid = Number.isInteger(id) && id > 0
  const query = useEmailGroup(can.view && valid ? id : null)

  const [q, setQ] = useState("")
  const search = useDebounced(q, 300)
  const [filter, setFilter] = useState<EmailGroupMemberFilter>("all")
  const [page, setPage] = useState(1)
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [dialog, setDialog] = useState<"" | "add" | "import" | "rename" | "delete" | "remove">("")
  // The selection as it was when "Remove" was pressed, so the confirm doesn't change under it.
  const [removing, setRemoving] = useState<string[]>([])
  const [exporting, setExporting] = useState(false)

  const members = useEmailGroupMembers(can.view && valid ? id : null, { q: search, filter, page, per: PER_PAGE })
  const removeMembers = useCrmWrite((api, emails: string[]) =>
    api.post<{ removed: number }>(`/crm/email-groups/${id}/members/remove`, { emails }),
  )
  const deleteGroup = useCrmWrite((api) => api.del(`/crm/email-groups/${id}`))

  useEffect(() => setPage(1), [search, filter])
  useEffect(() => setSelected(new Set()), [search, filter, page])

  const total = members.data?.total ?? 0
  const pages = Math.max(1, Math.ceil(total / PER_PAGE))
  // Removing the last members on the last page would otherwise leave an empty page.
  useEffect(() => {
    if (members.data && page > pages) setPage(pages)
  }, [members.data, page, pages])

  if (!can.view) return <CrmNoAccess what="email groups" />

  const group = query.data
  if (!valid || query.isError) {
    const missing = !valid || (query.error instanceof CrmError && (query.error.status === 404 || query.error.status === 403))
    return (
      <CrmEmpty
        icon={missing ? Mails : AlertTriangle}
        title={missing ? "This group isn't available" : "The group couldn't load"}
        body={missing ? "It may have been deleted." : crmErrorMessage(query.error)}
        action={
          <Button variant="outline" asChild>
            <Link href="/crm/email-groups">Back to email groups</Link>
          </Button>
        }
      />
    )
  }
  if (query.isPending || !group) {
    return (
      <div className="space-y-6">
        <Skeleton className="h-44 w-full rounded-xl" />
        <Skeleton className="h-96 w-full rounded-xl" />
      </div>
    )
  }

  const manual = group.kind === "manual"
  const editable = manual && can.edit
  const items = members.data?.members ?? []
  const allSelected = items.length > 0 && items.every((m) => selected.has(m.email))
  const searching = Boolean(search) || filter !== "all"

  const remove = async (emails: string[]) => {
    try {
      const res = await removeMembers.mutateAsync(emails)
      toast({
        title:
          emails.length === 1
            ? `Removed ${emails[0]}`
            : `Removed ${res.removed.toLocaleString()} ${res.removed === 1 ? "member" : "members"}`,
      })
      setSelected(new Set())
      setDialog("")
    } catch (err) {
      toast({ title: "Couldn't remove them", description: crmErrorMessage(err), variant: "destructive" })
    }
  }

  const download = async () => {
    setExporting(true)
    try {
      const res = await crm.raw(`/crm/email-groups/${id}/export`)
      const blob = await res.blob()
      const url = URL.createObjectURL(blob)
      const a = document.createElement("a")
      a.href = url
      a.download = `sfluv-email-group-${fileSlug(group.name)}-${new Date().toISOString().slice(0, 10)}.csv`
      document.body.appendChild(a)
      a.click()
      a.remove()
      URL.revokeObjectURL(url)
    } catch (err) {
      toast({ title: "Couldn't export", description: crmErrorMessage(err), variant: "destructive" })
    } finally {
      setExporting(false)
    }
  }

  const stats: { label: string; value: number; alert?: boolean }[] = [
    { label: "Members", value: group.member_count },
    { label: "Will receive", value: group.mailable_count },
    { label: "Won't receive", value: group.excluded_count, alert: group.excluded_count > 0 },
  ]

  return (
    <div className="space-y-6">
      <Card>
        <CardHeader className="gap-4 sm:flex-row sm:items-start sm:justify-between">
          <div className="min-w-0 space-y-2">
            <Link
              href="/crm/email-groups"
              className="inline-flex items-center gap-1 text-xs font-medium text-muted-foreground hover:text-foreground"
            >
              <ArrowLeft className="h-3 w-3" /> Email groups
            </Link>
            <CardTitle role="heading" aria-level={2} className="flex flex-wrap items-center gap-2">
              <Mails className="h-5 w-5 shrink-0" aria-hidden />
              <span className="min-w-0 break-words">{group.name}</span>
              {!manual && <AutomaticBadge />}
            </CardTitle>
            {group.description ? <CardDescription className="whitespace-pre-wrap">{group.description}</CardDescription> : null}
          </div>
          <div className="flex shrink-0 flex-wrap items-center gap-2">
            {editable && (
              <Button size="sm" onClick={() => setDialog("add")}>
                <UserPlus className="mr-1.5 h-4 w-4" /> Add members
              </Button>
            )}
            {manual && can.import && (
              <Button variant="outline" size="sm" onClick={() => setDialog("import")}>
                <Upload className="mr-1.5 h-4 w-4" /> Import CSV
              </Button>
            )}
            {can.export && (
              <Button variant="outline" size="sm" onClick={() => void download()} disabled={exporting}>
                {exporting ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <Download className="mr-1.5 h-4 w-4" />}
                Export CSV
              </Button>
            )}
            {manual && (can.edit || can.delete) && (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button variant="ghost" size="icon" className="h-9 w-9" aria-label="More group options">
                    <EllipsisVertical className="h-4 w-4" />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  {can.edit && (
                    <DropdownMenuItem onSelect={() => setDialog("rename")}>
                      <Pencil /> Rename
                    </DropdownMenuItem>
                  )}
                  {can.delete && (
                    <>
                      {can.edit && <DropdownMenuSeparator />}
                      <DropdownMenuItem destructive onSelect={() => setDialog("delete")}>
                        <Trash2 /> Delete group
                      </DropdownMenuItem>
                    </>
                  )}
                </DropdownMenuContent>
              </DropdownMenu>
            )}
          </div>
        </CardHeader>
        <CardContent className="space-y-4">
          <dl className="grid max-w-lg grid-cols-3 gap-4">
            {stats.map((s) => (
              <div key={s.label}>
                <dt className="text-xs text-muted-foreground">{s.label}</dt>
                <dd className={cn("mt-0.5 text-2xl font-semibold tabular-nums", s.alert && "text-red-700 dark:text-red-300")}>
                  {s.value.toLocaleString()}
                </dd>
              </div>
            ))}
          </dl>
          {manual ? (
            group.created_by && (
              <p className="text-xs text-muted-foreground">
                Made by {group.created_by.name} on {formatDate(group.created_at)}
              </p>
            )
          ) : (
            <p className="flex items-start gap-2 text-sm text-muted-foreground">
              <RefreshCw className="mt-0.5 h-4 w-4 shrink-0" aria-hidden />
              <span>{systemGroupSource(group.system_key)} Its members can&apos;t be added, imported or removed by hand.</span>
            </p>
          )}
          {group.excluded_count > 0 && (
            <p className="text-xs text-muted-foreground">
              Members who declined email or unsubscribed stay in the group, but mass email skips them.
            </p>
          )}
        </CardContent>
      </Card>

      {group.member_count === 0 && !searching ? (
        <CrmEmpty
          icon={Users}
          title="No one is in this group yet"
          body={
            manual
              ? "Type or paste addresses, pick CRM contacts, or import a CSV."
              : "It fills itself as people qualify; there's nothing to do here."
          }
          action={
            editable ? (
              <Button onClick={() => setDialog("add")}>
                <UserPlus className="mr-2 h-4 w-4" /> Add members
              </Button>
            ) : undefined
          }
        />
      ) : (
        <div className="space-y-4">
          <Card className="overflow-hidden">
            <CardHeader>
              <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2">
                <div className="min-w-0 space-y-1.5">
                  <CardTitle role="heading" aria-level={2} className="flex items-center gap-2">
                    <Users className="h-5 w-5 shrink-0" aria-hidden />
                    Members
                    <InfoTip>{manual ? "Everyone in the group and whether mass email reaches them." : "Read-only: this group keeps itself up to date."}</InfoTip>
                  </CardTitle>
                </div>
                <div className="flex w-full flex-wrap items-center gap-2 sm:w-auto">
                  <div className="relative min-w-[12rem] flex-1 sm:w-64 sm:flex-none">
                    <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
                    <Input className="pl-9" placeholder="Search email or name" aria-label="Search members" value={q} onChange={(e) => setQ(e.target.value)} />
                  </div>
                  <Tabs value={filter} onValueChange={(v) => setFilter(v as EmailGroupMemberFilter)}>
                    <TabsList className="h-auto flex-wrap justify-start" aria-label="Which members">
                      <TabsTrigger value="all">All</TabsTrigger>
                      <TabsTrigger value="mailable">Will receive</TabsTrigger>
                      <TabsTrigger value="excluded">Won&apos;t receive</TabsTrigger>
                    </TabsList>
                  </Tabs>
                </div>
              </div>
              {editable && selected.size > 0 && (
                <div className="flex flex-wrap items-center gap-2 pt-2 text-sm">
                  <span className="font-medium">{selected.size.toLocaleString()} selected</span>
                  <Button
                    size="sm"
                    variant="destructive"
                    onClick={() => {
                      setRemoving([...selected])
                      setDialog("remove")
                    }}
                  >
                    <Trash2 className="mr-1.5 h-3.5 w-3.5" /> Remove from group
                  </Button>
                  <Button size="sm" variant="ghost" onClick={() => setSelected(new Set())}>
                    Clear
                  </Button>
                </div>
              )}
            </CardHeader>

            {members.isError ? (
              <CardContent>
                <div className="flex items-center gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20">
                  <AlertTriangle className="h-4 w-4 flex-shrink-0" />
                  <span>Couldn&apos;t load the members: {crmErrorMessage(members.error)}</span>
                </div>
              </CardContent>
            ) : members.isPending ? (
              <CardContent className="space-y-2">
                {Array.from({ length: 6 }).map((_, i) => (
                  <Skeleton key={i} className="h-11 w-full" />
                ))}
              </CardContent>
            ) : items.length === 0 ? (
              <CardContent>
                <p className="text-sm text-muted-foreground">
                  {searching ? "No members match. Try a different search or filter." : "No one is in this group yet."}
                </p>
              </CardContent>
            ) : (
              <CardContent className="overflow-x-auto p-0 [[data-card-header]+&]:pt-0">
                <table className="w-full min-w-[820px] text-sm">
                  <thead>
                    <tr>
                      {editable && (
                        <th className="w-10 py-3 pl-card pr-3 text-left text-xs font-medium text-muted-foreground">
                          <Checkbox
                            aria-label="Select everyone on this page"
                            checked={allSelected}
                            onCheckedChange={(c) => setSelected(c === true ? new Set(items.map((m) => m.email)) : new Set())}
                          />
                        </th>
                      )}
                      <th className={cn("py-3 pr-3 text-left text-xs font-medium text-muted-foreground", editable ? "pl-3" : "pl-card")}>Member</th>
                      <th className="px-3 py-3 text-left text-xs font-medium text-muted-foreground">CRM contact</th>
                      <th className="px-3 py-3 text-left text-xs font-medium text-muted-foreground">SFLUV account</th>
                      <th className="px-3 py-3 text-left text-xs font-medium text-muted-foreground">Mass email</th>
                      <th className={cn("py-3 pl-3 text-left text-xs font-medium text-muted-foreground", editable ? "pr-3" : "pr-card")}>Added</th>
                      {editable && (
                        <th className="w-12 py-3 pl-3 pr-card text-left text-xs font-medium text-muted-foreground">
                          <span className="sr-only">Remove</span>
                        </th>
                      )}
                    </tr>
                  </thead>
                  <tbody className={cn(members.isFetching && "opacity-70")}>
                    {items.map((m) => (
                      <tr key={m.email} className="border-t align-top transition-colors hover:bg-muted/30">
                        {editable && (
                          <td className="py-2.5 pl-card pr-3">
                            <Checkbox
                              aria-label={`Select ${m.email}`}
                              checked={selected.has(m.email)}
                              onCheckedChange={(c) => {
                                const next = new Set(selected)
                                if (c === true) next.add(m.email)
                                else next.delete(m.email)
                                setSelected(next)
                              }}
                            />
                          </td>
                        )}
                        <td className={cn("max-w-[18rem] py-2.5 pr-3", editable ? "pl-3" : "pl-card")}>
                          <span className="block truncate font-medium">{m.email}</span>
                          {m.name ? <span className="block truncate text-xs text-muted-foreground">{m.name}</span> : null}
                        </td>
                        <td className="max-w-[14rem] px-3 py-2.5">
                          {m.contact ? <RecordLink record={m.contact} className="max-w-full" /> : <span className="text-muted-foreground">—</span>}
                        </td>
                        <td className="max-w-[12rem] px-3 py-2.5">
                          {m.user ? (
                            <span className="inline-flex max-w-full items-center gap-1.5">
                              <CircleUserRound className="h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden />
                              <span className="truncate">{m.user.name || "SFLUV account"}</span>
                            </span>
                          ) : (
                            <span className="text-muted-foreground">—</span>
                          )}
                        </td>
                        <td className="max-w-[16rem] px-3 py-2.5">
                          <ConsentStatus consent={m.consent} note={m.consent_note} />
                        </td>
                        <td className={cn("whitespace-nowrap py-2.5 pl-3", editable ? "pr-3" : "pr-card")}>
                          <span className="block">{SOURCE_LABEL[m.source]}</span>
                          {m.added_at || m.added_by ? (
                            <span className="block text-xs text-muted-foreground">
                              {[formatDate(m.added_at), m.added_by?.name].filter(Boolean).join(" · ")}
                            </span>
                          ) : null}
                        </td>
                        {editable && (
                          <td className="py-1.5 pl-3 pr-card text-right">
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon"
                              className="h-8 w-8 text-muted-foreground hover:text-red-600"
                              aria-label={`Remove ${m.email} from the group`}
                              disabled={removeMembers.isPending}
                              onClick={() => void remove([m.email])}
                            >
                              <X className="h-4 w-4" />
                            </Button>
                          </td>
                        )}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </CardContent>
            )}
          </Card>

          {items.length > 0 && (
            <div className="flex flex-wrap items-center justify-between gap-2 text-sm text-muted-foreground">
              <span>
                {total.toLocaleString()} {total === 1 ? "member" : "members"}
                {searching ? " match" : ""}
              </span>
              {pages > 1 && (
                <span className="flex items-center gap-2">
                  <Button variant="outline" size="sm" disabled={page <= 1} onClick={() => setPage(page - 1)}>
                    Previous
                  </Button>
                  Page {page} of {pages}
                  <Button variant="outline" size="sm" disabled={page >= pages} onClick={() => setPage(page + 1)}>
                    Next
                  </Button>
                </span>
              )}
            </div>
          )}
        </div>
      )}

      {editable && <AddMembersDialog open={dialog === "add"} onOpenChange={(o) => setDialog(o ? "add" : "")} group={group} />}
      {manual && can.import && (
        <ImportCsvDialog open={dialog === "import"} onOpenChange={(o) => setDialog(o ? "import" : "")} group={group} />
      )}
      {editable && <GroupFormDialog open={dialog === "rename"} onOpenChange={(o) => setDialog(o ? "rename" : "")} group={group} />}

      <Dialog open={dialog === "remove"} onOpenChange={(o) => !o && setDialog("")}>
        <DialogContent className="sm:max-w-sm">
          <DialogHeader>
            <DialogTitle>
              Remove {removing.length.toLocaleString()} {removing.length === 1 ? "member" : "members"}?
            </DialogTitle>
            <DialogDescription>They leave {group.name}. Their contacts and other groups aren&apos;t touched.</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDialog("")}>
              Cancel
            </Button>
            <Button variant="destructive" disabled={removeMembers.isPending} onClick={() => void remove(removing)}>
              {removeMembers.isPending && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
              Remove
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={dialog === "delete"} onOpenChange={(o) => !o && setDialog("")}>
        <DialogContent className="sm:max-w-sm">
          <DialogHeader>
            <DialogTitle>Delete {group.name}?</DialogTitle>
            <DialogDescription>
              The list of {group.member_count.toLocaleString()} {group.member_count === 1 ? "address" : "addresses"} goes for everyone. Contacts
              stay as they are. This can&apos;t be undone.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDialog("")}>
              Cancel
            </Button>
            <Button
              variant="destructive"
              disabled={deleteGroup.isPending}
              onClick={() =>
                void deleteGroup
                  .mutateAsync(undefined)
                  .then(() => {
                    toast({ title: `Deleted ${group.name}` })
                    router.push("/crm/email-groups")
                  })
                  .catch((err) => toast({ title: "Couldn't delete the group", description: crmErrorMessage(err), variant: "destructive" }))
              }
            >
              {deleteGroup.isPending && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
              Delete group
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
