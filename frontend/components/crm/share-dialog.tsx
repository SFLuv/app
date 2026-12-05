"use client"

import { useEffect, useMemo, useState } from "react"
import { Globe, Loader2, Trash2, Users } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { useToast } from "@/hooks/use-toast"
import { Avatar, crmErrorMessage, PersonChip } from "@/components/crm/parts"
import {
  CRM_LEVELS,
  kindLabel,
  useCrmMeta,
  useCrmWrite,
  type CrmLevelName,
  type CrmRecordDetail,
} from "@/lib/crm/api"

interface DraftShare {
  subject_kind: "user" | "team" | "everyone"
  user_id?: string
  team_id?: number
  level: CrmLevelName
  name: string
}

/**
 * Who else can open a record, and how far. Only someone who manages the
 * record changes it; everyone else who can see it sees the list.
 */
export function ShareDialog({
  open,
  onOpenChange,
  record,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  record: CrmRecordDetail
}) {
  const meta = useCrmMeta().data
  const { toast } = useToast()
  const canManage = record.level >= 4
  const [draft, setDraft] = useState<DraftShare[]>([])
  const [cascade, setCascade] = useState(true)
  const [adding, setAdding] = useState("")
  const [addLevel, setAddLevel] = useState<CrmLevelName>("view")

  useEffect(() => {
    if (!open) return
    setDraft(
      record.shares.map((s) => ({
        subject_kind: s.subject_kind,
        user_id: s.user?.id,
        team_id: s.team?.id,
        level: s.level,
        name: s.subject_kind === "everyone" ? "Everyone in the CRM" : (s.user?.name ?? s.team?.name ?? ""),
      })),
    )
    setCascade(true)
    setAdding("")
    setAddLevel("view")
  }, [open, record])

  const save = useCrmWrite((crm, body: { shares: unknown[]; cascade: boolean }) =>
    crm.put<{ cascaded: number }>(`/crm/records/${record.kind}/${record.id}/shares`, body),
  )

  const options = useMemo(() => {
    const taken = new Set(draft.map((d) => (d.subject_kind === "user" ? `user:${d.user_id}` : d.subject_kind === "team" ? `team:${d.team_id}` : "everyone")))
    const out: { value: string; label: string; kind: "user" | "team" | "everyone" }[] = []
    if (!taken.has("everyone")) out.push({ value: "everyone", label: "Everyone in the CRM", kind: "everyone" })
    for (const t of meta?.teams ?? []) {
      if (!taken.has(`team:${t.id}`)) out.push({ value: `team:${t.id}`, label: `${t.name} (team, ${t.members})`, kind: "team" })
    }
    for (const p of meta?.people ?? []) {
      if (p.id === record.owner_id || taken.has(`user:${p.id}`)) continue
      out.push({ value: `user:${p.id}`, label: p.name, kind: "user" })
    }
    return out
  }, [draft, meta, record.owner_id])

  const add = () => {
    const option = options.find((o) => o.value === adding)
    if (!option) return
    const level: CrmLevelName = option.kind === "everyone" && addLevel === "manage" ? "edit" : addLevel
    setDraft([
      ...draft,
      {
        subject_kind: option.kind,
        user_id: option.kind === "user" ? option.value.slice(5) : undefined,
        team_id: option.kind === "team" ? Number(option.value.slice(5)) : undefined,
        level,
        name: option.kind === "team" ? (meta?.teams.find((t) => `team:${t.id}` === option.value)?.name ?? option.label) : option.label,
      },
    ])
    setAdding("")
  }

  const submit = async () => {
    try {
      const result = await save.mutateAsync({
        shares: draft.map((d) => ({ subject_kind: d.subject_kind, user_id: d.user_id, team_id: d.team_id, level: d.level })),
        cascade: record.kind === "deal" && cascade,
      })
      toast({
        title: "Sharing saved",
        description: result?.cascaded ? `Also shared ${result.cascaded} linked record${result.cascaded === 1 ? "" : "s"}.` : undefined,
      })
      onOpenChange(false)
    } catch (err) {
      toast({ title: "Couldn't save sharing", description: crmErrorMessage(err), variant: "destructive" })
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Share {record.title}</DialogTitle>
          <DialogDescription>
            {canManage
              ? `Records are private to their owner until shared. People you add get a notification.`
              : `You can see who has access. Only someone who manages this ${kindLabel(record.kind).toLowerCase()} can change it.`}
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <div className="space-y-2">
            <div className="flex items-center justify-between rounded-lg border p-3">
              {record.owner ? <PersonChip name={record.owner.name} /> : <span className="text-sm text-muted-foreground">No owner</span>}
              <span className="text-xs font-medium text-muted-foreground">Owner</span>
            </div>

            {draft.map((d, i) => (
              <div key={`${d.subject_kind}:${d.user_id ?? d.team_id ?? ""}`} className="flex items-center gap-2 rounded-lg border p-3">
                <span className="flex min-w-0 flex-1 items-center gap-2 text-sm">
                  {d.subject_kind === "everyone" ? (
                    <Globe className="h-5 w-5 shrink-0 text-muted-foreground" />
                  ) : d.subject_kind === "team" ? (
                    <Users className="h-5 w-5 shrink-0 text-muted-foreground" />
                  ) : (
                    <Avatar name={d.name} />
                  )}
                  <span className="truncate">{d.name}</span>
                </span>
                <Select
                  value={d.level}
                  disabled={!canManage}
                  onValueChange={(level) => setDraft(draft.map((x, j) => (j === i ? { ...x, level: level as CrmLevelName } : x)))}
                >
                  <SelectTrigger className="h-8 w-36">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {CRM_LEVELS.filter((l) => d.subject_kind !== "everyone" || l.value !== "manage").map((l) => (
                      <SelectItem key={l.value} value={l.value}>
                        {l.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                {canManage && (
                  <Button
                    variant="ghost"
                    size="icon"
                    aria-label={`Stop sharing with ${d.name}`}
                    onClick={() => setDraft(draft.filter((_, j) => j !== i))}
                  >
                    <Trash2 className="h-4 w-4" />
                  </Button>
                )}
              </div>
            ))}
          </div>

          {canManage && (
            <div className="space-y-2 rounded-lg border border-dashed p-3">
              <Label className="text-xs uppercase tracking-wide text-muted-foreground">Add people or a team</Label>
              <div className="flex flex-col gap-2 sm:flex-row">
                <Select value={adding} onValueChange={setAdding}>
                  <SelectTrigger className="h-9 flex-1">
                    <SelectValue placeholder="Pick someone" />
                  </SelectTrigger>
                  <SelectContent>
                    {options.map((o) => (
                      <SelectItem key={o.value} value={o.value}>
                        {o.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <Select value={addLevel} onValueChange={(v) => setAddLevel(v as CrmLevelName)}>
                  <SelectTrigger className="h-9 sm:w-36">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {CRM_LEVELS.map((l) => (
                      <SelectItem key={l.value} value={l.value}>
                        {l.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <Button variant="outline" onClick={add} disabled={!adding}>
                  Add
                </Button>
              </div>
              <p className="text-xs text-muted-foreground">
                {CRM_LEVELS.find((l) => l.value === addLevel)?.hint}. Everyone in the CRM can get at most edit.
              </p>
            </div>
          )}

          {canManage && record.kind === "deal" && (
            <label className="flex cursor-pointer items-start gap-3 rounded-lg border p-3">
              <Checkbox className="mt-0.5" checked={cascade} onCheckedChange={(c) => setCascade(c === true)} />
              <span className="text-sm">
                <span className="font-medium">Also share its contacts and organizations</span>
                <span className="block text-xs text-muted-foreground">
                  Anyone newly added gets the same access to the linked records you manage, so they can see who the deal is with.
                </span>
              </span>
            </label>
          )}
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            {canManage ? "Cancel" : "Close"}
          </Button>
          {canManage && (
            <Button onClick={() => void submit()} disabled={save.isPending}>
              {save.isPending && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
              Save
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
