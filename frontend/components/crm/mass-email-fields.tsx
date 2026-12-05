"use client"

import { useState, type ReactNode } from "react"
import { Eye, Loader2, Mail, Monitor, Plus, Smartphone, Users, X } from "lucide-react"

import { badgeVariants, Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { InfoTip } from "@/components/ui/info-tip"
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuLabel,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { crmErrorMessage } from "@/components/crm/parts"
import {
  AudienceSummary,
  EmailFrame,
  ErrorNote,
  looksLikeEmail,
  WithAudience,
  type EditorState,
} from "@/components/crm/mass-email-shared"
import { useEmailGroups, type EmailGroup, type MassEmail, type MassEmailAudience } from "@/lib/crm/email"
import { cn } from "@/lib/utils"

/**
 * The mass email editor's cards for the envelope (subject, preheader,
 * headline, Reply-To), the recipients, and the preview; each with a read-only
 * twin for emails that can't be changed.
 */

export function fromLine(email: Pick<MassEmail, "from_name" | "from_email">) {
  return `${email.from_name || "SFLuv"} <${email.from_email || "no_reply@sfluv.org"}>`
}

function SectionHeader({
  icon: Icon,
  title,
  info,
  description,
  action,
}: {
  icon: typeof Mail
  title: string
  /** What the card is or how it works, in a tip beside the title. */
  info?: ReactNode
  /** A line of data under the title. */
  description?: ReactNode
  action?: ReactNode
}) {
  return (
    <CardHeader>
      <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2">
        <div className="min-w-0 space-y-1.5">
          <CardTitle className="flex items-center gap-2">
            <Icon className="h-5 w-5 shrink-0" aria-hidden />
            {title}
            {info ? <InfoTip>{info}</InfoTip> : null}
          </CardTitle>
          {description ? <CardDescription>{description}</CardDescription> : null}
        </div>
        {action}
      </div>
    </CardHeader>
  )
}

function Field({ id, label, hint, children }: { id: string; label: string; hint?: ReactNode; children: ReactNode }) {
  return (
    <div className="space-y-1.5">
      <Label htmlFor={id}>{label}</Label>
      {children}
      {hint ? (
        <div id={`${id}-hint`} className="text-xs text-muted-foreground">
          {hint}
        </div>
      ) : null}
    </div>
  )
}

// ── Details ──────────────────────────────────────────────────────────────────

export function DetailsCard({
  state,
  onChange,
  from,
}: {
  state: EditorState
  onChange: (patch: Partial<EditorState>) => void
  from: string
}) {
  const replyToBad = state.reply_to.trim() !== "" && !looksLikeEmail(state.reply_to)
  return (
    <Card className="min-w-0">
      <SectionHeader icon={Mail} title="Details" description={`From ${from}.`} />
      <CardContent className="space-y-4">
        <Field id="mass-email-subject" label="Subject" hint={<>Merge fields work here too, like {"{{first_name}}"}.</>}>
          <Input
            id="mass-email-subject"
            aria-describedby="mass-email-subject-hint"
            placeholder="What's this email about?"
            value={state.subject}
            onChange={(e) => onChange({ subject: e.target.value })}
          />
        </Field>
        <Field
          id="mass-email-preheader"
          label="Preheader"
          hint="The line inboxes show after the subject. It isn't shown in the email itself."
        >
          <Input
            id="mass-email-preheader"
            aria-describedby="mass-email-preheader-hint"
            placeholder="A sentence that makes people open it"
            value={state.preheader}
            onChange={(e) => onChange({ preheader: e.target.value })}
          />
        </Field>
        <Field id="mass-email-headline" label="Headline" hint="The title in the email's coloured header. Leave it empty to use the subject.">
          <Input
            id="mass-email-headline"
            aria-describedby="mass-email-headline-hint"
            placeholder={state.subject || "Same as the subject"}
            value={state.headline}
            onChange={(e) => onChange({ headline: e.target.value })}
          />
        </Field>
        <Field
          id="mass-email-reply-to"
          label="Reply-To (optional)"
          hint={
            replyToBad ? (
              <span className="text-amber-700 dark:text-amber-300">That doesn&apos;t look like an email address.</span>
            ) : (
              "Where replies go. Nobody reads no_reply@sfluv.org, so without one, replies are lost."
            )
          }
        >
          <Input
            id="mass-email-reply-to"
            aria-describedby="mass-email-reply-to-hint"
            type="email"
            inputMode="email"
            placeholder="name@sfluv.org"
            value={state.reply_to}
            onChange={(e) => onChange({ reply_to: e.target.value })}
          />
        </Field>
      </CardContent>
    </Card>
  )
}

function DetailRow({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid gap-1 sm:grid-cols-[8rem_minmax(0,1fr)] sm:gap-3">
      <dt className="text-sm text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-words text-sm">{children}</dd>
    </div>
  )
}

export function DetailsReadOnly({ email }: { email: MassEmail }) {
  const none = (text: string) => <span className="text-muted-foreground">{text}</span>
  return (
    <Card className="min-w-0">
      <SectionHeader icon={Mail} title="Details" />
      <CardContent>
        <dl className="space-y-3">
          <DetailRow label="Subject">{email.subject || none("No subject")}</DetailRow>
          <DetailRow label="Preheader">{email.preheader || none("None")}</DetailRow>
          <DetailRow label="Headline">{email.headline || none("Same as the subject")}</DetailRow>
          <DetailRow label="From">{fromLine(email)}</DetailRow>
          <DetailRow label="Reply-To">{email.reply_to || none("None: replies aren't read")}</DetailRow>
        </dl>
      </CardContent>
    </Card>
  )
}

// ── Recipients ───────────────────────────────────────────────────────────────

function groupName(groups: EmailGroup[] | undefined, id: number) {
  return groups?.find((g) => g.id === id)?.name ?? `Group ${id} (deleted)`
}

function GroupPicker({
  id,
  label,
  hint,
  groups,
  value,
  hidden,
  onChange,
}: {
  id: string
  label: string
  hint: string
  groups: EmailGroup[]
  value: number[]
  /** Groups picked in the other list, which can't be picked here too. */
  hidden: number[]
  onChange: (next: number[]) => void
}) {
  const choices = groups.filter((g) => !hidden.includes(g.id))
  return (
    <div className="space-y-2" role="group" aria-labelledby={`${id}-label`}>
      <p id={`${id}-label`} className="text-sm font-medium">
        {label}
      </p>
      <div className="flex flex-wrap items-center gap-2">
        {value.map((groupId) => {
          const name = groupName(groups, groupId)
          const count = groups.find((g) => g.id === groupId)?.mailable_count
          return (
            <span key={groupId} className={cn(badgeVariants({ variant: "secondary" }), "gap-1.5 py-1 pl-2.5 pr-1 font-medium")}>
              {name}
              {count !== undefined && <span className="font-normal tabular-nums text-muted-foreground">{count.toLocaleString()}</span>}
              <button
                type="button"
                aria-label={`Remove ${name}`}
                className="rounded-full p-0.5 text-muted-foreground hover:bg-muted hover:text-foreground"
                onClick={() => onChange(value.filter((v) => v !== groupId))}
              >
                <X className="h-3 w-3" />
              </button>
            </span>
          )
        })}
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="outline" size="sm" className="h-8" disabled={choices.length === 0}>
              <Plus className="mr-1 h-3.5 w-3.5" /> Add group
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="max-h-80 w-72 overflow-y-auto">
            <DropdownMenuLabel className="flex justify-between gap-2 text-xs font-medium text-muted-foreground">
              <span>Group</span>
              <span>Receive mass email</span>
            </DropdownMenuLabel>
            {choices.map((group) => (
              <DropdownMenuCheckboxItem
                key={group.id}
                checked={value.includes(group.id)}
                // Stays open, so several groups can be picked in one go.
                onSelect={(e) => e.preventDefault()}
                onCheckedChange={(checked) =>
                  onChange(checked ? [...value, group.id] : value.filter((v) => v !== group.id))
                }
              >
                <span className="min-w-0 flex-1 truncate">{group.name}</span>
                <span className="ml-2 shrink-0 text-xs tabular-nums text-muted-foreground">{group.mailable_count.toLocaleString()}</span>
              </DropdownMenuCheckboxItem>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      <p className="text-xs text-muted-foreground">{hint}</p>
    </div>
  )
}

function AudienceBox({ audience, pending, error }: { audience?: MassEmailAudience; pending: boolean; error: unknown }) {
  return (
    <div className="rounded-lg border border-border/70 bg-muted/30 p-3" aria-live="polite">
      {audience ? (
        <AudienceSummary audience={audience} />
      ) : error ? (
        <p className="text-sm text-red-600">Couldn&apos;t count the recipients: {crmErrorMessage(error)}</p>
      ) : pending ? (
        <p className="flex items-center gap-2 text-sm text-muted-foreground">
          <Loader2 className="h-4 w-4 animate-spin" /> Counting recipients…
        </p>
      ) : null}
    </div>
  )
}

export function RecipientsCard({ state, onChange }: { state: EditorState; onChange: (patch: Partial<EditorState>) => void }) {
  const groups = useEmailGroups()
  const list = groups.data?.groups ?? []

  return (
    <Card className="min-w-0">
      <SectionHeader
        icon={Users}
        title="Recipients"
        info="Everyone in the groups you pick, once each. People who declined email or unsubscribed are skipped."
      />
      <CardContent className="space-y-4">
        {groups.isError ? (
          <ErrorNote>Couldn&apos;t load the email groups: {crmErrorMessage(groups.error)}</ErrorNote>
        ) : groups.isPending ? (
          <div className="space-y-3">
            <Skeleton className="h-8 w-48" />
            <Skeleton className="h-8 w-40" />
          </div>
        ) : list.length === 0 ? (
          <p className="text-sm text-muted-foreground">There are no email groups yet. Make one to send to it.</p>
        ) : (
          <>
            <GroupPicker
              id="mass-email-groups"
              label="Send to"
              hint="Someone in more than one group gets it once."
              groups={list}
              value={state.group_ids}
              hidden={state.exclude_group_ids}
              onChange={(group_ids) => onChange({ group_ids })}
            />
            <GroupPicker
              id="mass-email-exclude"
              label="Leave out"
              hint="Anyone in these groups is left out, even if a group above includes them."
              groups={list}
              value={state.exclude_group_ids}
              hidden={state.group_ids}
              onChange={(exclude_group_ids) => onChange({ exclude_group_ids })}
            />
            <WithAudience groupIds={state.group_ids} excludeIds={state.exclude_group_ids}>
              {(audience) =>
                audience ? (
                  <AudienceBox audience={audience.data} pending={audience.isPending} error={audience.isError ? audience.error : null} />
                ) : (
                  <p className="text-sm text-muted-foreground">Pick a group to see who will receive it.</p>
                )
              }
            </WithAudience>
          </>
        )}
      </CardContent>
    </Card>
  )
}

/**
 * Who it goes to, for an email that can't be changed. Before it goes out the
 * counts are live; afterwards they're what the groups held when it went.
 */
export function RecipientsReadOnly({ email, live }: { email: MassEmail; live: boolean }) {
  const groups = useEmailGroups().data?.groups
  const badges = (ids: number[]) =>
    ids.length === 0 ? (
      <span className="text-sm text-muted-foreground">None</span>
    ) : (
      <span className="flex flex-wrap gap-1.5">
        {ids.map((id) => (
          <Badge key={id} variant="secondary">
            {groupName(groups, id)}
          </Badge>
        ))}
      </span>
    )

  return (
    <Card className="min-w-0">
      <SectionHeader icon={Users} title="Recipients" />
      <CardContent className="space-y-4">
        <dl className="space-y-3">
          <DetailRow label="Sent to">{badges(email.group_ids ?? [])}</DetailRow>
          <DetailRow label="Left out">{badges(email.exclude_group_ids ?? [])}</DetailRow>
        </dl>
        {live ? (
          <WithAudience groupIds={email.group_ids ?? []} excludeIds={email.exclude_group_ids ?? []}>
            {(audience) =>
              audience ? <AudienceBox audience={audience.data} pending={audience.isPending} error={audience.isError ? audience.error : null} /> : null
            }
          </WithAudience>
        ) : (
          <p className="text-sm text-muted-foreground">
            {email.counts.recipients.toLocaleString()} {email.counts.recipients === 1 ? "address was" : "addresses were"} in these groups
            when it went out.
          </p>
        )}
      </CardContent>
    </Card>
  )
}

// ── Preview ──────────────────────────────────────────────────────────────────

export function PreviewCard({
  html,
  pending,
  updating,
  error,
  subject,
  preheader,
  from,
  description,
}: {
  html?: string
  pending: boolean
  updating: boolean
  error: unknown
  subject: string
  preheader: string
  from: string
  description: string
}) {
  const [device, setDevice] = useState<"desktop" | "mobile">("desktop")
  const fromName = from.replace(/\s*<.*>$/, "")

  return (
    <Card className="min-w-0">
      <SectionHeader
        icon={Eye}
        title="Preview"
        info={description}
        action={
          <Tabs value={device} onValueChange={(v) => setDevice(v as "desktop" | "mobile")}>
            <TabsList aria-label="Preview width">
              <TabsTrigger value="desktop" className="gap-1.5">
                <Monitor className="h-4 w-4" aria-hidden /> Desktop
              </TabsTrigger>
              <TabsTrigger value="mobile" className="gap-1.5">
                <Smartphone className="h-4 w-4" aria-hidden /> Mobile
              </TabsTrigger>
            </TabsList>
          </Tabs>
        }
      />
      <CardContent className="space-y-3">
        <div className="rounded-lg border border-border/70 px-3 py-2 text-sm" aria-label="How it shows in an inbox">
          <div className="flex items-baseline justify-between gap-2">
            <span className="truncate font-semibold">{fromName}</span>
            <span className="shrink-0 text-xs text-muted-foreground">In the inbox</span>
          </div>
          <p className="truncate">
            <span className="font-medium">{subject || "(no subject)"}</span>
            {preheader ? <span className="text-muted-foreground"> · {preheader}</span> : null}
          </p>
        </div>

        {error ? <ErrorNote>Couldn&apos;t draw the preview: {crmErrorMessage(error)}</ErrorNote> : null}

        <div className="flex justify-center overflow-hidden rounded-lg border border-border/70 bg-muted/40 p-2">
          {html !== undefined ? (
            <EmailFrame
              html={html}
              title="Email preview"
              className={cn(
                // Short enough that the whole card fits beside the form while it stays in view.
                "h-[calc(100vh-22rem)] max-h-[900px] min-h-[380px] rounded-md transition-[width] duration-200",
                device === "mobile" ? "w-[375px] max-w-full" : "w-full",
              )}
            />
          ) : pending ? (
            <Skeleton className="h-[480px] w-full" />
          ) : (
            <p className="py-24 text-sm text-muted-foreground">Nothing to show yet.</p>
          )}
        </div>
        <p className="flex items-center gap-1.5 text-xs text-muted-foreground" aria-live="polite">
          {updating ? (
            <>
              <Loader2 className="h-3 w-3 animate-spin" /> Updating…
            </>
          ) : (
            "Merge fields show your own details here; everyone gets their own when it's sent."
          )}
        </p>
      </CardContent>
    </Card>
  )
}
