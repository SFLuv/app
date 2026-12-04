"use client"

import { useEffect, useMemo, useRef, useState, type FormEvent, type ReactNode } from "react"
import { usePathname, useRouter, useSearchParams } from "next/navigation"
import {
  AlertTriangle,
  Archive,
  FileText,
  Flag,
  FlaskConical,
  Inbox as InboxIcon,
  Keyboard,
  Loader2,
  Lock,
  Mail,
  MailOpen,
  Mails,
  PenSquare,
  Plus,
  RotateCw,
  Search,
  Send,
  ShieldAlert,
  ShieldCheck,
  SlidersHorizontal,
  Star,
  Tag,
  Trash2,
  Undo2,
  X,
  type LucideIcon,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import { Card } from "@/components/ui/card"
import { Checkbox } from "@/components/ui/checkbox"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuLabel,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { CrmEmpty, CrmNoAccess, useCrmCan } from "@/components/crm/crm-shell"
import {
  MailSetupProblem,
  decodeMimeWords,
  isShortcutEvent,
  mailDate,
  mailDateLong,
  useConnectGmail,
  useMailCallbackNotice,
  useMailModify,
  useMailModifyMany,
  type MailAction,
  type MailTarget,
} from "@/components/crm/inbox-shared"
import { MailThreadPane, SuggestionChip, useLinkThread } from "@/components/crm/inbox-thread"
import { mailThreadPageHref } from "@/components/crm/mail-thread-page"
import { ComposeMailDialog, type ComposeDraft } from "@/components/crm/mail-compose"
import { RecordLink, crmErrorMessage } from "@/components/crm/parts"
import { useCrmClient } from "@/lib/crm/client"
import {
  useCrmMailAccounts,
  useCrmMailOverview,
  useCrmMailThreads,
  type CrmMailAccount,
  type CrmMailAccountOverview,
  type CrmMailFilter,
  type CrmMailFolder,
  type CrmMailLabel,
  type CrmMailListItem,
  type CrmMailThreadsPage,
} from "@/lib/crm/mail"
import { cn } from "@/lib/utils"

/**
 * The CRM inbox: every Gmail account the person connected, read live. All of
 * them together by default, or one at a time from the inbox picker. Nothing
 * here is stored; a thread is saved in the CRM only when it's linked to a
 * record.
 */

type CountKey = "inbox_unread" | "spam_unread" | "drafts"

const FOLDERS: { id: CrmMailFolder; label: string; icon: LucideIcon; empty: string; count?: CountKey }[] = [
  { id: "inbox", label: "Inbox", icon: InboxIcon, empty: "Nothing in your inbox.", count: "inbox_unread" },
  { id: "starred", label: "Starred", icon: Star, empty: "No starred threads." },
  { id: "important", label: "Important", icon: Flag, empty: "Nothing marked important." },
  { id: "sent", label: "Sent", icon: Send, empty: "Nothing sent yet." },
  { id: "drafts", label: "Drafts", icon: FileText, empty: "No drafts.", count: "drafts" },
  { id: "spam", label: "Spam", icon: ShieldAlert, empty: "No spam. Gmail deletes spam after 30 days.", count: "spam_unread" },
  { id: "trash", label: "Trash", icon: Trash2, empty: "The trash is empty. Gmail deletes what's here after 30 days." },
  { id: "all", label: "All mail", icon: Mails, empty: "No mail." },
]

const FILTERS: { id: CrmMailFilter | ""; label: string }[] = [
  { id: "", label: "Everything" },
  { id: "unread", label: "Unread" },
  { id: "starred", label: "Starred" },
  { id: "attachments", label: "Attachments" },
  { id: "linked", label: "Linked" },
  { id: "unlinked", label: "Not linked" },
  { id: "suggested", label: "Contact to link" },
]

/** Each account's dot, so the combined inbox says whose mail is whose at a glance. */
const ACCOUNT_DOTS = ["bg-sky-500", "bg-emerald-500", "bg-violet-500", "bg-amber-500", "bg-rose-500", "bg-teal-500", "bg-fuchsia-500", "bg-lime-500"]

export function CrmInbox() {
  const can = useCrmCan()
  const { warp } = useCrmClient()
  if (!can.mail) {
    if (warp) {
      return (
        <CrmEmpty
          icon={Lock}
          title="The inbox is off while you view the CRM as someone"
          body={`${warp.targetName}'s Gmail stays private: reading and sending their mail isn't available during a warp.`}
        />
      )
    }
    return <CrmNoAccess what="the inbox" />
  }
  return <Inbox />
}

function Inbox() {
  useMailCallbackNotice()
  const accounts = useCrmMailAccounts()
  const { connect, pending } = useConnectGmail()

  if (accounts.isPending) return <ListSkeleton rows={6} />

  if (accounts.isError) {
    return <ErrorBox title="Your Gmail accounts couldn't load" error={accounts.error} onRetry={() => void accounts.refetch()} />
  }

  const data = accounts.data
  const list = data.accounts ?? []
  if (list.length === 0) {
    return (
      <div className="space-y-3">
        {data.mock_url && <MockBanner url={data.mock_url} />}
        <CrmEmpty
          icon={Mail}
          title="Connect Gmail to use the inbox"
          body={
            <div className="space-y-2">
              <p>
                Connect your {data.domain || "sfluv.org"} Gmail account to read and send mail here. You can connect more than one, and each
                stays yours: nobody else can open it.
              </p>
              <p>
                Your mail is read live from Gmail and isn&apos;t copied into the CRM. Only a thread you link to a record is saved, and anyone who
                can see that record can read it.
              </p>
            </div>
          }
          action={
            data.configured ? (
              <Button onClick={() => void connect()} disabled={pending}>
                {pending ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <Mail className="mr-1.5 h-4 w-4" />}
                Connect Gmail
              </Button>
            ) : (
              <div className="max-w-md">
                <MailSetupProblem problem={data.setup_problem} />
              </div>
            )
          }
        />
      </div>
    )
  }

  return <Mailbox accounts={list} mockUrl={data.mock_url} />
}

/** On a local stack, says the mailboxes are the mock's and links to its controls. */
function MockBanner({ url }: { url: string }) {
  return (
    <div className="flex flex-wrap items-center gap-2 rounded-lg border border-violet-500/30 bg-violet-500/10 p-3 text-sm" role="note">
      <FlaskConical className="h-4 w-4 shrink-0 text-violet-600 dark:text-violet-400" />
      <span className="min-w-0 flex-1">
        <span className="font-medium text-foreground">Mock Gmail.</span>{" "}
        <span className="text-muted-foreground">These mailboxes are local test data; nothing reaches Google.</span>
      </span>
      <a href={url} target="_blank" rel="noreferrer noopener" className="font-medium text-primary hover:underline">
        Open its controls
      </a>
    </div>
  )
}

/** The open thread as it travels in the address: "<account id>:<gmail thread id>". */
function parseOpen(value: string | null) {
  if (!value) return null
  const cut = value.indexOf(":")
  const accountId = Number(value.slice(0, cut))
  const threadId = value.slice(cut + 1)
  if (cut <= 0 || !Number.isFinite(accountId) || accountId <= 0 || !threadId) return null
  return { accountId, threadId }
}

const threadKey = (item: { account_id: number; thread_id: string }) => `${item.account_id}:${item.thread_id}`

function parseFolder(value: string | null): CrmMailFolder {
  if (value?.startsWith("label:") && value.length > 6) return value as CrmMailFolder
  return FOLDERS.find((f) => f.id === value)?.id ?? "inbox"
}

function Mailbox({ accounts, mockUrl }: { accounts: CrmMailAccount[]; mockUrl?: string }) {
  const router = useRouter()
  const pathname = usePathname()
  const params = useSearchParams()

  const folder = parseFolder(params.get("folder"))
  const labelName = folder.startsWith("label:") ? folder.slice(6) : ""
  const folderInfo = FOLDERS.find((f) => f.id === folder)
  const folderLabel = folderInfo?.label ?? labelName
  const multiple = accounts.length > 1
  const accountParam = params.get("account")
  const account: number | "all" = multiple && accountParam && accounts.some((a) => String(a.id) === accountParam) ? Number(accountParam) : "all"
  const q = params.get("q") ?? ""
  const filter = FILTERS.find((f) => f.id && f.id === params.get("filter"))?.id ?? ""
  const open = parseOpen(params.get("thread"))

  const [search, setSearch] = useState(q)
  useEffect(() => setSearch(q), [q])
  const [compose, setCompose] = useState<ComposeDraft | null>(null)
  const [shortcuts, setShortcuts] = useState(false)
  const searchRef = useRef<HTMLInputElement>(null)

  const go = (patch: Record<string, string | null>, mode: "push" | "replace" = "replace") => {
    const next = new URLSearchParams(params.toString())
    for (const [k, v] of Object.entries(patch)) {
      if (v) next.set(k, v)
      else next.delete(k)
    }
    const text = next.toString()
    const url = text ? `${pathname}?${text}` : pathname
    if (mode === "push") router.push(url, { scroll: false })
    else router.replace(url, { scroll: false })
  }

  const overview = useCrmMailOverview()
  const threads = useCrmMailThreads({ folder, account, q, filter })
  const modify = useMailModify()
  const modifyMany = useMailModifyMany()
  const linker = useLinkThread()

  const dots = useMemo(() => new Map(accounts.map((a, i) => [a.id, ACCOUNT_DOTS[i % ACCOUNT_DOTS.length]])), [accounts])
  const byAccount = useMemo(() => new Map((overview.data?.accounts ?? []).map((o) => [o.account_id, o])), [overview.data])
  const inView = (o: CrmMailAccountOverview) => account === "all" || o.account_id === account
  const count = (k: CountKey) => (overview.data?.accounts ?? []).filter(inView).reduce((sum, o) => sum + (o[k] || 0), 0)

  /** Labels by name: one account's, or every account's merged. */
  const labels = useMemo(() => {
    const seen = new Map<string, CrmMailLabel>()
    for (const o of overview.data?.accounts ?? []) {
      if (account !== "all" && o.account_id !== account) continue
      for (const l of o.labels ?? []) if (!seen.has(l.name.toLowerCase())) seen.set(l.name.toLowerCase(), l)
    }
    return Array.from(seen.values()).sort((a, b) => a.name.localeCompare(b.name))
  }, [overview.data, account])
  /** A label's id in each account, by name. */
  const labelIds = (name: string) => {
    const out = new Map<number, string>()
    for (const o of overview.data?.accounts ?? []) {
      const l = (o.labels ?? []).find((x) => x.name.toLowerCase() === name.toLowerCase())
      if (l) out.set(o.account_id, l.id)
    }
    return out
  }
  const labelsOf = (item: CrmMailListItem) => {
    const own = byAccount.get(item.account_id)?.labels ?? []
    return own.filter((l) => (item.labels ?? []).includes(l.id))
  }

  const pages = threads.data?.pages
  const items = useMemo(() => {
    const seen = new Set<string>()
    const out: CrmMailListItem[] = []
    for (const page of pages ?? []) {
      for (const item of page.items ?? []) {
        const key = threadKey(item)
        if (seen.has(key)) continue
        seen.add(key)
        out.push(item)
      }
    }
    return out
  }, [pages])
  const problems = useMemo(() => {
    const byId = new Map<number, CrmMailThreadsPage["problems"][number]>()
    for (const page of pages ?? []) for (const p of page.problems ?? []) byId.set(p.account_id, p)
    return Array.from(byId.values())
  }, [pages])

  // ── Selection ──
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const view = `${folder}|${account}|${q}|${filter}`
  useEffect(() => setSelected(new Set()), [view])
  // Threads that left the list (archived elsewhere, say) drop out of the selection.
  useEffect(() => {
    setSelected((prev) => {
      if (prev.size === 0) return prev
      const shown = new Set(items.map(threadKey))
      const next = new Set(Array.from(prev).filter((k) => shown.has(k)))
      return next.size === prev.size ? prev : next
    })
  }, [items])
  const picked = items.filter((i) => selected.has(threadKey(i)))
  const toggle = (item: CrmMailListItem) =>
    setSelected((prev) => {
      const next = new Set(prev)
      const k = threadKey(item)
      if (next.has(k)) next.delete(k)
      else next.add(k)
      return next
    })
  const allPicked = items.length > 0 && picked.length === items.length

  const bulk = async (action: MailAction, labelByAccount?: Map<number, string>) => {
    const targets: MailTarget[] = picked.map((i) => ({ account_id: i.account_id, thread_id: i.thread_id }))
    if (targets.length === 0) return
    if (open && targets.some((t) => t.account_id === open.accountId && t.thread_id === open.threadId) && ["archive", "trash", "spam"].includes(action)) {
      go({ thread: null })
    }
    const ok = await modifyMany(targets, action, labelByAccount)
    if (ok && action !== "label" && action !== "unlabel") setSelected(new Set())
  }

  // Already open, clicking it again adds nothing to the back button's history.
  const openItem = (item: CrmMailListItem | undefined) => {
    if (!item || (open?.accountId === item.account_id && open.threadId === item.thread_id)) return
    go({ thread: threadKey(item) }, "push")
  }
  /** The thread on its own page; its back arrow returns here. */
  const openPage = (accountId: number, threadId: string) => router.push(mailThreadPageHref(accountId, threadId))

  // ── Shortcuts for the list; the open thread has its own ──
  const keys = useRef({ items, open, compose: () => setCompose({ account: account === "all" ? undefined : account }) })
  keys.current = { items, open, compose: () => setCompose({ account: account === "all" ? undefined : account }) }
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "?" && !e.metaKey && !e.ctrlKey && !document.querySelector("[role=dialog]")) {
        const t = e.target as HTMLElement | null
        if (t && (t.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(t.tagName))) return
        e.preventDefault()
        setShortcuts(true)
        return
      }
      if (!isShortcutEvent(e)) return
      const { items: list, open: current } = keys.current
      const index = current ? list.findIndex((i) => i.account_id === current.accountId && i.thread_id === current.threadId) : -1
      switch (e.key) {
        case "c":
          e.preventDefault()
          keys.current.compose()
          break
        case "/":
          e.preventDefault()
          searchRef.current?.focus()
          break
        case "j":
          e.preventDefault()
          openItem(list[Math.min(index + 1, list.length - 1)])
          break
        case "k":
          e.preventDefault()
          openItem(list[Math.max(index - 1, 0)])
          break
        case "u":
        case "Escape":
          if (current) {
            e.preventDefault()
            go({ thread: null })
          }
          break
        case "x":
          if (index >= 0) {
            e.preventDefault()
            toggle(list[index])
          }
          break
      }
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
    // go and toggle only read the address and state setters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [params])

  const openSelected = open ? items.find((i) => i.account_id === open.accountId && i.thread_id === open.threadId) : undefined
  const openAccount = open ? accounts.find((a) => a.id === open.accountId) : undefined

  const submitSearch = (e?: FormEvent) => {
    e?.preventDefault()
    go({ q: search.trim() || null, thread: null })
  }

  const pickAccount = (id: number | "all") => go({ account: id === "all" ? null : String(id), thread: null, folder: labelName ? null : params.get("folder") })
  const pickFolder = (id: CrmMailFolder) => {
    setSearch("")
    go({ folder: id === "inbox" ? null : id, thread: null, q: null })
  }

  const nav = { accounts, account, dots, byAccount, folder, labels, count, pickAccount, pickFolder }

  // The inbox fills the page: the toolbar, the folders and the list's own
  // header stay put and only the list scrolls. Until a thread is opened the
  // list has the width to itself; opening one narrows it and the thread takes
  // the rest, and closing the thread gives the width back.
  return (
    <div className="flex h-full min-h-0 flex-1 flex-col gap-3">
      {mockUrl && (
        <div className={cn("shrink-0", open && "hidden md:block")}>
          <MockBanner url={mockUrl} />
        </div>
      )}

      <div className={cn("flex shrink-0 flex-wrap items-center gap-2", open && "hidden md:flex")}>
        <Button onClick={() => setCompose({ account: account === "all" ? undefined : account })} title="Compose (c)">
          <PenSquare className="mr-1.5 h-4 w-4" /> Compose
        </Button>
        <form onSubmit={submitSearch} role="search" className="relative min-w-0 flex-1 basis-52">
          <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            ref={searchRef}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Search mail"
            aria-label="Search mail. Gmail search works here, like from: or has:attachment."
            title="Gmail search works here: from:, to:, subject:, has:attachment, newer_than:7d… (/)"
            className="pl-9 pr-16"
            enterKeyHint="search"
          />
          <div className="absolute right-1.5 top-1/2 flex -translate-y-1/2 items-center">
            {(search || q) && (
              <button
                type="button"
                aria-label="Clear the search"
                className="rounded-md p-1 text-muted-foreground hover:text-foreground"
                onClick={() => {
                  setSearch("")
                  if (q) go({ q: null, thread: null })
                }}
              >
                <X className="h-4 w-4" />
              </button>
            )}
            <AdvancedSearch
              onSearch={(query) => {
                setSearch(query)
                go({ q: query || null, thread: null })
              }}
            />
          </div>
        </form>
        <Button
          variant="outline"
          size="icon"
          onClick={() => {
            void threads.refetch()
            void overview.refetch()
          }}
          disabled={threads.isFetching}
          aria-label="Check for new mail"
          title="Check for new mail"
        >
          <RotateCw className={cn("h-4 w-4", threads.isFetching && "animate-spin")} />
        </Button>
        <Button variant="ghost" size="icon" className="hidden md:inline-flex" onClick={() => setShortcuts(true)} aria-label="Keyboard shortcuts" title="Keyboard shortcuts (?)">
          <Keyboard className="h-4 w-4" />
        </Button>
      </div>

      {problems.length > 0 && (
        <div className={cn("shrink-0", open && "hidden md:block")}>
          <ProblemsBanner problems={problems} accounts={accounts} onRetry={() => void threads.refetch()} />
        </div>
      )}

      <div className={cn("shrink-0 space-y-2 xl:hidden", open && "hidden md:block xl:hidden")}>
        <MailNavBar {...nav} />
      </div>

      <div className="flex min-h-0 flex-1 gap-4">
        <aside className="hidden w-[12.5rem] shrink-0 overflow-y-auto pb-2 xl:block 2xl:w-56">
          <div className="space-y-4">
            <MailNavRail {...nav} />
          </div>
        </aside>

        <section
          aria-label={`${folderLabel} threads`}
          className={cn("flex min-h-0 min-w-0 flex-col gap-2", open ? "hidden md:flex md:w-80 md:shrink-0 lg:w-96" : "flex-1")}
        >
          <div className="shrink-0 space-y-2">
            <FilterChips value={filter} onChange={(f) => go({ filter: f || null, thread: null })} />
            {q && (
              <p className="flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
                <span>
                  Searching {folder === "all" ? "all mail" : folderLabel} for &ldquo;{q}&rdquo;
                </span>
                {folder !== "all" && (
                  <button type="button" className="font-medium text-primary hover:underline" onClick={() => go({ folder: "all", thread: null })}>
                    Search all mail
                  </button>
                )}
              </p>
            )}
          </div>
          <Card className={cn("flex min-h-0 flex-1 flex-col overflow-hidden transition-opacity", threads.isPlaceholderData && "opacity-60")}>
            {items.length > 0 && (
              <BulkBar
                count={picked.length}
                total={items.length}
                all={allPicked}
                onAll={(on) => setSelected(on ? new Set(items.map(threadKey)) : new Set())}
                folder={folder}
                picked={picked}
                labels={labels}
                labelIds={labelIds}
                onAction={(action, map) => void bulk(action, map)}
              />
            )}
            <div className="min-h-0 flex-1 overflow-y-auto">
              {threads.isPending ? (
                <ListSkeleton rows={8} />
              ) : threads.isError ? (
                <div className="p-card">
                  <ErrorBox title="Your mail couldn't load" error={threads.error} onRetry={() => void threads.refetch()} />
                </div>
              ) : items.length === 0 ? (
                <div className="flex flex-col items-center px-6 py-12 text-center">
                  <Mail className="mb-3 h-6 w-6 text-muted-foreground" aria-hidden />
                  <p className="text-sm text-muted-foreground">
                    {threads.hasNextPage ? (
                      // A CRM filter can empty a page that older mail would fill.
                      <>Nothing in the newest mail matches.</>
                    ) : q ? (
                      <>Nothing matches &ldquo;{q}&rdquo;.</>
                    ) : filter ? (
                      <>Nothing here matches that filter.</>
                    ) : labelName ? (
                      <>Nothing has the label {labelName}.</>
                    ) : (
                      (folderInfo?.empty ?? "No mail.")
                    )}
                  </p>
                  {threads.hasNextPage && (
                    <Button className="mt-4" variant="outline" size="sm" onClick={() => void threads.fetchNextPage()} disabled={threads.isFetchingNextPage}>
                      {threads.isFetchingNextPage ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : null}
                      Look further back
                    </Button>
                  )}
                </div>
              ) : (
                <>
                  <ul>
                    {items.map((item) => (
                      <ThreadRow
                        key={threadKey(item)}
                        item={item}
                        folder={folder}
                        wide={!open}
                        showAccount={multiple && account === "all"}
                        dot={dots.get(item.account_id)}
                        labels={labelsOf(item)}
                        checked={selected.has(threadKey(item))}
                        onCheck={() => toggle(item)}
                        selected={open?.accountId === item.account_id && open.threadId === item.thread_id}
                        onOpen={() => openItem(item)}
                        onOpenPage={() => openPage(item.account_id, item.thread_id)}
                        onStar={() => void modify(item.account_id, item.thread_id, item.starred ? "unstar" : "star")}
                        linker={linker}
                      />
                    ))}
                  </ul>
                  {threads.hasNextPage && (
                    <div className="border-t p-3">
                      <Button variant="outline" className="w-full" onClick={() => void threads.fetchNextPage()} disabled={threads.isFetchingNextPage}>
                        {threads.isFetchingNextPage ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : null}
                        Load more
                      </Button>
                    </div>
                  )}
                </>
              )}
            </div>
          </Card>
        </section>

        {/* The thread appears only once one is chosen. */}
        {open && (
          <section aria-label="Thread" className="flex min-h-0 min-w-0 flex-1 flex-col">
            <MailThreadPane
              key={`${open.accountId}:${open.threadId}`}
              accountId={open.accountId}
              threadId={open.threadId}
              accountEmail={openAccount?.email}
              showAccount={multiple}
              listMessageCount={openSelected?.message_count}
              onClose={() => go({ thread: null })}
              onExpand={() => openPage(open.accountId, open.threadId)}
            />
          </section>
        )}
      </div>

      <ComposeMailDialog open={compose !== null} onOpenChange={(next) => !next && setCompose(null)} initial={compose ?? undefined} />
      <ShortcutsDialog open={shortcuts} onOpenChange={setShortcuts} />
    </div>
  )
}

// ── The inbox picker, folders and labels ─────────────────────────────────────

interface NavProps {
  accounts: CrmMailAccount[]
  account: number | "all"
  dots: Map<number, string>
  byAccount: Map<number, CrmMailAccountOverview>
  folder: CrmMailFolder
  labels: CrmMailLabel[]
  count: (k: CountKey) => number
  pickAccount: (id: number | "all") => void
  pickFolder: (id: CrmMailFolder) => void
}

function Count({ n, strong }: { n: number; strong?: boolean }) {
  if (!n) return null
  return <span className={cn("ml-auto shrink-0 text-xs tabular-nums", strong ? "font-semibold text-foreground" : "text-muted-foreground")}>{n > 999 ? "999+" : n}</span>
}

function splitEmail(email: string) {
  const at = email.indexOf("@")
  return at > 0 ? { local: email.slice(0, at), domain: email.slice(at) } : { local: email, domain: "" }
}

function LabelDot({ label }: { label: CrmMailLabel }) {
  return (
    <span
      className={cn("h-2.5 w-2.5 shrink-0 rounded-full border", !label.background_color && "border-muted-foreground/50")}
      style={label.background_color ? { backgroundColor: label.background_color, borderColor: label.background_color } : undefined}
      aria-hidden
    />
  )
}

function railItem(current: boolean) {
  return cn(
    "flex w-full min-w-0 items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-sm transition-colors",
    current ? "bg-primary/10 font-medium text-foreground" : "text-muted-foreground hover:bg-muted/70 hover:text-foreground",
  )
}

function AddAccountButton({ compact }: { compact?: boolean }) {
  const { connect, pending } = useConnectGmail()
  return (
    <button
      type="button"
      onClick={() => void connect()}
      disabled={pending}
      className={compact ? "inline-flex shrink-0 items-center gap-1 rounded-full border border-dashed px-3 py-1.5 text-sm text-muted-foreground hover:text-foreground disabled:opacity-60" : cn(railItem(false), "disabled:opacity-60")}
      title="Connect another Gmail account"
    >
      {pending ? <Loader2 className="h-4 w-4 shrink-0 animate-spin" /> : <Plus className="h-4 w-4 shrink-0" />}
      {compact ? "Add" : "Add an account"}
    </button>
  )
}

function MailNavRail({ accounts, account, dots, byAccount, folder, labels, count, pickAccount, pickFolder }: NavProps) {
  const multiple = accounts.length > 1
  const allUnread = accounts.reduce((sum, a) => sum + (byAccount.get(a.id)?.inbox_unread ?? 0), 0)
  return (
    <>
      <section aria-labelledby="mail-inboxes">
        <h3 id="mail-inboxes" className="mb-1 px-2.5 text-xs font-medium uppercase tracking-wide text-muted-foreground">
          Inboxes
        </h3>
        <ul className="space-y-0.5">
          {multiple && (
            <li>
              <button type="button" aria-current={account === "all" ? "true" : undefined} onClick={() => pickAccount("all")} className={railItem(account === "all")}>
                <Mails className="h-4 w-4 shrink-0" />
                <span className="truncate">All inboxes</span>
                <Count n={allUnread} strong />
              </button>
            </li>
          )}
          {accounts.map((a) => {
            const o = byAccount.get(a.id)
            const { local, domain } = splitEmail(a.email)
            const current = multiple ? account === a.id : true
            const broken = a.status === "needs_auth" || o?.code === "needs_auth"
            return (
              <li key={a.id}>
                <button
                  type="button"
                  aria-current={current ? "true" : undefined}
                  onClick={() => multiple && pickAccount(a.id)}
                  className={railItem(current)}
                  title={broken ? `${a.email} needs to be connected again` : a.email}
                >
                  <span className={cn("h-2.5 w-2.5 shrink-0 rounded-full", dots.get(a.id))} aria-hidden />
                  <span className="min-w-0 truncate">
                    {local}
                    <span className="text-muted-foreground">{domain}</span>
                  </span>
                  {broken ? <AlertTriangle className="ml-auto h-3.5 w-3.5 shrink-0 text-amber-600" aria-label="Needs reconnecting" /> : <Count n={o?.inbox_unread ?? 0} strong />}
                </button>
              </li>
            )
          })}
          <li>
            <AddAccountButton />
          </li>
        </ul>
      </section>

      <nav aria-labelledby="mail-folders">
        <h3 id="mail-folders" className="mb-1 px-2.5 text-xs font-medium uppercase tracking-wide text-muted-foreground">
          Folders
        </h3>
        <ul className="space-y-0.5">
          {FOLDERS.map((f) => {
            const Icon = f.icon
            const n = f.count ? count(f.count) : 0
            return (
              <li key={f.id}>
                <button type="button" aria-current={f.id === folder ? "page" : undefined} onClick={() => pickFolder(f.id)} className={railItem(f.id === folder)}>
                  <Icon className="h-4 w-4 shrink-0" />
                  <span className="truncate">{f.label}</span>
                  <Count n={n} strong={f.count === "inbox_unread"} />
                </button>
              </li>
            )
          })}
        </ul>
      </nav>

      {labels.length > 0 && (
        <nav aria-labelledby="mail-labels">
          <h3 id="mail-labels" className="mb-1 px-2.5 text-xs font-medium uppercase tracking-wide text-muted-foreground">
            Labels
          </h3>
          <ul className="space-y-0.5">
            {labels.map((l) => {
              const id = `label:${l.name}` as CrmMailFolder
              return (
                <li key={l.name}>
                  <button type="button" aria-current={id === folder ? "page" : undefined} onClick={() => pickFolder(id)} className={railItem(id === folder)}>
                    <LabelDot label={l} />
                    <span className="truncate">{l.name}</span>
                  </button>
                </li>
              )
            })}
          </ul>
        </nav>
      )}
    </>
  )
}

function chip(current: boolean) {
  return cn(
    "inline-flex shrink-0 items-center gap-1.5 rounded-full border px-3 py-1.5 text-sm transition-colors",
    current ? "border-primary/30 bg-primary/10 font-medium text-foreground" : "text-muted-foreground hover:bg-muted/70 hover:text-foreground",
  )
}

/** Below the widest screens the picker and folders are two scrolling rows. */
function MailNavBar({ accounts, account, dots, byAccount, folder, labels, count, pickAccount, pickFolder }: NavProps) {
  const multiple = accounts.length > 1
  const allUnread = accounts.reduce((sum, a) => sum + (byAccount.get(a.id)?.inbox_unread ?? 0), 0)
  return (
    <>
      <div role="group" aria-label="Inboxes" className="-mx-1 flex gap-1.5 overflow-x-auto px-1 pb-1">
        {multiple && (
          <button type="button" aria-pressed={account === "all"} onClick={() => pickAccount("all")} className={chip(account === "all")}>
            <Mails className="h-4 w-4" /> All inboxes
            {allUnread > 0 && <span className="text-xs font-semibold tabular-nums">{allUnread}</span>}
          </button>
        )}
        {accounts.map((a) => {
          const n = byAccount.get(a.id)?.inbox_unread ?? 0
          const current = multiple ? account === a.id : true
          return (
            <button key={a.id} type="button" aria-pressed={current} onClick={() => multiple && pickAccount(a.id)} className={chip(current)} title={a.email}>
              <span className={cn("h-2.5 w-2.5 rounded-full", dots.get(a.id))} aria-hidden />
              <span className="max-w-[14rem] truncate">{a.email}</span>
              {a.status === "needs_auth" ? <AlertTriangle className="h-3.5 w-3.5 text-amber-600" aria-label="Needs reconnecting" /> : n > 0 && <span className="text-xs font-semibold tabular-nums">{n}</span>}
            </button>
          )
        })}
        <AddAccountButton compact />
      </div>
      <nav aria-label="Folders" className="-mx-1 flex gap-1.5 overflow-x-auto px-1 pb-1">
        {FOLDERS.map((f) => {
          const Icon = f.icon
          const n = f.count ? count(f.count) : 0
          return (
            <button key={f.id} type="button" aria-current={f.id === folder ? "page" : undefined} onClick={() => pickFolder(f.id)} className={chip(f.id === folder)}>
              <Icon className="h-4 w-4" />
              {f.label}
              {n > 0 && <span className="text-xs tabular-nums">{n}</span>}
            </button>
          )
        })}
        {labels.map((l) => {
          const id = `label:${l.name}` as CrmMailFolder
          return (
            <button key={l.name} type="button" aria-current={id === folder ? "page" : undefined} onClick={() => pickFolder(id)} className={chip(id === folder)}>
              <LabelDot label={l} />
              {l.name}
            </button>
          )
        })}
      </nav>
    </>
  )
}

// ── Filters and search ───────────────────────────────────────────────────────

function FilterChips({ value, onChange }: { value: CrmMailFilter | ""; onChange: (f: CrmMailFilter | "") => void }) {
  return (
    <div role="group" aria-label="Filter the threads" className="-mx-1 flex gap-1 overflow-x-auto px-1 pb-0.5">
      {FILTERS.map((f) => (
        <button
          key={f.id || "all"}
          type="button"
          aria-pressed={value === f.id}
          onClick={() => onChange(f.id)}
          className={cn(
            "shrink-0 rounded-full border px-2.5 py-1 text-xs transition-colors",
            value === f.id ? "border-primary/30 bg-primary/10 font-medium text-foreground" : "text-muted-foreground hover:bg-muted/70 hover:text-foreground",
          )}
        >
          {f.label}
        </button>
      ))}
    </div>
  )
}

const WITHIN = [
  { id: "", label: "Any time" },
  { id: "1d", label: "The last day" },
  { id: "7d", label: "The last week" },
  { id: "1m", label: "The last month" },
  { id: "6m", label: "The last 6 months" },
  { id: "1y", label: "The last year" },
]

/** Gmail's search operators, quoted when they need it. */
function term(op: string, value: string) {
  const v = value.trim().replace(/"/g, "")
  if (!v) return ""
  return /\s/.test(v) ? `${op}:"${v}"` : `${op}:${v}`
}

/** Builds a Gmail search from plain fields, for people who don't know its operators. */
function AdvancedSearch({ onSearch }: { onSearch: (query: string) => void }) {
  const [open, setOpen] = useState(false)
  const [from, setFrom] = useState("")
  const [to, setTo] = useState("")
  const [subject, setSubject] = useState("")
  const [words, setWords] = useState("")
  const [without, setWithout] = useState("")
  const [within, setWithin] = useState("")
  const [attachment, setAttachment] = useState(false)

  const run = (e: FormEvent) => {
    e.preventDefault()
    e.stopPropagation()
    const parts = [
      term("from", from),
      term("to", to),
      subject.trim() ? `subject:(${subject.trim().replace(/[()]/g, "")})` : "",
      words.trim(),
      ...without
        .trim()
        .split(/\s+/)
        .filter(Boolean)
        .map((w) => `-${w.replace(/^-+/, "")}`),
      within ? `newer_than:${within}` : "",
      attachment ? "has:attachment" : "",
    ].filter(Boolean)
    onSearch(parts.join(" "))
    setOpen(false)
  }

  const clear = () => {
    setFrom("")
    setTo("")
    setSubject("")
    setWords("")
    setWithout("")
    setWithin("")
    setAttachment(false)
  }

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button type="button" aria-label="Search options" title="Search options" className="rounded-md p-1 text-muted-foreground hover:text-foreground">
          <SlidersHorizontal className="h-4 w-4" />
        </button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-[min(22rem,calc(100vw-2rem))]">
        <form onSubmit={run} className="space-y-3">
          <p className="text-sm font-medium text-foreground">Search mail</p>
          <div className="grid gap-2.5">
            <Field id="adv-from" label="From" value={from} onChange={setFrom} placeholder="name or address" />
            <Field id="adv-to" label="To" value={to} onChange={setTo} placeholder="name or address" />
            <Field id="adv-subject" label="Subject" value={subject} onChange={setSubject} />
            <Field id="adv-words" label="Has the words" value={words} onChange={setWords} />
            <Field id="adv-without" label="Doesn't have" value={without} onChange={setWithout} />
            <div className="grid gap-1">
              <Label htmlFor="adv-within" className="text-xs">
                Date
              </Label>
              <Select value={within || "any"} onValueChange={(v) => setWithin(v === "any" ? "" : v)}>
                <SelectTrigger id="adv-within" className="h-9">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {WITHIN.map((w) => (
                    <SelectItem key={w.id || "any"} value={w.id || "any"}>
                      {w.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <label className="flex items-center gap-2 text-sm">
              <Checkbox checked={attachment} onCheckedChange={(v) => setAttachment(v === true)} />
              Has an attachment
            </label>
          </div>
          <div className="flex justify-end gap-2">
            <Button type="button" variant="ghost" size="sm" onClick={clear}>
              Clear
            </Button>
            <Button type="submit" size="sm">
              <Search className="mr-1.5 h-4 w-4" /> Search
            </Button>
          </div>
        </form>
      </PopoverContent>
    </Popover>
  )
}

function Field({ id, label, value, onChange, placeholder }: { id: string; label: string; value: string; onChange: (v: string) => void; placeholder?: string }) {
  return (
    <div className="grid gap-1">
      <Label htmlFor={id} className="text-xs">
        {label}
      </Label>
      <Input id={id} value={value} onChange={(e) => onChange(e.target.value)} placeholder={placeholder} className="h-9" />
    </div>
  )
}

// ── The list ─────────────────────────────────────────────────────────────────

/** Select all, and what to do with what's selected. */
function BulkBar({
  count,
  total,
  all,
  onAll,
  folder,
  picked,
  labels,
  labelIds,
  onAction,
}: {
  count: number
  total: number
  all: boolean
  onAll: (on: boolean) => void
  folder: CrmMailFolder
  picked: CrmMailListItem[]
  labels: CrmMailLabel[]
  labelIds: (name: string) => Map<number, string>
  onAction: (action: MailAction, labelByAccount?: Map<number, string>) => void
}) {
  const anyUnread = picked.some((i) => i.unread)
  const allStarred = picked.length > 0 && picked.every((i) => i.starred)
  const has = (item: CrmMailListItem, ids: Map<number, string>) => {
    const id = ids.get(item.account_id)
    return Boolean(id && (item.labels ?? []).includes(id))
  }

  return (
    <div className="flex min-h-12 shrink-0 flex-wrap items-center gap-0.5 border-b border-border/70 bg-header/80 px-2 py-1">
      <label className="flex items-center gap-2 px-1.5 py-1 text-xs text-muted-foreground">
        <Checkbox
          checked={all ? true : count > 0 ? "indeterminate" : false}
          onCheckedChange={(v) => onAll(v === true)}
          aria-label={all ? "Select none" : "Select all shown"}
        />
        {count > 0 ? <span className="font-medium text-foreground">{count} selected</span> : <span>{total} shown</span>}
      </label>
      {count > 0 && (
        <div className="ml-auto flex flex-wrap items-center gap-0.5">
          {folder === "trash" ? (
            <BarButton label="Take out of the trash" onClick={() => onAction("untrash")}>
              <Undo2 className="h-4 w-4" />
            </BarButton>
          ) : folder === "spam" ? (
            <BarButton label="Not spam" onClick={() => onAction("unspam")}>
              <ShieldCheck className="h-4 w-4" />
            </BarButton>
          ) : folder === "inbox" ? (
            <BarButton label="Archive" onClick={() => onAction("archive")}>
              <Archive className="h-4 w-4" />
            </BarButton>
          ) : (
            <>
              <BarButton label="Move to inbox" onClick={() => onAction("unarchive")}>
                <InboxIcon className="h-4 w-4" />
              </BarButton>
              <BarButton label="Archive" onClick={() => onAction("archive")}>
                <Archive className="h-4 w-4" />
              </BarButton>
            </>
          )}
          {folder !== "spam" && folder !== "trash" && (
            <BarButton label="Report spam" onClick={() => onAction("spam")}>
              <ShieldAlert className="h-4 w-4" />
            </BarButton>
          )}
          {folder !== "trash" && (
            <BarButton label="Move to trash" onClick={() => onAction("trash")}>
              <Trash2 className="h-4 w-4" />
            </BarButton>
          )}
          <BarButton label={anyUnread ? "Mark read" : "Mark unread"} onClick={() => onAction(anyUnread ? "read" : "unread")}>
            {anyUnread ? <MailOpen className="h-4 w-4" /> : <Mail className="h-4 w-4" />}
          </BarButton>
          <BarButton label={allStarred ? "Unstar" : "Star"} onClick={() => onAction(allStarred ? "unstar" : "star")}>
            <Star className={cn("h-4 w-4", allStarred && "fill-amber-400 text-amber-500")} />
          </BarButton>
          {labels.length > 0 && (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="ghost" size="icon" className="h-8 w-8" aria-label="Labels" title="Labels">
                  <Tag className="h-4 w-4" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-56">
                <DropdownMenuLabel>Label as</DropdownMenuLabel>
                {labels.map((l) => {
                  const ids = labelIds(l.name)
                  const on = picked.every((i) => has(i, ids))
                  return (
                    <DropdownMenuCheckboxItem key={l.name} checked={on} onSelect={(e) => e.preventDefault()} onCheckedChange={() => onAction(on ? "unlabel" : "label", ids)}>
                      <LabelDot label={l} />
                      <span className="truncate">{l.name}</span>
                    </DropdownMenuCheckboxItem>
                  )
                })}
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </div>
      )}
    </div>
  )
}

function BarButton({ label, onClick, children }: { label: string; onClick: () => void; children: ReactNode }) {
  return (
    <Button variant="ghost" size="icon" className="h-8 w-8" onClick={onClick} aria-label={label} title={label}>
      {children}
    </Button>
  )
}

/** What on a thread's row has a click of its own, so the row doesn't open the thread under it. */
const ROW_CONTROLS = "button, a, input, label, [role='checkbox'], [data-row-control]"

function ThreadRow({
  item,
  folder,
  wide,
  showAccount,
  dot,
  labels,
  checked,
  onCheck,
  selected,
  onOpen,
  onOpenPage,
  onStar,
  linker,
}: {
  item: CrmMailListItem
  folder: CrmMailFolder
  /** The list has the width to itself (no thread open): one line a thread from md up. */
  wide: boolean
  showAccount: boolean
  dot?: string
  labels: CrmMailLabel[]
  checked: boolean
  onCheck: () => void
  selected: boolean
  onOpen: () => void
  /** A double-click: the thread on its own page. */
  onOpenPage: () => void
  onStar: () => void
  linker: ReturnType<typeof useLinkThread>
}) {
  const raw = item.labels ?? []
  const draft = raw.includes("DRAFT")
  const important = raw.includes("IMPORTANT")
  const people = (item.participants ?? []).map(decodeMimeWords)
  // In Sent and Drafts, who it went to says more than who sent it.
  const who =
    (folder === "sent" || folder === "drafts") && people.length > 0
      ? `To: ${people.slice(0, 3).join(", ")}${people.length > 3 ? ` +${people.length - 3}` : ""}`
      : decodeMimeWords(item.from) || people[0] || "(unknown sender)"
  const strong = item.unread ? "font-semibold text-foreground" : "text-foreground/80"
  const linked = item.linked ?? []
  const suggested = item.suggested ?? []

  return (
    // A click anywhere on the row opens the thread beside the list, and a
    // double-click opens it on its own page; the row's own controls (select,
    // star, record links, suggestions) keep their clicks. The button inside
    // stays the way to open it from the keyboard.
    <li
      onClick={(event) => {
        if ((event.target as HTMLElement).closest(ROW_CONTROLS)) return
        if (window.getSelection()?.toString()) return
        onOpen()
      }}
      onDoubleClick={(event) => {
        const control = (event.target as HTMLElement).closest(ROW_CONTROLS)
        if (control && !control.hasAttribute("data-row-open")) return
        window.getSelection()?.removeAllRanges()
        onOpenPage()
      }}
      className={cn(
        "relative flex cursor-pointer gap-0.5 border-b border-border/60 px-1 py-2.5 last:border-b-0 sm:gap-1 sm:px-1.5",
        wide && "md:items-center md:py-1.5",
        selected ? "bg-primary/[0.08]" : checked ? "bg-primary/[0.04]" : "hover:bg-muted/40",
      )}
    >
      <div className={cn("flex shrink-0 flex-col items-center", wide && "md:flex-row")}>
        {/* The box around the checkbox selects too, rather than opening. */}
        <span
          data-row-control
          className="flex h-8 w-8 cursor-default items-center justify-center"
          onClick={(event) => {
            if (event.target === event.currentTarget) onCheck()
          }}
        >
          <Checkbox checked={checked} onCheckedChange={onCheck} aria-label={`Select ${item.subject || "this thread"}`} />
        </span>
        <button
          type="button"
          onClick={onStar}
          aria-label={item.starred ? "Unstar" : "Star"}
          aria-pressed={item.starred}
          className="flex h-8 w-8 items-center justify-center rounded-md text-muted-foreground hover:text-amber-500"
        >
          <Star className={cn("h-4 w-4", item.starred && "fill-amber-400 text-amber-500")} />
        </button>
      </div>
      <div className="min-w-0 flex-1 pr-1">
        <button
          type="button"
          data-row-open
          onClick={onOpen}
          aria-current={selected ? "true" : undefined}
          className="block w-full text-left"
        >
          {wide && (
            // With the width to itself, a thread reads on one line as it does
            // in Gmail: who, then the subject and its preview, then when.
            <span className="hidden items-center gap-3 md:flex" aria-hidden>
              {item.unread ? <span className="h-2 w-2 shrink-0 rounded-full bg-primary" /> : <span className="w-2 shrink-0" />}
              <span className={cn("w-44 shrink-0 truncate text-sm lg:w-56", strong)}>
                {draft && <span className="mr-1 font-medium text-amber-600 dark:text-amber-400">Draft</span>}
                {who}
                {item.message_count > 1 && <span className="ml-1 font-normal text-muted-foreground">{item.message_count}</span>}
              </span>
              <span className="min-w-0 flex-1 truncate text-sm">
                <span className={strong}>{item.subject || "(no subject)"}</span>
                {item.snippet && <span className="text-muted-foreground"> — {item.snippet}</span>}
              </span>
              {important && <Flag className="h-3 w-3 shrink-0 fill-amber-400 text-amber-500" />}
              <span className={cn("w-16 shrink-0 text-right text-xs", item.unread ? "font-semibold text-foreground" : "text-muted-foreground")} title={mailDateLong(item.date)}>
                {mailDate(item.date)}
              </span>
            </span>
          )}
          <span className={cn("flex items-baseline gap-2", wide && "md:hidden")}>
            {item.unread && (
              <>
                <span className="h-2 w-2 shrink-0 self-center rounded-full bg-primary" aria-hidden />
                <span className="sr-only">Unread.</span>
              </>
            )}
            <span className={cn("min-w-0 flex-1 truncate text-sm", strong)}>
              {draft && <span className="mr-1 font-medium text-amber-600 dark:text-amber-400">Draft</span>}
              {who}
              {item.message_count > 1 && <span className="ml-1 font-normal text-muted-foreground">{item.message_count}</span>}
            </span>
            {important && <Flag className="h-3 w-3 shrink-0 self-center fill-amber-400 text-amber-500" aria-label="Important" />}
            <span className={cn("shrink-0 text-xs", item.unread ? "font-semibold text-foreground" : "text-muted-foreground")} title={mailDateLong(item.date)}>
              {mailDate(item.date)}
            </span>
          </span>
          <span className={cn("mt-0.5 block truncate text-sm", strong, wide && "md:hidden")}>{item.subject || "(no subject)"}</span>
          <span className={cn("block truncate text-xs text-muted-foreground", wide && "md:hidden")}>{item.snippet}</span>
        </button>
        {(showAccount || labels.length > 0 || linked.length > 0 || suggested.length > 0) && (
          <div className={cn("mt-1.5 flex flex-wrap items-center gap-1", wide && "md:ml-5")}>
            {showAccount && (
              <span className="inline-flex max-w-full items-center gap-1 truncate rounded-full border px-1.5 py-0.5 text-[11px] text-muted-foreground" title={item.account_email}>
                <span className={cn("h-2 w-2 shrink-0 rounded-full", dot)} aria-hidden />
                <span className="truncate">{item.account_email}</span>
              </span>
            )}
            {labels.map((l) => (
              <span
                key={l.id}
                className="max-w-[10rem] truncate rounded-full border px-1.5 py-0.5 text-[11px]"
                style={l.background_color ? { backgroundColor: l.background_color, borderColor: l.background_color, color: l.text_color } : undefined}
              >
                {l.name}
              </span>
            ))}
            {linked.map((r) => (
              <span key={`${r.kind}:${r.id}`} className="inline-flex max-w-full items-center rounded-full border bg-card px-1.5 py-0.5 text-[11px]">
                <RecordLink record={r} className="text-[11px]" />
              </span>
            ))}
            {suggested.map((r) => (
              <SuggestionChip
                key={`${r.kind}:${r.id}`}
                record={r}
                pending={linker.isPending(item.account_id, item.thread_id, r)}
                disabled={linker.busy}
                onLink={() => void linker.run(item.account_id, item.thread_id, [r])}
              />
            ))}
          </div>
        )}
      </div>
    </li>
  )
}

// ── Keyboard shortcuts ───────────────────────────────────────────────────────

function Kbd({ children }: { children: ReactNode }) {
  return <kbd className="rounded border bg-muted px-1.5 py-0.5 font-mono text-[11px] text-foreground">{children}</kbd>
}

const SHORTCUTS: { keys: string[]; what: string }[] = [
  { keys: ["c"], what: "Compose" },
  { keys: ["/"], what: "Search" },
  { keys: ["j", "k"], what: "Next and previous thread" },
  { keys: ["u"], what: "Back to the list" },
  { keys: ["x"], what: "Select the open thread" },
  { keys: ["r"], what: "Reply" },
  { keys: ["a"], what: "Reply all" },
  { keys: ["f"], what: "Forward" },
  { keys: ["e"], what: "Archive" },
  { keys: ["#"], what: "Move to trash" },
  { keys: ["!"], what: "Report spam" },
  { keys: ["s"], what: "Star" },
  { keys: ["Shift", "u"], what: "Mark unread" },
  { keys: ["?"], what: "These shortcuts" },
]

function ShortcutsDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-sm">
        <DialogHeader>
          <DialogTitle className="text-foreground">Keyboard shortcuts</DialogTitle>
          <DialogDescription>They work anywhere in the inbox, except while you&apos;re typing.</DialogDescription>
        </DialogHeader>
        <dl className="grid grid-cols-[auto_1fr] items-center gap-x-4 gap-y-2 text-sm">
          {SHORTCUTS.map((s) => (
            <div key={s.what} className="contents">
              <dt className="flex gap-1">
                {s.keys.map((k) => (
                  <Kbd key={k}>{k}</Kbd>
                ))}
              </dt>
              <dd className="text-muted-foreground">{s.what}</dd>
            </div>
          ))}
        </dl>
      </DialogContent>
    </Dialog>
  )
}

// ── Problems ─────────────────────────────────────────────────────────────────

function ProblemsBanner({
  problems,
  accounts,
  onRetry,
}: {
  problems: CrmMailThreadsPage["problems"]
  accounts: CrmMailAccount[]
  onRetry: () => void
}) {
  const { connect, pending } = useConnectGmail()
  return (
    <div className="space-y-2 rounded-xl border border-amber-500/30 bg-amber-500/10 p-3 text-sm" role="status">
      {problems.map((p) => {
        const reconnect = p.code === "needs_auth" || accounts.find((a) => a.id === p.account_id)?.status === "needs_auth"
        return (
          <div key={p.account_id} className="flex flex-wrap items-center gap-2">
            <AlertTriangle className="h-4 w-4 shrink-0 text-amber-600 dark:text-amber-400" />
            <span className="min-w-0 flex-1 break-words">
              <span className="font-medium text-foreground">{p.email}</span> {p.problem}
              {reconnect ? ", so its mail isn't shown." : ". Its mail isn't shown right now."}
            </span>
            {reconnect ? (
              <Button size="sm" variant="outline" onClick={() => void connect(p.email)} disabled={pending}>
                {pending ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <RotateCw className="mr-1.5 h-4 w-4" />}
                Reconnect
              </Button>
            ) : (
              <Button size="sm" variant="ghost" onClick={onRetry}>
                Try again
              </Button>
            )}
          </div>
        )
      })}
    </div>
  )
}

function ListSkeleton({ rows }: { rows: number }) {
  return (
    <div className="space-y-2 p-3" aria-busy="true" aria-label="Loading mail">
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="space-y-1.5 py-1">
          <Skeleton className="h-4 w-1/2" />
          <Skeleton className="h-3.5 w-5/6" />
        </div>
      ))}
    </div>
  )
}

function ErrorBox({ title, error, onRetry }: { title: string; error: unknown; onRetry: () => void }) {
  return (
    <div className="space-y-3">
      <div className="flex items-center gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20">
        <AlertTriangle className="h-4 w-4 flex-shrink-0" />
        <span>
          <span className="font-medium">{title}.</span> {crmErrorMessage(error)}
        </span>
      </div>
      <Button variant="outline" size="sm" onClick={onRetry}>
        Try again
      </Button>
    </div>
  )
}
