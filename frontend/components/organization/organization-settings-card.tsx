"use client"

import { useEffect, useState } from "react"
import { Loader2 } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { InfoTip } from "@/components/ui/info-tip"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { useApp } from "@/context/AppProvider"
import { useToast } from "@/hooks/use-toast"
import { MONTHS, fiscalEndLabel, fiscalStartLabel, maxFiscalDay } from "@/lib/fiscal-year"
import type { Organization } from "@/types/organization"

const NOT_SET = "none"

/**
 * The organization's settings: for now, the last day of its fiscal year.
 * Everybody in the organization sees it; its admins change it. SFLuv's can be
 * changed but not removed, because its teams' quarterly, half-yearly and
 * yearly reminders count from it.
 */
export function OrganizationSettingsCard({
  org,
  canEdit,
  onSaved,
}: {
  org: Organization
  canEdit: boolean
  onSaved: () => void
}) {
  const { authFetch } = useApp()
  const { toast } = useToast()
  const saved = org.fiscal_year_end ?? null
  const [month, setMonth] = useState(saved ? String(saved.month) : NOT_SET)
  const [day, setDay] = useState(saved ? String(saved.day) : "")
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    setMonth(saved ? String(saved.month) : NOT_SET)
    setDay(saved ? String(saved.day) : "")
  }, [saved?.month, saved?.day]) // eslint-disable-line react-hooks/exhaustive-deps

  const monthNumber = month === NOT_SET ? 0 : Number(month)
  const maxDay = monthNumber ? maxFiscalDay(monthNumber) : 31
  const draft = monthNumber && day ? { month: monthNumber, day: Math.min(Number(day), maxDay) } : null
  const changed = (draft?.month ?? 0) !== (saved?.month ?? 0) || (draft?.day ?? 0) !== (saved?.day ?? 0)
  const incomplete = month !== NOT_SET && !day

  const save = async () => {
    setSaving(true)
    try {
      const res = await authFetch("/organizations/mine/fiscal-year-end", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(draft ?? { month: null, day: null }),
      })
      if (!res.ok) {
        const text = await res.text()
        toast({ title: "Could not save the fiscal year", description: text || "Please try again.", variant: "destructive" })
        return
      }
      toast({ title: draft ? `The fiscal year now ends on ${fiscalEndLabel(draft)}` : "Fiscal year end removed" })
      onSaved()
    } catch {
      toast({ title: "Could not save the fiscal year", description: "Please try again.", variant: "destructive" })
    } finally {
      setSaving(false)
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-lg text-black dark:text-white">Organization settings</CardTitle>
        {canEdit ? null : <CardDescription>Only the organization&apos;s admins can change these.</CardDescription>}
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex items-center gap-2">
          <span className="text-sm font-medium text-black dark:text-white">Fiscal year</span>
          <InfoTip label="About the fiscal year">
            Teams&apos; quarterly, half-yearly and yearly reminders on My Team count from the last day of the fiscal year.
            Changing it moves those reminders to match.
          </InfoTip>
        </div>

        {canEdit ? (
          <div className="flex flex-wrap items-end gap-3">
            <div className="space-y-1.5">
              <Label htmlFor="fiscal-month">Ends in</Label>
              <Select
                value={month}
                onValueChange={(value) => {
                  setMonth(value)
                  if (value === NOT_SET) setDay("")
                  else if (!day) setDay(String(maxFiscalDay(Number(value)) === 29 ? 28 : maxFiscalDay(Number(value))))
                }}
              >
                <SelectTrigger id="fiscal-month" className="w-40">
                  <SelectValue placeholder="Month" />
                </SelectTrigger>
                <SelectContent>
                  {org.is_house ? null : <SelectItem value={NOT_SET}>Not set</SelectItem>}
                  {MONTHS.map((name, index) => (
                    <SelectItem key={name} value={String(index + 1)}>
                      {name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="fiscal-day">On the</Label>
              <Select value={day} onValueChange={setDay} disabled={month === NOT_SET}>
                <SelectTrigger id="fiscal-day" className="w-24">
                  <SelectValue placeholder="Day" />
                </SelectTrigger>
                <SelectContent>
                  {Array.from({ length: maxDay }, (_, index) => (
                    <SelectItem key={index + 1} value={String(index + 1)}>
                      {index + 1}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <Button onClick={() => void save()} disabled={!changed || incomplete || saving}>
              {saving ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : null}
              Save
            </Button>
          </div>
        ) : null}

        <p className="text-sm text-muted-foreground">
          {draft
            ? `The fiscal year runs from ${fiscalStartLabel(draft)} to ${fiscalEndLabel(draft)}.`
            : "No fiscal year set. Teams can't use quarterly, half-yearly or yearly reminders until one is."}
        </p>
      </CardContent>
    </Card>
  )
}
