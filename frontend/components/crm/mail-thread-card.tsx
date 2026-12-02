"use client"

import { useEffect, useMemo, useRef, useState } from "react"
import DOMPurify from "dompurify"
import { ChevronDown, ImageOff, Link2Off, Mail, Paperclip } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { useToast } from "@/hooks/use-toast"
import { ActorName, crmErrorMessage } from "@/components/crm/parts"
import { formatDateTime, timeAgo, useCrmWrite, type CrmKind, type CrmMailMessage, type CrmMailThreadItem } from "@/lib/crm/api"
import { cn } from "@/lib/utils"

/**
 * Mail HTML, made safe to show: scripts, forms and event handlers stripped by
 * DOMPurify, then drawn in a sandboxed frame with no script permission, so
 * nothing in a message can reach the app. Remote images are held back until
 * asked for, so opening a thread doesn't tell a tracker it was read.
 */
export function SafeMailBody({ html, text }: { html: string; text: string }) {
  const [images, setImages] = useState(false)
  const ref = useRef<HTMLIFrameElement>(null)
  const [height, setHeight] = useState(120)

  const { doc, blocked } = useMemo(() => {
    if (!html) return { doc: "", blocked: 0 }
    let blockedCount = 0
    // Media and anything that can fetch on its own are dropped outright;
    // only <img src> is kept, and held back until asked for.
    const clean = DOMPurify.sanitize(html, {
      FORBID_TAGS: ["style", "form", "input", "button", "textarea", "select", "iframe", "object", "embed", "video", "audio", "source", "picture", "track", "link", "meta", "base"],
      FORBID_ATTR: ["style", "srcset", "background", "poster", "ping", "lowsrc", "dynsrc"],
      WHOLE_DOCUMENT: false,
    })
    // An inert document: unlike an element created in the page, parsing into
    // it loads nothing, so no image is fetched before it's held back.
    const parsed = new DOMParser().parseFromString(clean, "text/html")
    parsed.querySelectorAll("img").forEach((img) => {
      const src = img.getAttribute("src") ?? ""
      if (/^https?:/i.test(src) && !images) {
        img.removeAttribute("src")
        img.setAttribute("alt", img.getAttribute("alt") || "[image]")
        blockedCount++
      }
    })
    parsed.querySelectorAll("a").forEach((a) => {
      a.setAttribute("target", "_blank")
      a.setAttribute("rel", "noreferrer noopener")
    })
    const body = parsed.body.innerHTML
    // Always light: mail is written for a white page, and the app's theme
    // can differ from the system's, which is all a frame could follow.
    const styles = `<style>html{color-scheme:light}body{font:14px/1.5 system-ui,sans-serif;margin:8px;color:#111;background:#fff;word-wrap:break-word}img{max-width:100%;height:auto}a{color:#2563eb}blockquote{border-left:3px solid #ddd;margin:0;padding-left:10px;color:#555}</style>`
    return { doc: `<!doctype html><html><head><meta charset="utf-8">${styles}</head><body>${body}</body></html>`, blocked: blockedCount }
  }, [html, images])

  useEffect(() => {
    const el = ref.current
    if (!el) return
    const fit = () => {
      const h = el.contentDocument?.body?.scrollHeight
      if (h) setHeight(Math.min(h + 16, 1200))
    }
    el.addEventListener("load", fit)
    return () => el.removeEventListener("load", fit)
  }, [doc])

  if (!html) return <pre className="whitespace-pre-wrap break-words font-sans text-sm">{text}</pre>
  return (
    <div className="space-y-2">
      {blocked > 0 && (
        <Button type="button" variant="link" size="sm" onClick={() => setImages(true)} className="h-auto gap-1.5 p-0 text-xs">
          <ImageOff className="h-3.5 w-3.5" /> {blocked} image{blocked === 1 ? "" : "s"} hidden. Show them
        </Button>
      )}
      {/* allow-same-origin only so the frame can be measured; no allow-scripts, so nothing in it runs. */}
      <iframe ref={ref} title="Email" sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox" srcDoc={doc} className="w-full rounded-md border bg-white" style={{ height }} />
    </div>
  )
}

function MessageView({ message, startOpen }: { message: CrmMailMessage; startOpen: boolean }) {
  const [open, setOpen] = useState(startOpen)
  return (
    <div className="border-t pt-2 first:border-t-0 first:pt-0">
      <button type="button" className="flex w-full items-start justify-between gap-2 text-left" onClick={() => setOpen(!open)}>
        <span className="min-w-0">
          <span className="block truncate text-sm font-medium">{message.from}</span>
          {!open && <span className="block truncate text-xs text-muted-foreground">{message.snippet}</span>}
          {open && <span className="block truncate text-xs text-muted-foreground">to {message.to.join(", ")}</span>}
        </span>
        <span className="shrink-0 text-xs text-muted-foreground">{formatDateTime(message.sent_at)}</span>
      </button>
      {open && (
        <div className="mt-2 space-y-2">
          <SafeMailBody html={message.body_html} text={message.body_text} />
          {message.attachments.length > 0 && (
            <div className="flex flex-wrap gap-2">
              {message.attachments.map((a) => (
                <Badge key={a.name} variant="outline" className="gap-1 font-normal">
                  <Paperclip className="h-3 w-3" /> {a.name}
                </Badge>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  )
}

/** A linked email thread on a record's timeline. */
export function MailThreadCard({ thread, recordKind, recordId }: { thread: CrmMailThreadItem; recordKind: CrmKind; recordId: number }) {
  const [open, setOpen] = useState(false)
  const { toast } = useToast()
  const unlink = useCrmWrite((crm) => crm.del(`/crm/mail/threads/${thread.id}/links/${recordKind}/${recordId}`))
  return (
    <div className="flex gap-3">
      <span className="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-muted">
        <Mail className="h-4 w-4 text-muted-foreground" />
      </span>
      <div className="min-w-0 flex-1 rounded-lg border p-3">
        <div className="flex items-start justify-between gap-2">
          <button type="button" className="min-w-0 text-left" onClick={() => setOpen(!open)}>
            <span className="flex items-center gap-1.5 text-sm font-medium">
              <ChevronDown className={cn("h-4 w-4 shrink-0 transition-transform", open && "rotate-180")} />
              <span className="truncate">{thread.subject || "(no subject)"}</span>
            </span>
            <span className="mt-0.5 block truncate text-xs text-muted-foreground">
              {thread.message_count} message{thread.message_count === 1 ? "" : "s"} · {thread.participants.slice(0, 4).join(", ")} ·{" "}
              {timeAgo(thread.last_message_at)}
            </span>
          </button>
          {thread.can_unlink && (
            <Button
              variant="ghost"
              size="icon"
              className="h-7 w-7"
              aria-label="Unlink this thread"
              onClick={() => {
                if (window.confirm("Unlink this thread from this record?")) {
                  void unlink.mutateAsync(undefined).catch((err) => toast({ title: "Couldn't unlink", description: crmErrorMessage(err), variant: "destructive" }))
                }
              }}
            >
              <Link2Off className="h-4 w-4" />
            </Button>
          )}
        </div>
        {thread.linked_by && (
          <p className="mt-1 text-xs text-muted-foreground">
            Linked by <ActorName actor={thread.linked_by} />
          </p>
        )}
        {open && (
          <div className="mt-3 space-y-3">
            {thread.messages.map((m, i) => (
              <MessageView key={m.id} message={m} startOpen={i === thread.messages.length - 1} />
            ))}
          </div>
        )}
      </div>
    </div>
  )
}
