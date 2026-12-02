"use client"

import { useCallback, useEffect, useState } from "react"
import { CheckCircle2, Circle, Loader2, Mail } from "lucide-react"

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
import { useApp } from "@/context/AppProvider"

interface RosterWaiverRef {
  form_id: string
  slug: string
  title: string
}

interface RosterSignup {
  signup_id: string
  first_name: string
  last_name: string
  email: string
  source: string
  signed_up_at: number
  confirmed: boolean
  waivers: { form_id: string; signed: boolean; signed_at?: number }[]
  complete: boolean
}

interface RosterResponse {
  waivers: RosterWaiverRef[]
  signups: RosterSignup[]
  missing_count: number
}

interface EventRosterModalProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  eventId: string
  eventTitle: string
  /** Reminders make no sense once the event is over. */
  ended: boolean
}

/**
 * Who is signed up for an event, and which of its required waivers each
 * person has signed. Waivers can be attached after people sign up, so this is
 * also where an admin emails the people still missing one.
 *
 * Messages are shown inline: this app has no toast host mounted.
 */
export function EventRosterModal({ open, onOpenChange, eventId, eventTitle, ended }: EventRosterModalProps) {
  const { authFetch } = useApp()
  const [roster, setRoster] = useState<RosterResponse | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState("")
  const [confirmingRemind, setConfirmingRemind] = useState(false)
  const [reminding, setReminding] = useState(false)
  const [notice, setNotice] = useState("")

  const load = useCallback(async () => {
    setLoading(true)
    setError("")
    try {
      const res = await authFetch(`/admin/volunteer-events/${eventId}/signups`)
      if (!res.ok) throw new Error((await res.text()).trim() || "Could not load the sign-ups.")
      setRoster((await res.json()) as RosterResponse)
    } catch (loadError) {
      setError(loadError instanceof Error ? loadError.message : "Could not load the sign-ups.")
    } finally {
      setLoading(false)
    }
  }, [authFetch, eventId])

  useEffect(() => {
    if (open) void load()
  }, [open, load])

  const remind = async () => {
    setReminding(true)
    setError("")
    setNotice("")
    try {
      const res = await authFetch(`/admin/volunteer-events/${eventId}/waivers/remind`, { method: "POST" })
      const body = await res.json().catch(() => ({}))
      if (!res.ok) throw new Error(body?.message || "Could not send the reminders.")
      const emailed = Number(body?.emailed ?? 0)
      const failed = Number(body?.failed ?? 0)
      setNotice(
        `Emailed ${emailed} ${emailed === 1 ? "person" : "people"} a link to sign.` +
          (failed > 0 ? ` ${failed} could not be sent; try again in a few minutes.` : ""),
      )
      setConfirmingRemind(false)
    } catch (remindError) {
      setError(remindError instanceof Error ? remindError.message : "Could not send the reminders.")
    } finally {
      setReminding(false)
    }
  }

  const waivers = roster?.waivers ?? []
  const missing = roster?.missing_count ?? 0

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-3xl max-h-[85vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>Sign-ups</DialogTitle>
          <DialogDescription>
            {eventTitle}
            {waivers.length > 0 && (
              <> · Waivers required: {waivers.map((waiver) => waiver.title).join(", ")}</>
            )}
          </DialogDescription>
        </DialogHeader>

        {loading && !roster ? (
          <div className="flex items-center gap-2 py-8 text-sm text-muted-foreground">
            <Loader2 className="h-4 w-4 animate-spin" /> Loading sign-ups…
          </div>
        ) : roster && roster.signups.length === 0 ? (
          <p className="py-6 text-sm text-muted-foreground">Nobody has signed up yet.</p>
        ) : roster ? (
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead>
                <tr className="border-b text-left text-xs text-muted-foreground">
                  <th className="py-2 pr-3 font-medium">Volunteer</th>
                  <th className="py-2 pr-3 font-medium">Signed up</th>
                  {waivers.map((waiver) => (
                    <th key={waiver.form_id} className="py-2 pr-3 font-medium">{waiver.title}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {roster.signups.map((signup) => (
                  <tr key={signup.signup_id} className="border-b last:border-0">
                    <td className="py-2 pr-3">
                      <div className="font-medium">
                        {[signup.first_name, signup.last_name].filter(Boolean).join(" ") || signup.email}
                      </div>
                      <div className="text-xs text-muted-foreground">{signup.email}</div>
                    </td>
                    <td className="py-2 pr-3 text-xs text-muted-foreground">
                      {new Date(signup.signed_up_at * 1000).toLocaleDateString(undefined, { month: "short", day: "numeric" })}
                      {!signup.confirmed && (
                        <Badge variant="outline" className="ml-2 text-[10px]">email not confirmed</Badge>
                      )}
                    </td>
                    {waivers.map((waiver) => {
                      const state = signup.waivers.find((w) => w.form_id === waiver.form_id)
                      return (
                        <td key={waiver.form_id} className="py-2 pr-3">
                          {state?.signed ? (
                            <span className="inline-flex items-center gap-1 text-green-700 dark:text-green-400">
                              <CheckCircle2 className="h-4 w-4" /> Signed
                            </span>
                          ) : (
                            <span className="inline-flex items-center gap-1 text-amber-700 dark:text-amber-400">
                              <Circle className="h-4 w-4" /> Missing
                            </span>
                          )}
                        </td>
                      )
                    })}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : null}

        {notice !== "" && <p className="text-sm text-green-700 dark:text-green-400">{notice}</p>}
        {error !== "" && <p className="text-sm text-destructive">{error}</p>}

        {waivers.length > 0 && missing > 0 && !ended && (
          <DialogFooter className="flex-col items-stretch gap-2 sm:flex-row sm:items-center sm:justify-between">
            {confirmingRemind ? (
              <>
                <p className="text-sm">
                  Email {missing} {missing === 1 ? "person" : "people"} a link to sign what they're missing?
                </p>
                <div className="flex gap-2">
                  <Button variant="outline" size="sm" disabled={reminding} onClick={() => setConfirmingRemind(false)}>
                    Cancel
                  </Button>
                  <Button size="sm" disabled={reminding} onClick={remind}>
                    {reminding && <Loader2 className="mr-2 h-3.5 w-3.5 animate-spin" />}
                    Send emails
                  </Button>
                </div>
              </>
            ) : (
              <>
                <p className="text-sm text-muted-foreground">
                  {missing} {missing === 1 ? "person hasn't" : "people haven't"} signed every waiver.
                </p>
                <Button size="sm" onClick={() => setConfirmingRemind(true)}>
                  <Mail className="mr-2 h-3.5 w-3.5" />
                  Email them a link to sign
                </Button>
              </>
            )}
          </DialogFooter>
        )}
      </DialogContent>
    </Dialog>
  )
}
