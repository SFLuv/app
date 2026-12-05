"use client"

import { useMemo } from "react"
import Link from "next/link"
import { useRouter } from "next/navigation"
import { CalendarClock, ChevronRight, FilePen, Loader2, Mails, Plus, RotateCw, Send, Users } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { InfoTip } from "@/components/ui/info-tip"
import { Skeleton } from "@/components/ui/skeleton"
import { useToast } from "@/hooks/use-toast"
import { CrmEmpty, CrmNoAccess, useCrmCan } from "@/components/crm/crm-shell"
import { crmErrorMessage } from "@/components/crm/parts"
import {
  countsLine,
  DEFAULT_BLOCKS,
  ErrorNote,
  MassEmailStatusBadge,
  MassEmailThumbnail,
  whenLine,
} from "@/components/crm/mass-email-shared"
import { useCrmWrite } from "@/lib/crm/api"
import { CrmError } from "@/lib/crm/client"
import { useMassEmails, type MassEmailSummary } from "@/lib/crm/email"
import { cn } from "@/lib/utils"

/**
 * Every mass email, in three piles: what's about to go out, drafts, and what
 * has gone. Each shows a small picture of the email so they're told apart at
 * a glance. People without mass email permission see the list but can't open
 * or start one.
 */
export function MassEmailList() {
  const can = useCrmCan()
  const router = useRouter()
  const { toast } = useToast()
  const list = useMassEmails()
  const create = useCrmWrite((crm) => crm.post<{ id: number }>("/crm/mass-emails", { blocks: DEFAULT_BLOCKS }))

  const piles = useMemo(() => {
    const emails = list.data?.emails ?? []
    const time = (iso?: string) => (iso ? new Date(iso).getTime() : 0)
    return {
      // Sending first, then the soonest to go.
      upcoming: emails
        .filter((e) => e.status === "scheduled" || e.status === "sending")
        .sort((a, b) => (a.status === b.status ? time(a.scheduled_at) - time(b.scheduled_at) : a.status === "sending" ? -1 : 1)),
      drafts: emails.filter((e) => e.status === "draft").sort((a, b) => time(b.updated_at) - time(a.updated_at)),
      done: emails
        .filter((e) => e.status === "sent" || e.status === "failed" || e.status === "cancelled")
        .sort((a, b) => time(b.finished_at ?? b.updated_at) - time(a.finished_at ?? a.updated_at)),
    }
  }, [list.data])

  const newEmail = async () => {
    try {
      const res = await create.mutateAsync(undefined)
      router.push(`/crm/mass-emails/${res.id}`)
    } catch (err) {
      toast({ title: "Couldn't start an email", description: crmErrorMessage(err), variant: "destructive" })
    }
  }

  const newButton = can.mass_email ? (
    <Button disabled={create.isPending} onClick={() => void newEmail()}>
      {create.isPending ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Plus className="mr-2 h-4 w-4" />}
      New mass email
    </Button>
  ) : null

  if (list.isError && list.error instanceof CrmError && list.error.status === 403) return <CrmNoAccess what="mass email" />

  const empty = list.data && list.data.emails.length === 0

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="max-w-2xl text-sm text-muted-foreground">
          Branded email to your email groups, from SFLuv &lt;no_reply@sfluv.org&gt;. People who declined email or unsubscribed
          are skipped.
          {!can.mass_email && " You can see what's been sent; writing and sending need mass email permission."}
        </p>
        {!empty && newButton}
      </div>

      {list.isError && !list.data ? (
        <CrmEmpty
          icon={Mails}
          title="Mass email couldn't load"
          body={crmErrorMessage(list.error)}
          action={
            <Button variant="outline" onClick={() => void list.refetch()}>
              <RotateCw className="mr-2 h-4 w-4" /> Try again
            </Button>
          }
        />
      ) : list.isPending ? (
        <Card>
          <CardContent className="space-y-4 p-card">
            {Array.from({ length: 4 }).map((_, i) => (
              <div key={i} className="flex gap-4">
                <Skeleton className="h-24 w-[120px] shrink-0" />
                <div className="flex-1 space-y-2 py-1">
                  <Skeleton className="h-5 w-2/3" />
                  <Skeleton className="h-4 w-1/3" />
                  <Skeleton className="h-4 w-1/4" />
                </div>
              </div>
            ))}
          </CardContent>
        </Card>
      ) : empty ? (
        <CrmEmpty
          icon={Mails}
          title="No mass email yet"
          body={
            can.mass_email
              ? "Write a branded email to one or more email groups, send yourself a test, then schedule it."
              : "Nothing has been written or sent yet."
          }
          action={newButton ?? undefined}
        />
      ) : (
        <>
          {list.isError && <ErrorNote>Couldn&apos;t refresh the list: {crmErrorMessage(list.error)}</ErrorNote>}
          <Pile
            icon={CalendarClock}
            title="Scheduled"
            description="These go out on their own at the time shown. Open one to change it or unschedule it."
            emails={piles.upcoming}
            linked
          />
          <Pile icon={FilePen} title="Drafts" description="Nothing goes out until it's scheduled." emails={piles.drafts} linked />
          <Pile icon={Send} title="Sent" description="Open one for its delivery report." emails={piles.done} linked />
        </>
      )}
    </div>
  )
}

function Pile({
  icon: Icon,
  title,
  description,
  emails,
  linked,
}: {
  icon: typeof Send
  title: string
  description: string
  emails: MassEmailSummary[]
  linked: boolean
}) {
  if (emails.length === 0) return null
  return (
    <Card>
      <CardHeader>
        <CardTitle role="heading" aria-level={2} className="flex items-center gap-2">
          <Icon className="h-5 w-5 shrink-0" aria-hidden />
          {title}
          <span className="text-sm font-normal text-muted-foreground">{emails.length}</span>
          <InfoTip>{description}</InfoTip>
        </CardTitle>
      </CardHeader>
      <CardContent>
        <ul className="-my-2 divide-y divide-border/70">
          {emails.map((email) => (
            <li key={email.id} className="py-2">
              <Row email={email} linked={linked} />
            </li>
          ))}
        </ul>
      </CardContent>
    </Card>
  )
}

function Row({ email, linked }: { email: MassEmailSummary; linked: boolean }) {
  const finished = email.status === "sent" || email.status === "failed" || email.status === "cancelled"
  const subject = email.subject || "No subject yet"
  // The whole row opens the email through the subject's link, stretched over
  // it; a frame can't sit inside a link itself.
  return (
    <div
      className={cn(
        "relative -mx-2 flex items-start gap-4 rounded-lg p-2",
        linked && "transition-colors focus-within:ring-2 focus-within:ring-ring hover:bg-muted/40",
      )}
    >
      <MassEmailThumbnail id={email.id} version={email.updated_at} />
      <div className="min-w-0 flex-1 space-y-1 py-0.5">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          {linked ? (
            <Link
              href={`/crm/mass-emails/${email.id}`}
              className={cn(
                "min-w-0 truncate font-medium after:absolute after:inset-0 after:rounded-lg focus-visible:outline-none",
                !email.subject && "text-muted-foreground",
              )}
            >
              {subject}
            </Link>
          ) : (
            <span className={cn("min-w-0 truncate font-medium", !email.subject && "text-muted-foreground")}>{subject}</span>
          )}
          <MassEmailStatusBadge status={email.status} />
        </div>
        <p className="text-sm text-muted-foreground">{whenLine(email)}</p>
        <p className="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
          <Users className="h-3.5 w-3.5 shrink-0" aria-hidden />
          <span className="truncate">
            {email.groups.length > 0 ? email.groups.map((g) => g.name).join(", ") : "No groups picked yet"}
          </span>
        </p>
        {finished && (
          <p className={cn("text-xs text-muted-foreground", email.counts.failed > 0 && "text-red-600 dark:text-red-400")}>
            {countsLine(email.counts)}
          </p>
        )}
      </div>
      {linked && <ChevronRight className="h-4 w-4 shrink-0 self-center text-muted-foreground" aria-hidden />}
    </div>
  )
}
