"use client"

import type { ReactNode } from "react"
import { AlertTriangle, Loader2, Lock, type LucideIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Skeleton } from "@/components/ui/skeleton"
import { useCrmCan } from "@/components/crm/crm-shell"
import { crmErrorMessage } from "@/components/crm/parts"
import { toast } from "@/hooks/use-toast"
import { cn } from "@/lib/utils"

/**
 * Small pieces the settings sections share: who may edit, the read-only note,
 * loading and error states, a confirm dialog, and list reordering.
 */

/** Pipelines, fields and tags are shared vocabulary: only settings access changes them. */
export function useSettingsEditable() {
  return useCrmCan().settings
}

export function ReadOnlyNote() {
  return (
    <p className="flex items-center gap-2 text-sm text-muted-foreground">
      <Lock className="h-3.5 w-3.5 shrink-0" />
      Only people with CRM settings access can change these.
    </p>
  )
}

/**
 * The site's inline notice block: red for something that failed, amber for
 * something to know before going on.
 */
export function SettingsAlert({
  tone = "error",
  role,
  className,
  children,
}: {
  tone?: "error" | "warning"
  role?: string
  className?: string
  children: ReactNode
}) {
  return (
    <div
      role={role}
      className={cn(
        "flex items-start gap-2 rounded-lg p-3 text-sm",
        tone === "error"
          ? "bg-red-50 text-red-600 dark:bg-red-900/20"
          : "bg-amber-50 text-amber-800 dark:bg-amber-900/20 dark:text-amber-200",
        className,
      )}
    >
      <AlertTriangle className="mt-0.5 h-4 w-4 flex-shrink-0" />
      <div className="min-w-0 flex-1">{children}</div>
    </div>
  )
}

/**
 * A section's empty state. The same content as CrmEmpty, drawn as a plain
 * dashed block rather than a Card, because every section already sits inside
 * the settings page's card.
 */
export function SettingsEmpty({
  icon: Icon,
  title,
  body,
  action,
}: {
  icon: LucideIcon
  title: string
  body?: ReactNode
  action?: ReactNode
}) {
  return (
    <div className="flex flex-col items-center rounded-lg border border-dashed px-6 py-10 text-center">
      <span className="flex h-12 w-12 items-center justify-center rounded-full bg-header">
        <Icon className="h-6 w-6 text-muted-foreground" aria-hidden />
      </span>
      <p className="mt-4 text-lg font-semibold">{title}</p>
      {body ? <div className="mx-auto mt-1 max-w-md text-sm text-muted-foreground">{body}</div> : null}
      {action ? <div className="mt-6 flex justify-center">{action}</div> : null}
    </div>
  )
}

export function SettingsLoading({ rows = 3 }: { rows?: number }) {
  return (
    <div className="space-y-3" aria-busy="true" aria-label="Loading">
      {Array.from({ length: rows }, (_, i) => (
        <Skeleton key={i} className="h-20 w-full rounded-lg" />
      ))}
    </div>
  )
}

export function SettingsError({ error, onRetry }: { error: unknown; onRetry: () => void }) {
  return (
    <div className="space-y-3">
      <SettingsAlert>
        <p className="font-medium">This couldn&apos;t load</p>
        <p>{crmErrorMessage(error)}</p>
      </SettingsAlert>
      <Button variant="outline" size="sm" onClick={onRetry}>
        Try again
      </Button>
    </div>
  )
}

/** Inline list of problems that block a save. */
export function ValidationList({ problems }: { problems: string[] }) {
  if (problems.length === 0) return null
  return (
    <SettingsAlert role="alert">
      <ul className="space-y-1">
        {problems.map((p) => (
          <li key={p}>{p}</li>
        ))}
      </ul>
    </SettingsAlert>
  )
}

export function toastFailure(title: string, error: unknown) {
  toast({ title, description: crmErrorMessage(error), variant: "destructive" })
}

export function ConfirmDialog({
  open,
  onOpenChange,
  title,
  body,
  confirmLabel,
  pending,
  onConfirm,
  children,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: string
  body: ReactNode
  confirmLabel: string
  pending?: boolean
  onConfirm: () => void
  children?: ReactNode
}) {
  return (
    <Dialog open={open} onOpenChange={(next) => !pending && onOpenChange(next)}>
      <DialogContent className="max-w-[calc(100vw-2rem)] sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription asChild>
            <div className="space-y-2">{body}</div>
          </DialogDescription>
        </DialogHeader>
        {children}
        <DialogFooter className="gap-2 sm:gap-2">
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={pending}>
            Cancel
          </Button>
          <Button variant="destructive" onClick={onConfirm} disabled={pending}>
            {pending ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : null}
            {confirmLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** A copy of `list` with the item at `from` moved to `to`. */
export function moveItem<T>(list: T[], from: number, to: number): T[] {
  if (from === to || from < 0 || to < 0 || from >= list.length || to >= list.length) return list
  const next = list.slice()
  const [item] = next.splice(from, 1)
  next.splice(to, 0, item)
  return next
}

let localKey = 0
/** A stable React key for rows that don't have a server id yet. */
export function newLocalKey() {
  localKey += 1
  return `new-${localKey}`
}
