"use client"

import { useEffect, useMemo, useRef, useState } from "react"
import { AlertTriangle, CheckCircle2, FileUp, Loader2, MailCheck, MailX, RefreshCw, Upload } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Textarea } from "@/components/ui/textarea"
import { useToast } from "@/hooks/use-toast"
import { crmErrorMessage } from "@/components/crm/parts"
import { useCrmApi } from "@/lib/crm/client"
import { useCrmWrite } from "@/lib/crm/api"
import type {
  EmailConsent,
  EmailGroup,
  EmailGroupAddResult,
  EmailGroupImportPreview,
  EmailGroupImportResult,
  EmailGroupSystemKey,
} from "@/lib/crm/email"
import { cn } from "@/lib/utils"

/**
 * Pieces shared by the email group screens and the contact panel, so that
 * "won't receive" and "automatic" look and read the same everywhere.
 */

// ── Badges ───────────────────────────────────────────────────────────────────

/** Said when the server sends no note, so a badge is never left unexplained. */
const CONSENT_FALLBACK: Record<Exclude<EmailConsent, "ok">, string> = {
  declined: "Said no to email from SFLuv",
  unsubscribed: "Unsubscribed",
  invalid: "Not a usable email address",
}

export function consentReason(consent: EmailConsent, note: string) {
  if (consent === "ok") return ""
  return note.trim() || CONSENT_FALLBACK[consent]
}

/** The one way an address that mass email skips is marked. */
export function WontReceiveBadge({ reason, className }: { reason?: string; className?: string }) {
  return (
    <Badge
      variant="outline"
      title={reason || undefined}
      className={cn("gap-1 border-red-500/30 bg-red-500/10 font-medium text-red-700 dark:text-red-300", className)}
    >
      <MailX className="h-3 w-3" aria-hidden />
      Won&apos;t receive
    </Badge>
  )
}

/**
 * Whether an address gets mass email. A skipped one shows its badge and the
 * reason in words; the reason is text rather than only a tooltip so it reads
 * on touch screens and to screen readers.
 */
export function ConsentStatus({ consent, note, inline }: { consent: EmailConsent; note: string; inline?: boolean }) {
  if (consent === "ok") {
    return (
      <span className="inline-flex items-center gap-1 text-xs text-muted-foreground">
        <MailCheck className="h-3.5 w-3.5" aria-hidden /> Receives
      </span>
    )
  }
  const reason = consentReason(consent, note)
  return (
    <span className={cn("flex min-w-0 gap-1", inline ? "flex-wrap items-center gap-x-2" : "flex-col items-start")}>
      <WontReceiveBadge reason={reason} />
      <span className="text-xs text-muted-foreground">{reason}</span>
    </span>
  )
}

export function AutomaticBadge() {
  return (
    <Badge variant="secondary" className="gap-1 font-medium" title="Keeps itself up to date; it can't be edited by hand">
      <RefreshCw className="h-3 w-3" aria-hidden />
      Automatic
    </Badge>
  )
}

/** Where a system group's members come from, in a sentence. */
export function systemGroupSource(key?: EmailGroupSystemKey) {
  switch (key) {
    case "approved_email":
      return "This group updates itself from every SFLUV account whose owner agreed to email from SFLuv."
    case "sfluv_team":
      return "This group updates itself from the members of the SFLuv organization."
    case "volunteer_list":
      return "This group updates itself from volunteer-portal subscribers who confirmed their address by email."
    default:
      return "This group updates itself and can't be edited by hand."
  }
}

/** System groups first, then by name. */
export function sortGroups<T extends { kind: "manual" | "system"; name: string }>(groups: T[]) {
  return [...groups].sort((a, b) => (a.kind === b.kind ? a.name.localeCompare(b.name) : a.kind === "system" ? -1 : 1))
}

export function addSummary(res: EmailGroupAddResult) {
  const parts = [`${res.added.toLocaleString()} added`]
  if (res.already > 0) parts.push(`${res.already.toLocaleString()} already in the group`)
  if (res.invalid.length > 0) parts.push(`${res.invalid.length.toLocaleString()} not email addresses`)
  return parts.join(" · ")
}

// ── Typed addresses ──────────────────────────────────────────────────────────

/**
 * Turns pasted text into addresses: separated by commas, semicolons, spaces or
 * new lines. "Name <address>", the form mail apps copy out, keeps its name.
 * Nothing is validated here; the server says which ones aren't addresses.
 */
export function parseAddresses(text: string): { email: string; name: string }[] {
  const out: { email: string; name: string }[] = []
  const seen = new Set<string>()
  const push = (raw: string, name: string) => {
    const email = raw.replace(/^mailto:/i, "").replace(/^["'<(]+|[>"')]+$/g, "").trim()
    if (!email || seen.has(email.toLowerCase())) return
    seen.add(email.toLowerCase())
    out.push({ email, name: name.trim() })
  }
  const rest = text.replace(/(?:"([^"]*)"|([^"<>,;\n]*?))\s*<([^<>\s]+)>/g, (_, quoted?: string, bare = "", email = "") => {
    // A bare "name" holding an @ is more addresses separated by spaces, not a name.
    if (quoted === undefined && bare.includes("@")) {
      for (const token of bare.split(/\s+/)) if (token) push(token, "")
      push(email, "")
    } else {
      push(email, quoted ?? bare)
    }
    return " "
  })
  for (const token of rest.split(/[\s,;]+/)) if (token) push(token, "")
  return out
}

// ── New group / rename ───────────────────────────────────────────────────────

/** Makes a group, or renames one when `group` is given. */
export function GroupFormDialog({
  open,
  onOpenChange,
  group,
  onSaved,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  group?: Pick<EmailGroup, "id" | "name" | "description">
  onSaved?: (id: number) => void
}) {
  const { toast } = useToast()
  const [name, setName] = useState("")
  const [description, setDescription] = useState("")
  const groupId = group?.id
  const save = useCrmWrite(async (crm, body: { name: string; description: string }) => {
    if (!groupId) return crm.post<{ id: number }>("/crm/email-groups", body)
    await crm.put(`/crm/email-groups/${groupId}`, body)
    return { id: groupId }
  })

  // Filled when the dialog opens, not on every refetch, so typing isn't undone.
  useEffect(() => {
    if (!open) return
    setName(group?.name ?? "")
    setDescription(group?.description ?? "")
  }, [open]) // eslint-disable-line react-hooks/exhaustive-deps

  const submit = async () => {
    try {
      const res = await save.mutateAsync({ name: name.trim(), description: description.trim() })
      toast({ title: group ? "Group saved" : `Created ${name.trim()}` })
      onOpenChange(false)
      onSaved?.(res.id)
    } catch (err) {
      toast({ title: group ? "Couldn't save the group" : "Couldn't create the group", description: crmErrorMessage(err), variant: "destructive" })
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{group ? "Rename group" : "New email group"}</DialogTitle>
          <DialogDescription>
            {group
              ? "Change what the group is called and what it's for."
              : "A list of addresses for mass email. Add people by hand, from CRM contacts or from a CSV."}
          </DialogDescription>
        </DialogHeader>
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault()
            if (name.trim()) void submit()
          }}
        >
          <div className="space-y-1.5">
            <Label htmlFor="email-group-name">Name</Label>
            <Input id="email-group-name" autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder="Spring cleanup volunteers" />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="email-group-description">Description</Label>
            <Textarea
              id="email-group-description"
              rows={3}
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder="Optional: who's in it and what it's for"
            />
          </div>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={!name.trim() || save.isPending}>
              {save.isPending && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
              {group ? "Save" : "Create group"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

// ── CSV import ───────────────────────────────────────────────────────────────

const NONE = "__none"
type NameMode = "one" | "split" | "none"

function ColumnSelect({
  id,
  label,
  value,
  onChange,
  headers,
  optional,
}: {
  id: string
  label: string
  value: string
  onChange: (next: string) => void
  headers: string[]
  optional?: boolean
}) {
  return (
    <div className="space-y-1.5">
      <Label htmlFor={id}>{label}</Label>
      <Select value={value || (optional ? NONE : "")} onValueChange={(v) => onChange(v === NONE ? "" : v)}>
        <SelectTrigger id={id}>
          <SelectValue placeholder="Pick a column" />
        </SelectTrigger>
        <SelectContent>
          {optional && <SelectItem value={NONE}>None</SelectItem>}
          {headers.map((h) => (
            <SelectItem key={h} value={h}>
              {h}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}

/**
 * Imports a CSV into a group: pick a file, check the columns the server
 * guessed, import, and see what happened. With `group` left out it makes a new
 * group first; the group is only made once the file has been read and the
 * columns chosen, so a file that can't be read leaves nothing behind.
 */
export function ImportCsvDialog({
  open,
  onOpenChange,
  group,
  onCreated,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  /** The group to import into; leave out to make a new one. */
  group?: Pick<EmailGroup, "id" | "name">
  /** A new group was made; called as the dialog closes, so the caller can open it. */
  onCreated?: (id: number) => void
}) {
  const crm = useCrmApi()
  const input = useRef<HTMLInputElement>(null)
  const [step, setStep] = useState<"pick" | "map" | "done">("pick")
  const [fileName, setFileName] = useState("")
  const [csv, setCsv] = useState("")
  const [preview, setPreview] = useState<EmailGroupImportPreview | null>(null)
  const [emailColumn, setEmailColumn] = useState("")
  const [nameMode, setNameMode] = useState<NameMode>("none")
  const [nameColumn, setNameColumn] = useState("")
  const [firstColumn, setFirstColumn] = useState("")
  const [lastColumn, setLastColumn] = useState("")
  const [groupName, setGroupName] = useState("")
  const [groupDescription, setGroupDescription] = useState("")
  const [createdId, setCreatedId] = useState<number | null>(null)
  const [result, setResult] = useState<EmailGroupImportResult | null>(null)
  const [reading, setReading] = useState(false)
  const [error, setError] = useState("")

  const create = useCrmWrite((api, body: { name: string; description: string }) => api.post<{ id: number }>("/crm/email-groups", body))
  const runImport = useCrmWrite((api, args: { id: number; body: Record<string, string> }) =>
    api.post<EmailGroupImportResult>(`/crm/email-groups/${args.id}/import`, args.body),
  )
  const busy = reading || create.isPending || runImport.isPending

  useEffect(() => {
    if (!open) return
    setStep("pick")
    setFileName("")
    setCsv("")
    setPreview(null)
    setCreatedId(null)
    setResult(null)
    setError("")
    if (input.current) input.current.value = ""
  }, [open])

  // Columns are named by their header, so a column without one can't be picked.
  const headers = useMemo(() => [...new Set((preview?.headers ?? []).filter((h) => h.trim()))], [preview])

  const close = () => {
    onOpenChange(false)
    if (createdId) onCreated?.(createdId)
  }

  const read = async (file: File) => {
    setReading(true)
    setError("")
    try {
      const text = await file.text()
      const p = await crm.post<EmailGroupImportPreview>("/crm/email-groups/import/preview", { csv: text })
      setCsv(text)
      setFileName(file.name)
      setPreview(p)
      setEmailColumn(p.email_column)
      setNameColumn(p.name_column)
      setFirstColumn(p.first_name_column)
      setLastColumn(p.last_name_column)
      setNameMode(p.name_column ? "one" : p.first_name_column || p.last_name_column ? "split" : "none")
      if (!group) setGroupName(file.name.replace(/\.[^.]+$/, "").replace(/[_-]+/g, " ").trim())
      setStep("map")
    } catch (err) {
      setError(`Couldn't read the file: ${crmErrorMessage(err)}`)
      if (input.current) input.current.value = ""
    } finally {
      setReading(false)
    }
  }

  const run = async () => {
    setError("")
    let id = group?.id ?? createdId
    if (!id) {
      try {
        id = (await create.mutateAsync({ name: groupName.trim(), description: groupDescription.trim() })).id
        // Kept, so trying again imports into this group instead of making another.
        setCreatedId(id)
      } catch (err) {
        setError(`Couldn't create the group: ${crmErrorMessage(err)}`)
        return
      }
    }
    try {
      const res = await runImport.mutateAsync({
        id,
        body: {
          csv,
          email_column: emailColumn,
          name_column: nameMode === "one" ? nameColumn : "",
          first_name_column: nameMode === "split" ? firstColumn : "",
          last_name_column: nameMode === "split" ? lastColumn : "",
        },
      })
      setResult(res)
      setStep("done")
    } catch (err) {
      setError(group ? crmErrorMessage(err) : `The group was created, but the import didn't run: ${crmErrorMessage(err)}`)
    }
  }

  const mapped = new Set([emailColumn, ...(nameMode === "one" ? [nameColumn] : nameMode === "split" ? [firstColumn, lastColumn] : [])].filter(Boolean))

  return (
    <Dialog open={open} onOpenChange={(next) => (next ? onOpenChange(true) : close())}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <FileUp className="h-5 w-5 shrink-0" aria-hidden />
            {step === "done" ? "Import finished" : group ? `Import into ${group.name}` : "New group from CSV"}
          </DialogTitle>
          <DialogDescription>
            {step === "pick" && "A CSV with an email column, saved as UTF-8. A name column, or first and last name columns, are used if there are any."}
            {step === "map" && preview && `${fileName}: ${preview.rows.toLocaleString()} ${preview.rows === 1 ? "row" : "rows"}. Check which columns hold what.`}
            {step === "done" && result && `Read ${result.rows.toLocaleString()} ${result.rows === 1 ? "row" : "rows"} into ${group ? group.name : groupName.trim() || "the new group"}.`}
          </DialogDescription>
        </DialogHeader>

        {step === "pick" && (
          <>
            <button
              type="button"
              onClick={() => input.current?.click()}
              disabled={busy}
              className="flex w-full flex-col items-center gap-2 rounded-lg border border-dashed p-10 text-sm text-muted-foreground transition-colors hover:bg-muted/30"
            >
              {reading ? <Loader2 className="h-8 w-8 animate-spin" aria-hidden /> : <FileUp className="h-8 w-8" aria-hidden />}
              {reading ? "Reading the file…" : "Choose a CSV file"}
            </button>
            <input
              ref={input}
              type="file"
              accept=".csv,text/csv"
              className="hidden"
              aria-label="CSV file"
              onChange={(e) => {
                const picked = e.target.files?.[0]
                if (picked) void read(picked)
              }}
            />
          </>
        )}

        {step === "map" && preview && (
          <div className="space-y-4">
            {!group && (
              <div className="grid gap-4 sm:grid-cols-2">
                <div className="space-y-1.5">
                  <Label htmlFor="csv-group-name">Group name</Label>
                  <Input id="csv-group-name" value={groupName} onChange={(e) => setGroupName(e.target.value)} disabled={Boolean(createdId)} />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="csv-group-description">Description</Label>
                  <Input
                    id="csv-group-description"
                    value={groupDescription}
                    onChange={(e) => setGroupDescription(e.target.value)}
                    placeholder="Optional"
                    disabled={Boolean(createdId)}
                  />
                </div>
              </div>
            )}

            <div className="overflow-x-auto rounded-lg border">
              <table className="w-full text-sm">
                <thead>
                  <tr>
                    {preview.headers.map((h, i) => (
                      <th
                        key={`${h}-${i}`}
                        className={cn(
                          "whitespace-nowrap px-3 py-2 text-left text-xs font-medium text-muted-foreground",
                          mapped.has(h) && "bg-primary/10 text-foreground",
                        )}
                      >
                        {h || `(column ${i + 1})`}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {preview.sample.map((row, r) => (
                    <tr key={r} className="border-t transition-colors hover:bg-muted/30">
                      {preview.headers.map((h, i) => (
                        <td key={i} className={cn("max-w-[14rem] truncate px-3 py-2", mapped.has(h) && "bg-primary/5")}>
                          {row[i] ?? ""}
                        </td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            <ColumnSelect id="csv-email-column" label="Email column" value={emailColumn} onChange={setEmailColumn} headers={headers} />

            <div className="space-y-2">
              <Label>Names</Label>
              <Tabs value={nameMode} onValueChange={(v) => setNameMode(v as NameMode)}>
                <TabsList aria-label="Where names come from" className="h-auto flex-wrap justify-start">
                  <TabsTrigger value="one">One column</TabsTrigger>
                  <TabsTrigger value="split">First and last columns</TabsTrigger>
                  <TabsTrigger value="none">No names</TabsTrigger>
                </TabsList>
              </Tabs>
              {nameMode === "one" && (
                <ColumnSelect id="csv-name-column" label="Name column" value={nameColumn} onChange={setNameColumn} headers={headers} optional />
              )}
              {nameMode === "split" && (
                <div className="grid gap-4 sm:grid-cols-2">
                  <ColumnSelect id="csv-first-column" label="First name column" value={firstColumn} onChange={setFirstColumn} headers={headers} optional />
                  <ColumnSelect id="csv-last-column" label="Last name column" value={lastColumn} onChange={setLastColumn} headers={headers} optional />
                </div>
              )}
            </div>

            <p className="text-xs text-muted-foreground">
              Addresses already in the group are left as they are. Anyone who declined email or unsubscribed is still added, and shown as not receiving.
            </p>
          </div>
        )}

        {step === "done" && result && (
          <div className="space-y-4">
            <div className="grid grid-cols-3 gap-3 text-center">
              {(
                [
                  ["Added", result.added],
                  ["Already there", result.already],
                  ["Not addresses", result.invalid.length],
                ] as const
              ).map(([label, n]) => (
                <div key={label} className="rounded-lg border p-3">
                  <p className="text-2xl font-semibold tabular-nums">{n.toLocaleString()}</p>
                  <p className="text-xs text-muted-foreground">{label}</p>
                </div>
              ))}
            </div>
            {result.invalid.length > 0 ? (
              <div className="space-y-1.5">
                <p className="text-sm font-medium">These weren&apos;t email addresses, so they were left out:</p>
                <ul className="max-h-48 space-y-0.5 overflow-y-auto rounded-lg border p-3 text-sm text-muted-foreground">
                  {result.invalid.map((value, i) => (
                    <li key={`${value}-${i}`} className="break-all">
                      {value || "(empty)"}
                    </li>
                  ))}
                </ul>
              </div>
            ) : (
              <p className="flex items-center gap-2 text-sm text-muted-foreground">
                <CheckCircle2 className="h-4 w-4 shrink-0 text-green-600 dark:text-green-400" aria-hidden /> Every row had an email address.
              </p>
            )}
          </div>
        )}

        {error && (
          <div className="flex items-center gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20">
            <AlertTriangle className="h-4 w-4 flex-shrink-0" />
            <span>{error}</span>
          </div>
        )}

        <DialogFooter>
          {step === "done" ? (
            <Button onClick={close}>{createdId ? "Open the group" : "Done"}</Button>
          ) : (
            <>
              {step === "map" && !createdId && (
                <Button
                  variant="outline"
                  onClick={() => {
                    setStep("pick")
                    setError("")
                    if (input.current) input.current.value = ""
                  }}
                  disabled={busy}
                >
                  Choose another file
                </Button>
              )}
              <Button variant="outline" onClick={close} disabled={busy}>
                Cancel
              </Button>
              {step === "map" && preview && (
                <Button onClick={() => void run()} disabled={busy || !emailColumn || (!group && !groupName.trim())}>
                  {busy ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Upload className="mr-2 h-4 w-4" />}
                  {group || createdId ? "Import" : "Create and import"} {preview.rows.toLocaleString()} {preview.rows === 1 ? "row" : "rows"}
                </Button>
              )}
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
