"use client"

import { useMemo, useRef, useState } from "react"
import Link from "next/link"
import { useQueryClient } from "@tanstack/react-query"
import { CheckCircle2, FileUp, Loader2, Upload } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { InfoTip } from "@/components/ui/info-tip"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { useToast } from "@/hooks/use-toast"
import { CrmNoAccess, useCrmCan } from "@/components/crm/crm-shell"
import { crmErrorMessage } from "@/components/crm/parts"
import { useCrmApi, useCrmClient } from "@/lib/crm/client"
import { kindLabel, kindSegment, useCrmMeta, type CrmKind } from "@/lib/crm/api"

interface Preview {
  headers: string[]
  rows: string[][]
  total: number
  mapping: Record<string, string>
}

interface Result {
  created: number
  updated: number
  skipped: number
  problems: { row: number; message: string }[]
}

const SKIP = "__skip"

/**
 * CSV import: pick what you're importing, upload, map columns to fields,
 * decide what happens to rows that match records you can already see, and
 * import. Everything imported is yours; a tag marks the batch so it's easy to
 * find (and fix) afterwards.
 */
export function CrmImport() {
  const can = useCrmCan()
  const meta = useCrmMeta().data
  const crm = useCrmApi()
  const client = useQueryClient()
  const { scope } = useCrmClient()
  const { toast } = useToast()
  const input = useRef<HTMLInputElement>(null)
  const [kind, setKind] = useState<CrmKind>("contact")
  const [file, setFile] = useState<File | null>(null)
  const [preview, setPreview] = useState<Preview | null>(null)
  const [mapping, setMapping] = useState<Record<string, string>>({})
  const [duplicates, setDuplicates] = useState<"update" | "skip" | "create">("update")
  const [tag, setTag] = useState(`Imported ${new Date().toLocaleDateString(undefined, { month: "short", day: "numeric", year: "numeric" })}`)
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState<Result | null>(null)

  const targets = useMemo(() => {
    const fields = (meta?.fields[kind] ?? []).filter((f) => f.editable && f.type !== "owner" && f.type !== "pipeline")
    const extra: { key: string; label: string }[] = []
    if (kind === "contact") extra.push({ key: "full_name", label: "Full name (split into first and last)" })
    if (kind !== "company") extra.push({ key: "company", label: "Organization (by name; created if new)" })
    return [...extra, ...fields.map((f) => ({ key: f.key, label: f.label }))]
  }, [meta, kind])

  if (!can.import) return <CrmNoAccess what="CSV import" />

  const reset = () => {
    setFile(null)
    setPreview(null)
    setMapping({})
    setResult(null)
    if (input.current) input.current.value = ""
  }

  const upload = async (picked: File) => {
    setBusy(true)
    setResult(null)
    try {
      const form = new FormData()
      form.append("file", picked)
      const p = await crm.post<Preview>(`/crm/records/${kind}/import/preview`, form)
      setFile(picked)
      setPreview(p)
      setMapping(p.mapping)
    } catch (err) {
      toast({ title: "Couldn't read the file", description: crmErrorMessage(err), variant: "destructive" })
      reset()
    } finally {
      setBusy(false)
    }
  }

  const run = async () => {
    if (!file) return
    setBusy(true)
    try {
      const form = new FormData()
      form.append("file", file)
      form.append("options", JSON.stringify({ mapping, duplicates, tag: tag.trim() }))
      const r = await crm.post<Result>(`/crm/records/${kind}/import`, form)
      setResult(r)
      void client.invalidateQueries({ queryKey: ["crm", scope] })
    } catch (err) {
      toast({ title: "The import didn't run", description: crmErrorMessage(err), variant: "destructive" })
    } finally {
      setBusy(false)
    }
  }

  const mapped = Object.values(mapping).filter(Boolean).length

  return (
    <div className="mx-auto max-w-4xl space-y-6">
      {result ? (
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <CheckCircle2 className="h-5 w-5 text-green-600" /> Import finished
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="grid grid-cols-3 gap-4 text-center">
              {[
                ["Created", result.created],
                ["Updated", result.updated],
                ["Skipped", result.skipped],
              ].map(([label, n]) => (
                <Card key={label}>
                  <CardContent className="p-4">
                    <p className="text-2xl font-semibold">{n}</p>
                    <p className="text-xs text-muted-foreground">{label}</p>
                  </CardContent>
                </Card>
              ))}
            </div>
            {result.problems.length > 0 && (
              <div className="space-y-2">
                <CardTitle className="text-lg">Rows that didn&apos;t import</CardTitle>
                <ul className="max-h-60 space-y-1 overflow-y-auto rounded-lg border p-3 text-sm">
                  {result.problems.map((p) => (
                    <li key={p.row}>
                      <span className="text-muted-foreground">Row {p.row}:</span> {p.message}
                    </li>
                  ))}
                </ul>
              </div>
            )}
            <div className="flex flex-wrap gap-2">
              <Button asChild>
                <Link href={`/crm/${kindSegment(kind)}`}>Open {kindLabel(kind, true).toLowerCase()}</Link>
              </Button>
              <Button variant="outline" onClick={reset}>
                Import another file
              </Button>
            </div>
          </CardContent>
        </Card>
      ) : !preview ? (
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Upload className="h-5 w-5" />
              Import from CSV
              <InfoTip>Up to 5,000 rows and 5 MB, saved as UTF-8 CSV. Everything you import is yours until you share it.</InfoTip>
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="space-y-1.5">
              <Label>What are you importing?</Label>
              <Tabs value={kind} onValueChange={(v) => setKind(v as CrmKind)}>
                <TabsList aria-label="What are you importing?">
                  {(["contact", "company", "deal"] as CrmKind[]).map((k) => (
                    <TabsTrigger key={k} value={k}>
                      {kindLabel(k, true)}
                    </TabsTrigger>
                  ))}
                </TabsList>
              </Tabs>
            </div>
            <button
              type="button"
              onClick={() => input.current?.click()}
              disabled={busy}
              className="flex w-full flex-col items-center gap-2 rounded-lg border border-dashed p-10 text-sm text-muted-foreground transition-colors hover:bg-muted/30"
            >
              {busy ? <Loader2 className="h-8 w-8 animate-spin" /> : <FileUp className="h-8 w-8" />}
              {busy ? "Reading the file…" : "Choose a CSV file"}
            </button>
            <input
              ref={input}
              type="file"
              accept=".csv,text/csv"
              className="hidden"
              onChange={(e) => {
                const picked = e.target.files?.[0]
                if (picked) void upload(picked)
              }}
            />
          </CardContent>
        </Card>
      ) : (
        <>
          <Card className="overflow-hidden">
            <CardHeader>
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="min-w-0 space-y-1.5">
                  <CardTitle className="flex items-center gap-2">
                    <FileUp className="h-5 w-5 shrink-0" />
                    <span className="min-w-0 break-all">{file?.name}</span>
                  </CardTitle>
                  <CardDescription>
                    {preview.total.toLocaleString()} rows · {mapped} of {preview.headers.length} columns mapped
                  </CardDescription>
                </div>
                <Button variant="outline" size="sm" onClick={reset}>
                  Choose another file
                </Button>
              </div>
            </CardHeader>
            {/* The table runs edge to edge, straight under the header's rule. */}
            <CardContent className="overflow-x-auto p-0 [[data-card-header]+&]:pt-0">
              <table className="w-full min-w-[560px] text-sm">
                <thead>
                  <tr>
                    <th className="py-3 pl-card pr-3 text-left text-xs font-medium text-muted-foreground">Column</th>
                    <th className="px-3 py-3 text-left text-xs font-medium text-muted-foreground">Example</th>
                    <th className="py-3 pl-3 pr-card text-left text-xs font-medium text-muted-foreground">Imports into</th>
                  </tr>
                </thead>
                <tbody>
                  {preview.headers.map((h, i) => (
                    <tr key={`${h}-${i}`} className="border-t transition-colors hover:bg-muted/30">
                      <td className="py-2 pl-card pr-3 font-medium">{h || <span className="text-muted-foreground">(no header)</span>}</td>
                      <td className="max-w-[14rem] truncate px-3 py-2 text-muted-foreground">
                        {preview.rows.map((r) => r[i]).find((v) => v && v.trim()) ?? ""}
                      </td>
                      <td className="py-2 pl-3 pr-card">
                        <Select
                          value={mapping[h] || SKIP}
                          onValueChange={(v) => setMapping({ ...mapping, [h]: v === SKIP ? "" : v })}
                        >
                          <SelectTrigger className="h-8 w-64">
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            <SelectItem value={SKIP}>Don&apos;t import</SelectItem>
                            {targets.map((t) => (
                              <SelectItem key={t.key} value={t.key}>
                                {t.label}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </CardContent>
          </Card>

          <Card>
            <CardContent className="grid gap-4 pt-card sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label>Rows that match one you can already see</Label>
                <Select value={duplicates} onValueChange={(v) => setDuplicates(v as typeof duplicates)}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="update">Update it (fill in and add to lists)</SelectItem>
                    <SelectItem value="skip">Skip the row</SelectItem>
                    <SelectItem value="create">Create a new one anyway</SelectItem>
                  </SelectContent>
                </Select>
                <p className="text-xs text-muted-foreground">
                  {kind === "contact" ? "Contacts match by email." : kind === "company" ? "Organizations match by domain, then name." : "Deals match by name."}{" "}
                  Only records you can edit are updated.
                </p>
              </div>
              <div className="space-y-1.5">
                <Label>Tag everything imported</Label>
                <Input value={tag} onChange={(e) => setTag(e.target.value)} placeholder="Optional" />
                <p className="text-xs text-muted-foreground">Makes this batch easy to find, share or fix afterwards.</p>
              </div>
            </CardContent>
          </Card>

          <div className="flex justify-end">
            <Button onClick={() => void run()} disabled={busy || mapped === 0}>
              {busy ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Upload className="mr-2 h-4 w-4" />}
              Import {preview.total.toLocaleString()} {preview.total === 1 ? kindLabel(kind).toLowerCase() : kindLabel(kind, true).toLowerCase()}
            </Button>
          </div>
        </>
      )}
    </div>
  )
}
