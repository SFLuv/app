"use client"

import { useMemo } from "react"

import { Checkbox } from "@/components/ui/checkbox"
import { InfoTip } from "@/components/ui/info-tip"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { CRM_CAP } from "@/types/crm"
import type { Capability, CapabilityGroup } from "@/types/organization"

/**
 * The CRM section of a member's permissions, as a controlled input.
 *
 * It follows the capability picker's shape (a preset, then the boxes) with the
 * CRM's own rules, which differ from the platform roles in three ways:
 *   - nothing is inherited, so "No CRM" is where every member starts;
 *   - "Full CRM" is the crm.all key, which covers everything except CRM admin;
 *   - CRM admin sits apart. Only the superadmin may tick it, and an admin, who
 *     holds the rest of the CRM by being an admin, can still be given it.
 *
 * `value` is the stored set the server sends as crm_granted; opening the CRM
 * is implied by any other CRM permission, so it is shown ticked without being
 * stored.
 */

type CrmPreset = "full" | "read" | "none" | "custom"

function presetFor(keys: Set<string>, readKeys: string[]): CrmPreset {
  const rest = [...keys].filter((key) => key !== CRM_CAP.admin)
  if (keys.has(CRM_CAP.all)) return "full"
  if (rest.length === 0) return "none"
  if (rest.length === readKeys.length && readKeys.every((key) => keys.has(key))) return "read"
  return "custom"
}

export function CrmPermissionPicker({
  group,
  value,
  onChange,
  targetRole,
  canGrantAdmin,
  disabled = false,
}: {
  group: CapabilityGroup
  value: Set<string>
  onChange: (next: Set<string>) => void
  /** The role the member will have once saved. */
  targetRole: "member" | "admin"
  canGrantAdmin: boolean
  disabled?: boolean
}) {
  const adminCap = group.capabilities.find((c) => c.key === CRM_CAP.admin)
  const individual = useMemo(
    () => group.capabilities.filter((c) => c.key !== CRM_CAP.all && c.key !== CRM_CAP.admin),
    [group],
  )
  const readKeys = useMemo(() => individual.filter((c) => c.read).map((c) => c.key), [individual])

  const keepAdmin = (next: Set<string>) => {
    if (value.has(CRM_CAP.admin)) next.add(CRM_CAP.admin)
    return next
  }

  const preset = presetFor(value, readKeys)
  const applyPreset = (next: string) => {
    if (next === "full") onChange(keepAdmin(new Set([CRM_CAP.all])))
    else if (next === "read") onChange(keepAdmin(new Set(readKeys)))
    else if (next === "none") onChange(keepAdmin(new Set()))
    // "custom" keeps the boxes as they are; with Full ticked, it opens them.
    else if (value.has(CRM_CAP.all)) {
      const opened = new Set(individual.map((c) => c.key))
      onChange(keepAdmin(opened))
    }
  }

  const toggle = (key: string, on: boolean) => {
    const next = new Set(value)
    next.delete(CRM_CAP.all)
    if (on) next.add(key)
    else next.delete(key)
    onChange(next)
  }

  // Opening the CRM comes with any other CRM permission.
  const impliesView = [...value].some((key) => key !== CRM_CAP.view)

  const row = (capability: Capability, checked: boolean, rowDisabled: boolean, onToggle: (on: boolean) => void, note?: string) => (
    <label
      key={capability.key}
      className={`flex items-start gap-3 rounded-lg border p-3 ${rowDisabled ? "opacity-70" : "cursor-pointer hover:bg-muted/40"}`}
    >
      <Checkbox
        className="mt-0.5"
        checked={checked}
        disabled={rowDisabled}
        onCheckedChange={(state) => onToggle(state === true)}
      />
      <span className="min-w-0">
        <span className="flex items-center gap-1.5 text-sm font-medium text-black dark:text-white">
          {capability.label}
          {capability.hint ? <InfoTip>{capability.hint}</InfoTip> : null}
        </span>
        {note ? <span className="mt-0.5 block text-xs text-muted-foreground">{note}</span> : null}
      </span>
    </label>
  )

  const adminRow = adminCap
    ? row(
        adminCap,
        value.has(CRM_CAP.admin),
        disabled || !canGrantAdmin,
        (on) => {
          const next = new Set(value)
          if (on) next.add(CRM_CAP.admin)
          else next.delete(CRM_CAP.admin)
          onChange(next)
        },
        canGrantAdmin ? undefined : "Only the superadmin can change this.",
      )
    : null

  if (targetRole === "admin") {
    return (
      <div className="space-y-2">
        <p className="rounded-lg border bg-muted/30 p-3 text-sm text-muted-foreground">
          Admins hold every CRM permission except CRM admin.
        </p>
        {adminRow}
      </div>
    )
  }

  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between gap-3">
        <Label className="text-xs uppercase tracking-wide text-muted-foreground">CRM access</Label>
        <div className="w-44">
          <Select value={preset} onValueChange={applyPreset} disabled={disabled}>
            <SelectTrigger className="h-8">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="full">Full CRM</SelectItem>
              <SelectItem value="read">Read-only</SelectItem>
              <SelectItem value="none">No CRM</SelectItem>
              <SelectItem value="custom">Custom</SelectItem>
            </SelectContent>
          </Select>
        </div>
      </div>

      {preset === "full" ? (
        <p className="rounded-lg border bg-muted/30 p-3 text-sm text-muted-foreground">
          Full CRM: every CRM permission except CRM admin, including any added later. Pick another option to choose
          them one at a time.
        </p>
      ) : (
        <div className="space-y-2">
          {individual.map((capability) => {
            if (capability.key === CRM_CAP.view) {
              return row(
                capability,
                value.has(CRM_CAP.view) || impliesView,
                disabled || impliesView,
                (on) => toggle(capability.key, on),
                impliesView ? "Included with any other CRM permission." : undefined,
              )
            }
            return row(capability, value.has(capability.key), disabled, (on) => toggle(capability.key, on))
          })}
        </div>
      )}

      {adminRow}
    </div>
  )
}
