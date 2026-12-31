"use client"

import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import Link from "next/link"
import {
  ArrowUpRight,
  BellPlus,
  CalendarClock,
  Loader2,
  LogOut,
  Pause,
  Pencil,
  Play,
  Send,
  Trash2,
  Users,
} from "lucide-react"

import { PageHeader } from "@/components/page-header"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { InfoTip } from "@/components/ui/info-tip"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Switch } from "@/components/ui/switch"
import { Textarea } from "@/components/ui/textarea"
import { useApp } from "@/context/AppProvider"
import { useToast } from "@/hooks/use-toast"
import {
  WEEKDAYS,
  fiscalEndLabel,
  fiscalStartLabel,
  isFiscalFrequency,
  periodEndsLabel,
  scheduleSummary,
} from "@/lib/fiscal-year"
import {
  CUSTOM_NOTIFICATION_MAX_OFFSET_DAYS,
  type CustomNotification,
  type CustomNotificationFrequency,
  type CustomNotificationInput,
  type CustomNotificationSchedule,
  type MyTeam,
  type MyTeamsView,
  type NotificationTestResult,
} from "@/types/notifications"

import {
  describeRule,
  formatWhen,
  isCustomTopic,
  memberLabel,
  plural,
  resolveTeamRule,
  sentence,
  type HubContext,
  type SendResult,
} from "./notification-hub-shared"
import { RuleDialog, TeamPeople, TeamResources, TeamRules } from "./notification-hub-team-routing"

/**
 * My Team: the notification teams a member of SFLuv is on.
 *
 * Everybody on a team sees who is on it, what it is given and who on it gets
 * each thing. Its lead and team admins also change where those go inside the
 * team, and add, change and remove the team's own reminders: a label and a
 * schedule, daily to yearly, the longer ones counted from the organization's
 * fiscal year. Which topics a team is given stays with the organization's
 * admins, on the Notification Hub.
 */

const LABEL_MAX = 80
const DESCRIPTION_MAX = 500

const FREQUENCIES: Array<{ id: CustomNotificationFrequency; label: string }> = [
  { id: "daily", label: "Every day" },
  { id: "weekly", label: "Every week" },
  { id: "monthly", label: "Every month" },
  { id: "quarterly", label: "Every fiscal quarter" },
  { id: "biannual", label: "Every fiscal half-year" },
  { id: "yearly", label: "Every fiscal year" },
]

const PERIOD_NAME: Record<string, string> = { quarterly: "quarter", biannual: "half-year", yearly: "fiscal year" }

const ROLE_LABEL: Record<MyTeam["my_role"], string> = { lead: "Lead", admin: "Team admin", member: "Member" }

export function MyTeamPanel() {
  const { authFetch } = useApp()
  const { toast } = useToast()
  const [view, setView] = useState<MyTeamsView | null>(null)
  const [loading, setLoading] = useState(true)
  const [forbidden, setForbidden] = useState(false)
  const [failed, setFailed] = useState(false)
  const [teamId, setTeamId] = useState<number | null>(null)

  // As on the hub: a load that began before a change finished would put back
  // what the change replaced, so it only lands when nothing is in flight.
  const inflight = useRef(0)
  const generation = useRef(0)

  const load = useCallback(async () => {
    const started = generation.current
    try {
      const res = await authFetch("/organizations/mine/my-teams")
      if (!res.ok) {
        if (res.status === 403 || res.status === 404) setForbidden(true)
        else setFailed(true)
        return
      }
      const next = (await res.json()) as MyTeamsView
      setFailed(false)
      setForbidden(false)
      if (inflight.current === 0 && generation.current === started) setView(next)
    } catch {
      setFailed(true)
    } finally {
      setLoading(false)
    }
  }, [authFetch])

  useEffect(() => {
    void load()
  }, [load])

  const change = useCallback(
    async <T,>(work: () => Promise<T>): Promise<T> => {
      inflight.current += 1
      generation.current += 1
      try {
        return await work()
      } finally {
        inflight.current -= 1
        if (inflight.current === 0) void load()
      }
    },
    [load],
  )

  const send = useCallback(
    async (path: string, method: string, body?: unknown): Promise<SendResult> => {
      try {
        const res = await authFetch(path, {
          method,
          headers: body === undefined ? undefined : { "Content-Type": "application/json" },
          body: body === undefined ? undefined : JSON.stringify(body),
        })
        const text = await res.text()
        if (res.ok) {
          let data: unknown = null
          try {
            data = text ? JSON.parse(text) : null
          } catch {
            data = null
          }
          return { ok: true, data }
        }
        return { ok: false, error: sentence(text.trim()) || (res.status === 403 ? "You can't change this." : "Please try again.") }
      } catch {
        return { ok: false, error: "Could not reach the server. Please try again." }
      }
    },
    [authFetch],
  )

  const fail = useCallback(
    (title: string, error: string) => toast({ title, description: error, variant: "destructive" }),
    [toast],
  )

  const teamsById = useMemo(() => new Map((view?.teams ?? []).map((team) => [team.id, team])), [view])
  const memberById = useMemo(() => new Map((view?.members ?? []).map((member) => [member.user_id, member])), [view])
  const orgMemberIds = useMemo(() => new Set(memberById.keys()), [memberById])
  const hub: HubContext = useMemo(
    () => ({ teamsById, memberById, orgMemberIds, send, fail, change }),
    [teamsById, memberById, orgMemberIds, send, fail, change],
  )

  if (loading) {
    return (
      <div className="container mx-auto flex min-h-[40vh] items-center justify-center">
        <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" />
      </div>
    )
  }

  if (forbidden) {
    return (
      <div className="container mx-auto">
        <PageHeader title="My Team" />
        <p className="text-sm text-muted-foreground">My Team is for members of SFLuv&apos;s own organization.</p>
      </div>
    )
  }

  if (!view) {
    return (
      <div className="container mx-auto">
        <PageHeader title="My Team" />
        <div className="flex flex-wrap items-center gap-3">
          <p className="text-sm text-muted-foreground">
            {failed ? "Your teams could not be loaded." : "Nothing to show."}
          </p>
          <Button size="sm" variant="outline" onClick={() => void load()}>
            Retry
          </Button>
        </div>
      </div>
    )
  }

  const team = view.teams.find((entry) => entry.id === teamId) ?? view.teams[0]

  return (
    <div>
      <PageHeader
        title={
          <span className="flex items-center gap-2">
            My Team
            <InfoTip label="About My Team">
              The teams you&apos;re on, who&apos;s on them, and what each one is told about. Team leads and team admins
              choose who on the team gets each notification, and set the team&apos;s own reminders.
            </InfoTip>
          </span>
        }
        actions={
          view.can_edit_hub || view.teams.some((entry) => entry.can_manage) ? (
            <Button asChild variant="outline" size="sm">
              <Link href="/notification-hub">
                Notification Hub
                <ArrowUpRight className="ml-2 h-4 w-4" />
              </Link>
            </Button>
          ) : null
        }
      />
      <div className="container mx-auto space-y-section">
        {!team ? (
          <p className="text-sm text-muted-foreground">
            You&apos;re not on a team yet. SFLuv&apos;s organization admins add people to teams on the Notification Hub.
          </p>
        ) : (
          <>
            {view.teams.length > 1 ? (
              <div className="max-w-xs space-y-2">
                <Label htmlFor="my-team-select">Team</Label>
                <Select value={String(team.id)} onValueChange={(value) => setTeamId(Number(value))}>
                  <SelectTrigger id="my-team-select">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {view.teams.map((entry) => (
                      <SelectItem key={entry.id} value={String(entry.id)}>
                        {entry.name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            ) : null}
            <TeamView key={team.id} team={team} view={view} hub={hub} />
          </>
        )}
      </div>
    </div>
  )
}

function TeamView({ team, view, hub }: { team: MyTeam; view: MyTeamsView; hub: HubContext }) {
  const [leaving, setLeaving] = useState(false)
  const assigned = view.topics.filter((topic) => !isCustomTopic(topic.id))

  return (
    <div className="space-y-section">
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="min-w-0 space-y-1">
              <CardTitle className="flex flex-wrap items-center gap-2 text-black dark:text-white">
                <Users className="h-5 w-5 text-muted-foreground" />
                {team.name}
                <Badge variant="outline" className="font-normal">
                  {ROLE_LABEL[team.my_role]}
                </Badge>
              </CardTitle>
              {team.description ? <CardDescription>{team.description}</CardDescription> : null}
            </div>
            <Button
              variant="outline"
              size="sm"
              className="text-red-600 hover:bg-red-50 dark:hover:bg-red-950/30"
              onClick={() => setLeaving(true)}
            >
              <LogOut className="mr-2 h-4 w-4" />
              Leave team
            </Button>
          </div>
        </CardHeader>
        <CardContent>
          <TeamPeople team={team} hub={hub} canChooseAdmins={view.can_edit_hub || team.my_role === "lead"} />
        </CardContent>
      </Card>

      <CustomNotifications team={team} view={view} hub={hub} />

      <Card>
        <CardContent className="pt-card">
          <TeamRules team={team} topics={assigned} hub={hub} readOnly={!team.can_manage} title="Assigned notifications" />
        </CardContent>
      </Card>

      {team.can_manage ? (
        <Card>
          <CardContent className="pt-card">
            <TeamResources team={team} hub={hub} />
          </CardContent>
        </Card>
      ) : null}

      {leaving ? <LeaveDialog team={team} view={view} hub={hub} onClose={() => setLeaving(false)} /> : null}
    </div>
  )
}

// ── Leaving ──────────────────────────────────────────────────────────────────

function LeaveDialog({ team, view, hub, onClose }: { team: MyTeam; view: MyTeamsView; hub: HubContext; onClose: () => void }) {
  const { toast } = useToast()
  const [saving, setSaving] = useState(false)
  const others = team.member_ids.filter((id) => id !== view.my_user_id && hub.orgMemberIds.has(id))
  const lead = team.lead_user_id === view.my_user_id

  const leave = () =>
    hub.change(async () => {
      setSaving(true)
      try {
        const result = await hub.send(`/organizations/mine/notification-teams/${team.id}/leave`, "POST")
        if (!result.ok) {
          hub.fail("Could not take you off the team", result.error)
          return
        }
        toast({ title: `You left ${team.name}` })
        onClose()
      } finally {
        setSaving(false)
      }
    })

  return (
    <Dialog open onOpenChange={(open) => !open && !saving && onClose()}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Leave {team.name}?</DialogTitle>
          <DialogDescription>
            {others.length === 0
              ? "You're the only one on this team. Once you leave, what it's given goes to the catch-all team, if there is one, until somebody is added."
              : lead
                ? "You lead this team. It passes to whoever joined it first after you, and anything only you were given goes to them."
                : `Anything only you were given goes to the team's lead, ${memberLabel(hub.memberById.get(team.lead_user_id))}.`}{" "}
            An organization admin can add you back.
          </DialogDescription>
        </DialogHeader>
        <DialogFooter className="gap-2 sm:gap-2">
          <Button variant="outline" onClick={onClose} disabled={saving}>
            Cancel
          </Button>
          <Button className="bg-red-600 text-white hover:bg-red-700" onClick={() => void leave()} disabled={saving}>
            {saving ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <LogOut className="mr-2 h-4 w-4" />}
            Leave team
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// ── The team's own reminders ─────────────────────────────────────────────────

const inputOf = (custom: CustomNotification, change: Partial<CustomNotificationInput> = {}): CustomNotificationInput => ({
  label: custom.label,
  description: custom.description,
  schedule: custom.schedule,
  paused: custom.paused,
  ...change,
})

function CustomNotifications({ team, view, hub }: { team: MyTeam; view: MyTeamsView; hub: HubContext }) {
  const { toast } = useToast()
  const [editing, setEditing] = useState<CustomNotification | "new" | null>(null)
  const [routing, setRouting] = useState<CustomNotification | null>(null)
  const [deleting, setDeleting] = useState<CustomNotification | null>(null)
  const [busy, setBusy] = useState<Set<number>>(new Set())
  const fiscal = view.fiscal_year_end ?? null
  const base = `/organizations/mine/notification-teams/${team.id}/custom-notifications`

  const withBusy = async (id: number, work: () => Promise<void>) => {
    setBusy((current) => new Set(current).add(id))
    try {
      await hub.change(work)
    } finally {
      setBusy((current) => {
        const copy = new Set(current)
        copy.delete(id)
        return copy
      })
    }
  }

  const togglePause = (custom: CustomNotification) =>
    withBusy(custom.id, async () => {
      const result = await hub.send(`${base}/${custom.id}`, "PUT", inputOf(custom, { paused: !custom.paused }))
      if (!result.ok) {
        hub.fail(custom.paused ? "Could not resume it" : "Could not pause it", result.error)
        return
      }
      toast({ title: custom.paused ? `${custom.label} is back on` : `${custom.label} is paused` })
    })

  const sendTest = (custom: CustomNotification) =>
    withBusy(custom.id, async () => {
      const result = await hub.send("/organizations/mine/notification-hub/test", "POST", { topic: custom.topic, team_id: team.id })
      if (!result.ok) {
        hub.fail(`Could not send a test of ${custom.label}`, result.error)
        return
      }
      const sent = result.data as NotificationTestResult | null
      if (!sent || sent.reached_nobody) {
        toast({ title: `The test of ${custom.label} reached nobody`, variant: "warning" })
        return
      }
      toast({ title: "Test sent", description: `${sent.people} ${plural(sent.people, "person", "people")}` })
    })

  const remove = (custom: CustomNotification) =>
    withBusy(custom.id, async () => {
      const result = await hub.send(`${base}/${custom.id}`, "DELETE")
      if (!result.ok) {
        hub.fail("Could not delete it", result.error)
        return
      }
      setDeleting(null)
      toast({ title: `Deleted ${custom.label}` })
    })

  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-3">
          <CardTitle className="flex items-center gap-2 text-lg text-black dark:text-white">
            Team reminders
            <InfoTip label="About team reminders">
              Reminders {team.name} set for itself, on its own schedule. Each goes to whoever the team chooses, like any
              other notification, and only to this team. Quarterly, half-yearly and yearly ones count from the end of
              SFLuv&apos;s fiscal year{fiscal ? ` (${fiscalEndLabel(fiscal)})` : ""}. Times are Pacific.
            </InfoTip>
          </CardTitle>
          {team.can_manage ? (
            <Button size="sm" onClick={() => setEditing("new")}>
              <BellPlus className="mr-2 h-4 w-4" />
              Add reminder
            </Button>
          ) : null}
        </div>
      </CardHeader>
      <CardContent>
        {team.custom_notifications.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            {team.can_manage
              ? "No reminders yet. Add one for anything the team does on a schedule: a weekly check-in, a monthly report, a filing due after each quarter."
              : "This team hasn't set any reminders."}
          </p>
        ) : (
          <div className="divide-y rounded-lg border">
            {team.custom_notifications.map((custom) => {
              const rule = resolveTeamRule(team, custom.topic, false)
              const working = busy.has(custom.id)
              return (
                <div key={custom.id} className="flex flex-col gap-3 px-4 py-3 lg:flex-row lg:items-start lg:justify-between lg:gap-4">
                  <div className="min-w-0 flex-1 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-sm font-medium text-black dark:text-white">{custom.label}</span>
                      {custom.paused ? (
                        <Badge variant="outline" className="font-normal">
                          Paused
                        </Badge>
                      ) : null}
                    </div>
                    {custom.description ? (
                      <p className="break-words text-sm text-muted-foreground">{custom.description}</p>
                    ) : null}
                    <p className="flex flex-wrap items-center gap-x-1.5 text-sm text-muted-foreground">
                      <CalendarClock className="h-3.5 w-3.5 shrink-0" />
                      <span>{custom.summary}</span>
                      {custom.period_ends ? <span>· periods end {custom.period_ends}</span> : null}
                    </p>
                    <p className="text-xs text-muted-foreground">
                      {custom.paused
                        ? "Not going out while paused."
                        : custom.next_run_at
                          ? `Next: ${formatWhen(custom.next_run_at)}`
                          : "No next time. Set the organization's fiscal year end on My Organization."}
                      {custom.last_run_at ? ` · Last went out ${formatWhen(custom.last_run_at)}` : ""}
                    </p>
                    <p className="break-words text-xs text-muted-foreground">
                      Goes to: {describeRule(rule, team, hub.memberById)}
                      {team.rules[custom.topic] ? "" : " (the team's default)"}
                    </p>
                  </div>
                  {team.can_manage ? (
                    <div className="flex flex-wrap items-center gap-2 lg:shrink-0">
                      <Button variant="outline" size="sm" onClick={() => setEditing(custom)} disabled={working}>
                        <Pencil className="mr-2 h-4 w-4" />
                        Edit
                      </Button>
                      <Button variant="outline" size="sm" onClick={() => setRouting(custom)} disabled={working}>
                        <Users className="mr-2 h-4 w-4" />
                        Who gets it
                      </Button>
                      <Button variant="ghost" size="sm" onClick={() => void sendTest(custom)} disabled={working}>
                        <Send className="mr-2 h-4 w-4" />
                        Test
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon"
                        className="h-8 w-8"
                        onClick={() => void togglePause(custom)}
                        disabled={working}
                        aria-label={custom.paused ? `Resume ${custom.label}` : `Pause ${custom.label}`}
                        title={custom.paused ? "Resume" : "Pause"}
                      >
                        {working ? <Loader2 className="h-4 w-4 animate-spin" /> : custom.paused ? <Play className="h-4 w-4" /> : <Pause className="h-4 w-4" />}
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon"
                        className="h-8 w-8 text-red-600"
                        onClick={() => setDeleting(custom)}
                        disabled={working}
                        aria-label={`Delete ${custom.label}`}
                        title="Delete"
                      >
                        <Trash2 className="h-4 w-4" />
                      </Button>
                    </div>
                  ) : null}
                </div>
              )
            })}
          </div>
        )}
      </CardContent>

      {editing ? (
        <ReminderDialog
          team={team}
          hub={hub}
          fiscal={fiscal}
          existing={editing === "new" ? null : editing}
          path={editing === "new" ? base : `${base}/${editing.id}`}
          onClose={() => setEditing(null)}
        />
      ) : null}

      {routing ? (
        <RuleDialog
          team={team}
          hub={hub}
          row={{ key: routing.topic, label: routing.label, testable: true }}
          initial={resolveTeamRule(team, routing.topic, false)}
          hasOwnRule={Boolean(team.rules[routing.topic])}
          onClose={() => setRouting(null)}
        />
      ) : null}

      {deleting ? (
        <Dialog open onOpenChange={(open) => !open && setDeleting(null)}>
          <DialogContent className="sm:max-w-md">
            <DialogHeader>
              <DialogTitle>Delete {deleting.label}?</DialogTitle>
              <DialogDescription>It stops going out. Reminders it already sent stay in people&apos;s history.</DialogDescription>
            </DialogHeader>
            <DialogFooter className="gap-2 sm:gap-2">
              <Button variant="outline" onClick={() => setDeleting(null)}>
                Cancel
              </Button>
              <Button
                className="bg-red-600 text-white hover:bg-red-700"
                onClick={() => void remove(deleting)}
                disabled={busy.has(deleting.id)}
              >
                {busy.has(deleting.id) ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Trash2 className="mr-2 h-4 w-4" />}
                Delete
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      ) : null}
    </Card>
  )
}

/** When before, on or after the end of a fiscal period a reminder goes. */
type OffsetWhen = "before" | "on" | "after"

function ReminderDialog({
  team,
  hub,
  fiscal,
  existing,
  path,
  onClose,
}: {
  team: MyTeam
  hub: HubContext
  fiscal: { month: number; day: number } | null
  existing: CustomNotification | null
  path: string
  onClose: () => void
}) {
  const { toast } = useToast()
  const start = existing?.schedule
  const [label, setLabel] = useState(existing?.label ?? "")
  const [description, setDescription] = useState(existing?.description ?? "")
  const [frequency, setFrequency] = useState<CustomNotificationFrequency>(start?.frequency ?? "weekly")
  const [time, setTime] = useState(start?.time ?? "09:00")
  const [weekday, setWeekday] = useState(start?.weekday ?? 1)
  const [dayOfMonth, setDayOfMonth] = useState(start?.day_of_month || 1)
  const [offsetWhen, setOffsetWhen] = useState<OffsetWhen>(
    !start || start.offset_days === 0 ? "on" : start.offset_days > 0 ? "after" : "before",
  )
  const [offsetDays, setOffsetDays] = useState(start && start.offset_days !== 0 ? String(Math.abs(start.offset_days)) : "15")
  const [paused, setPaused] = useState(existing?.paused ?? false)
  const [saving, setSaving] = useState(false)

  const fiscalChosen = isFiscalFrequency(frequency)
  const days = Math.trunc(Number(offsetDays))
  const offsetValid = offsetWhen === "on" || (Number.isFinite(days) && days >= 1 && days <= CUSTOM_NOTIFICATION_MAX_OFFSET_DAYS)
  const schedule: CustomNotificationSchedule = {
    frequency,
    time,
    weekday: frequency === "weekly" ? weekday : 0,
    day_of_month: frequency === "monthly" ? dayOfMonth : 0,
    offset_days: fiscalChosen && offsetWhen !== "on" && offsetValid ? (offsetWhen === "before" ? -days : days) : 0,
  }
  const problem = !label.trim()
    ? "Give it a label."
    : !/^\d{2}:\d{2}$/.test(time)
      ? "Choose a time."
      : fiscalChosen && !fiscal
        ? "Set the organization's fiscal year end on My Organization first."
        : fiscalChosen && !offsetValid
          ? `Choose between 1 and ${CUSTOM_NOTIFICATION_MAX_OFFSET_DAYS} days.`
          : ""

  const save = async () => {
    if (problem) return
    setSaving(true)
    try {
      await hub.change(async () => {
        const body: CustomNotificationInput = { label: label.trim(), description: description.trim(), schedule, paused }
        const result = await hub.send(path, existing ? "PUT" : "POST", body)
        if (!result.ok) {
          hub.fail("Could not save the reminder", result.error)
          return
        }
        toast({ title: existing ? `Saved ${body.label}` : `${body.label} added to ${team.name}` })
        onClose()
      })
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && !saving && onClose()}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{existing ? `Edit ${existing.label}` : "Add a reminder"}</DialogTitle>
          <DialogDescription>
            {existing
              ? "Changing the schedule starts it again from now."
              : `It goes to whoever ${team.name}'s default sends to. Choose who gets it after saving.`}
          </DialogDescription>
        </DialogHeader>

        <form
          className="space-y-5"
          onSubmit={(event) => {
            event.preventDefault()
            void save()
          }}
        >
          <div className="space-y-1.5">
            <Label htmlFor="reminder-label">Label</Label>
            <Input
              id="reminder-label"
              value={label}
              maxLength={LABEL_MAX}
              onChange={(event) => setLabel(event.target.value)}
              placeholder="Like “Send the quarterly report”"
              autoFocus
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="reminder-description">Details (optional)</Label>
            <Textarea
              id="reminder-description"
              value={description}
              maxLength={DESCRIPTION_MAX}
              rows={3}
              onChange={(event) => setDescription(event.target.value)}
              placeholder="What to do when it comes in"
            />
          </div>

          <div className="grid gap-4 sm:grid-cols-2">
            <div className="space-y-1.5">
              <Label htmlFor="reminder-frequency">Repeats</Label>
              <Select value={frequency} onValueChange={(value) => setFrequency(value as CustomNotificationFrequency)}>
                <SelectTrigger id="reminder-frequency">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {FREQUENCIES.map((entry) => (
                    <SelectItem key={entry.id} value={entry.id} disabled={isFiscalFrequency(entry.id) && !fiscal}>
                      {entry.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="reminder-time">At (Pacific)</Label>
              <Input id="reminder-time" type="time" step={300} value={time} onChange={(event) => setTime(event.target.value)} />
            </div>
          </div>

          {frequency === "weekly" ? (
            <div className="max-w-xs space-y-1.5">
              <Label htmlFor="reminder-weekday">On</Label>
              <Select value={String(weekday)} onValueChange={(value) => setWeekday(Number(value))}>
                <SelectTrigger id="reminder-weekday">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {WEEKDAYS.map((name, index) => (
                    <SelectItem key={name} value={String(index)}>
                      {name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          ) : null}

          {frequency === "monthly" ? (
            <div className="max-w-xs space-y-1.5">
              <Label htmlFor="reminder-day">On the</Label>
              <Select value={String(dayOfMonth)} onValueChange={(value) => setDayOfMonth(Number(value))}>
                <SelectTrigger id="reminder-day">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {Array.from({ length: 31 }, (_, index) => (
                    <SelectItem key={index + 1} value={String(index + 1)}>
                      {index + 1 === 31 ? "Last day" : index + 1}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          ) : null}

          {fiscalChosen ? (
            <div className="space-y-2">
              <Label htmlFor="reminder-offset-when">When</Label>
              <div className="flex flex-wrap items-center gap-2">
                {offsetWhen !== "on" ? (
                  <>
                    <Input
                      aria-label="Days"
                      type="number"
                      min={1}
                      max={CUSTOM_NOTIFICATION_MAX_OFFSET_DAYS}
                      value={offsetDays}
                      onChange={(event) => setOffsetDays(event.target.value)}
                      className="w-20"
                    />
                    <span className="text-sm">days</span>
                  </>
                ) : null}
                <Select value={offsetWhen} onValueChange={(value) => setOffsetWhen(value as OffsetWhen)}>
                  <SelectTrigger id="reminder-offset-when" className="w-auto min-w-36">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="before">before</SelectItem>
                    <SelectItem value="on">on the last day of</SelectItem>
                    <SelectItem value="after">after</SelectItem>
                  </SelectContent>
                </Select>
                <span className="text-sm">
                  {offsetWhen === "on" ? `each ${PERIOD_NAME[frequency]}` : `each ${PERIOD_NAME[frequency]} ends`}
                </span>
              </div>
              {fiscal ? (
                <p className="text-xs text-muted-foreground">
                  SFLuv&apos;s fiscal year runs {fiscalStartLabel(fiscal)} to {fiscalEndLabel(fiscal)}, so{" "}
                  {frequency === "yearly" ? "it ends" : `${PERIOD_NAME[frequency]}s end`} {periodEndsLabel(fiscal, frequency)}.
                </p>
              ) : null}
            </div>
          ) : null}

          {existing ? (
            <div className="flex items-center justify-between gap-3">
              <Label htmlFor="reminder-paused">Paused</Label>
              <Switch id="reminder-paused" checked={paused} onCheckedChange={setPaused} />
            </div>
          ) : null}

          <p className="rounded-lg bg-muted/60 px-3 py-2 text-sm">
            {problem ? <span className="text-muted-foreground">{problem}</span> : scheduleSummary(schedule)}
          </p>

          <DialogFooter className="gap-2 sm:gap-2">
            <Button type="button" variant="outline" onClick={onClose} disabled={saving}>
              Cancel
            </Button>
            <Button type="submit" disabled={saving || Boolean(problem)}>
              {saving ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : null}
              {existing ? "Save" : "Add reminder"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
