"use client"

import { useRef, useState, type KeyboardEvent, type ReactNode } from "react"
import {
  ArrowDown,
  ArrowUp,
  Bold,
  Braces,
  Code,
  FileCode,
  Heading,
  History,
  Image as ImageIcon,
  Italic,
  LayoutList,
  Link2,
  List,
  Loader2,
  Minus,
  Pilcrow,
  RectangleHorizontal,
  Trash2,
  Upload,
  type LucideIcon,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { InfoTip } from "@/components/ui/info-tip"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Textarea } from "@/components/ui/textarea"
import { useToast } from "@/hooks/use-toast"
import { crmErrorMessage } from "@/components/crm/parts"
import { keyed, looksLikeUrl, MERGE_FIELD_LABELS, type EditorBlock } from "@/components/crm/mass-email-shared"
import { useCrmWrite } from "@/lib/crm/api"
import { MASS_EMAIL_MERGE_FIELDS, type MassEmailBlock } from "@/lib/crm/email"

/**
 * The email's content as a list of blocks, each with its own small form. The
 * server draws every block in SFLuv's email style, so the forms only ask for
 * words, links and pictures, never for colours or fonts.
 */

type BlockType = MassEmailBlock["type"]
type BlockOf<T extends BlockType> = Extract<EditorBlock, { type: T }>

const BLOCK_KINDS: { type: BlockType; label: string; icon: LucideIcon }[] = [
  { type: "heading", label: "Heading", icon: Heading },
  { type: "text", label: "Text", icon: Pilcrow },
  { type: "button", label: "Button", icon: RectangleHorizontal },
  { type: "image", label: "Image", icon: ImageIcon },
  { type: "divider", label: "Divider", icon: Minus },
  { type: "html", label: "HTML", icon: Code },
]

function kindOf(type: BlockType) {
  return BLOCK_KINDS.find((k) => k.type === type) ?? BLOCK_KINDS[1]
}

function emptyBlock(type: BlockType): MassEmailBlock {
  switch (type) {
    case "heading":
      return { type, text: "", level: 2 }
    case "text":
      return { type, text: "" }
    case "button":
      return { type, label: "", url: "" }
    case "image":
      return { type, url: "", alt: "", link: "" }
    case "divider":
      return { type }
    case "html":
      return { type, html: "" }
  }
}

export function BlocksCard({
  blocks,
  setBlocks,
  onImportHtml,
  onStartFrom,
}: {
  blocks: EditorBlock[]
  /** Updates go through a function of the latest blocks, so an upload finishing late can't undo typing done meanwhile. */
  setBlocks: (update: (prev: EditorBlock[]) => EditorBlock[]) => void
  onImportHtml: () => void
  onStartFrom: () => void
}) {
  // A block just added gets the cursor, so adding one is ready to type into.
  const [focusKey, setFocusKey] = useState<string | null>(null)

  const replace = (next: EditorBlock) => setBlocks((prev) => prev.map((b) => (b._key === next._key ? next : b)))
  const move = (key: string, by: -1 | 1) =>
    setBlocks((prev) => {
      const from = prev.findIndex((b) => b._key === key)
      const to = from + by
      if (from < 0 || to < 0 || to >= prev.length) return prev
      const next = [...prev]
      ;[next[from], next[to]] = [next[to], next[from]]
      return next
    })
  const remove = (key: string) => setBlocks((prev) => prev.filter((b) => b._key !== key))
  const add = (type: BlockType) => {
    const block = keyed(emptyBlock(type))
    setBlocks((prev) => [...prev, block])
    setFocusKey(block._key)
  }

  return (
    <Card className="min-w-0">
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2">
          <div className="min-w-0 space-y-1.5">
            <CardTitle className="flex items-center gap-2">
              <LayoutList className="h-5 w-5 shrink-0" aria-hidden />
              Content
              <InfoTip>Each block is drawn in SFLuv&apos;s email style, top to bottom.</InfoTip>
            </CardTitle>
          </div>
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" size="sm" onClick={onImportHtml}>
              <FileCode className="mr-1.5 h-4 w-4" /> Import HTML
            </Button>
            <Button variant="outline" size="sm" onClick={onStartFrom}>
              <History className="mr-1.5 h-4 w-4" /> Start from a previous email
            </Button>
          </div>
        </div>
      </CardHeader>
      <CardContent className="space-y-4">
        {blocks.length === 0 && (
          <p className="text-sm text-muted-foreground">The email is empty. Add a block below, import HTML, or start from a previous email.</p>
        )}
        {blocks.map((block, index) => {
          const kind = kindOf(block.type)
          const Icon = kind.icon
          return (
            <section key={block._key} aria-label={`${kind.label} block`} className="rounded-lg border border-border/70 bg-card">
              <div className="flex items-center gap-1 border-b border-border/70 py-1 pl-3 pr-1">
                <Icon className="mr-1 h-4 w-4 shrink-0 text-muted-foreground" aria-hidden />
                <span className="flex-1 truncate text-sm font-medium">{kind.label}</span>
                <Button
                  variant="ghost"
                  size="icon"
                  className="h-8 w-8"
                  aria-label={`Move ${kind.label.toLowerCase()} block up`}
                  disabled={index === 0}
                  onClick={() => move(block._key, -1)}
                >
                  <ArrowUp className="h-4 w-4" />
                </Button>
                <Button
                  variant="ghost"
                  size="icon"
                  className="h-8 w-8"
                  aria-label={`Move ${kind.label.toLowerCase()} block down`}
                  disabled={index === blocks.length - 1}
                  onClick={() => move(block._key, 1)}
                >
                  <ArrowDown className="h-4 w-4" />
                </Button>
                <Button
                  variant="ghost"
                  size="icon"
                  className="h-8 w-8 text-muted-foreground hover:text-red-600"
                  aria-label={`Remove ${kind.label.toLowerCase()} block`}
                  onClick={() => remove(block._key)}
                >
                  <Trash2 className="h-4 w-4" />
                </Button>
              </div>
              <div className="space-y-3 p-3">
                <BlockForm block={block} onChange={replace} autoFocus={block._key === focusKey} />
              </div>
            </section>
          )
        })}

        <div className="flex flex-wrap items-center gap-2 rounded-lg border border-dashed border-border p-3">
          <span className="mr-1 text-sm text-muted-foreground">Add</span>
          {BLOCK_KINDS.map((kind) => {
            const Icon = kind.icon
            return (
              <Button key={kind.type} variant="outline" size="sm" onClick={() => add(kind.type)}>
                <Icon className="mr-1.5 h-4 w-4" aria-hidden /> {kind.label}
              </Button>
            )
          })}
        </div>
      </CardContent>
    </Card>
  )
}

interface FormProps<T extends BlockType> {
  block: BlockOf<T>
  onChange: (next: BlockOf<T>) => void
  autoFocus: boolean
}

function BlockForm({ block, onChange, autoFocus }: { block: EditorBlock; onChange: (next: EditorBlock) => void; autoFocus: boolean }) {
  switch (block.type) {
    case "heading":
      return <HeadingForm block={block} onChange={onChange} autoFocus={autoFocus} />
    case "text":
      return <TextForm block={block} onChange={onChange} autoFocus={autoFocus} />
    case "button":
      return <ButtonForm block={block} onChange={onChange} autoFocus={autoFocus} />
    case "image":
      return <ImageForm block={block} onChange={onChange} autoFocus={autoFocus} />
    case "html":
      return <HtmlForm block={block} onChange={onChange} autoFocus={autoFocus} />
    case "divider":
      return <p className="text-sm text-muted-foreground">A thin line between sections.</p>
  }
}

function Field({ id, label, children, hint }: { id: string; label: string; children: ReactNode; hint?: ReactNode }) {
  return (
    <div className="min-w-0 space-y-1.5">
      <Label htmlFor={id}>{label}</Label>
      {children}
      {hint}
    </div>
  )
}

function UrlWarning({ url }: { url: string | undefined }) {
  if (!url || looksLikeUrl(url)) return null
  return <p className="text-xs text-amber-700 dark:text-amber-300">Links start with https:// (or mailto: for an email address).</p>
}

function HeadingForm({ block, onChange, autoFocus }: FormProps<"heading">) {
  return (
    <div className="flex flex-col gap-2 sm:flex-row">
      <Input
        aria-label="Heading"
        placeholder="Heading"
        autoFocus={autoFocus}
        value={block.text}
        onChange={(e) => onChange({ ...block, text: e.target.value })}
      />
      <Select value={String(block.level ?? 1)} onValueChange={(v) => onChange({ ...block, level: v === "2" ? 2 : 1 })}>
        <SelectTrigger className="sm:w-32" aria-label="Heading size">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value="1">Large</SelectItem>
          <SelectItem value="2">Small</SelectItem>
        </SelectContent>
      </Select>
    </div>
  )
}

// ── Text ─────────────────────────────────────────────────────────────────────

/** A change to the text, and what to select afterwards. */
interface TextEdit {
  text: string
  start: number
  end: number
}

function wrap(value: string, start: number, end: number, marker: string, placeholder: string): TextEdit {
  const selected = value.slice(start, end) || placeholder
  const text = value.slice(0, start) + marker + selected + marker + value.slice(end)
  return { text, start: start + marker.length, end: start + marker.length + selected.length }
}

function link(value: string, start: number, end: number): TextEdit {
  const label = value.slice(start, end) || "label"
  const url = "https://"
  const text = `${value.slice(0, start)}[${label}](${url})${value.slice(end)}`
  // The address is selected, ready to paste over.
  const urlStart = start + label.length + 3
  return { text, start: urlStart, end: urlStart + url.length }
}

/** Starts every selected line with "- ", or takes it off if they all have it. */
function list(value: string, start: number, end: number): TextEdit {
  const lineStart = value.lastIndexOf("\n", start - 1) + 1
  const found = value.indexOf("\n", end)
  const lineEnd = found === -1 ? value.length : found
  const lines = value.slice(lineStart, lineEnd).split("\n")
  const listed = lines.every((line) => line.startsWith("- "))
  const changed = lines.map((line) => (listed ? line.slice(2) : line.startsWith("- ") ? line : `- ${line}`)).join("\n")
  const text = value.slice(0, lineStart) + changed + value.slice(lineEnd)
  return start === end
    ? { text, start: lineStart + changed.length, end: lineStart + changed.length }
    : { text, start: lineStart, end: lineStart + changed.length }
}

function insert(value: string, start: number, end: number, snippet: string): TextEdit {
  const text = value.slice(0, start) + snippet + value.slice(end)
  return { text, start: start + snippet.length, end: start + snippet.length }
}

function TextForm({ block, onChange, autoFocus }: FormProps<"text">) {
  const ref = useRef<HTMLTextAreaElement>(null)

  // A textarea keeps its selection after losing focus to a toolbar button, so
  // each tool works on what was selected and puts the cursor back after.
  const apply = (edit: (value: string, start: number, end: number) => TextEdit) => {
    const element = ref.current
    const start = element?.selectionStart ?? block.text.length
    const end = element?.selectionEnd ?? block.text.length
    const next = edit(block.text, start, end)
    onChange({ ...block, text: next.text })
    requestAnimationFrame(() => {
      if (!element) return
      element.focus()
      element.setSelectionRange(next.start, next.end)
    })
  }

  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (!(e.metaKey || e.ctrlKey) || e.altKey) return
    const key = e.key.toLowerCase()
    if (key === "b") {
      e.preventDefault()
      apply((v, s, en) => wrap(v, s, en, "**", "bold text"))
    } else if (key === "i") {
      e.preventDefault()
      apply((v, s, en) => wrap(v, s, en, "*", "italic text"))
    } else if (key === "k") {
      e.preventDefault()
      apply(link)
    }
  }

  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-0.5" role="toolbar" aria-label="Formatting">
        <Button variant="ghost" size="icon" className="h-8 w-8" aria-label="Bold" title="Bold (Ctrl+B)" onClick={() => apply((v, s, e) => wrap(v, s, e, "**", "bold text"))}>
          <Bold className="h-4 w-4" />
        </Button>
        <Button variant="ghost" size="icon" className="h-8 w-8" aria-label="Italic" title="Italic (Ctrl+I)" onClick={() => apply((v, s, e) => wrap(v, s, e, "*", "italic text"))}>
          <Italic className="h-4 w-4" />
        </Button>
        <Button variant="ghost" size="icon" className="h-8 w-8" aria-label="Link" title="Link (Ctrl+K)" onClick={() => apply(link)}>
          <Link2 className="h-4 w-4" />
        </Button>
        <Button variant="ghost" size="icon" className="h-8 w-8" aria-label="Bulleted list" title="Bulleted list" onClick={() => apply(list)}>
          <List className="h-4 w-4" />
        </Button>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="ghost" size="sm" className="h-8 px-2">
              <Braces className="mr-1.5 h-4 w-4" /> Merge field
            </Button>
          </DropdownMenuTrigger>
          {/* Focus goes back to the text, not to this menu's button. */}
          <DropdownMenuContent align="start" className="w-60" onCloseAutoFocus={(e) => e.preventDefault()}>
            <DropdownMenuLabel>Insert each person&apos;s…</DropdownMenuLabel>
            {MASS_EMAIL_MERGE_FIELDS.map((field) => (
              <DropdownMenuItem key={field} onSelect={() => apply((v, s, e) => insert(v, s, e, `{{${field}}}`))}>
                <span className="flex-1">{MERGE_FIELD_LABELS[field] ?? field}</span>
                <code className="text-xs text-muted-foreground">{`{{${field}}}`}</code>
              </DropdownMenuItem>
            ))}
            <DropdownMenuSeparator />
            <p className="px-2 py-1.5 text-xs text-muted-foreground">
              For when it&apos;s missing, add a fallback: <code>{"{{first_name | there}}"}</code>
            </p>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      <Textarea
        ref={ref}
        aria-label="Text"
        autoFocus={autoFocus}
        rows={6}
        className="min-h-[140px]"
        placeholder="Write here. A blank line starts a new paragraph."
        value={block.text}
        onChange={(e) => onChange({ ...block, text: e.target.value })}
        onKeyDown={onKeyDown}
      />
      <p className="text-xs text-muted-foreground">
        **bold**, *italic*, [label](https://…), and lines starting &quot;- &quot; make a list. A blank line starts a new paragraph.
      </p>
    </div>
  )
}

function ButtonForm({ block, onChange, autoFocus }: FormProps<"button">) {
  const id = block._key
  return (
    <div className="grid gap-3 sm:grid-cols-2">
      <Field id={`${id}-label`} label="Button text">
        <Input
          id={`${id}-label`}
          placeholder="Sign up"
          autoFocus={autoFocus}
          value={block.label}
          onChange={(e) => onChange({ ...block, label: e.target.value })}
        />
      </Field>
      <Field id={`${id}-url`} label="Link" hint={<UrlWarning url={block.url} />}>
        <Input
          id={`${id}-url`}
          type="url"
          inputMode="url"
          placeholder="https://"
          value={block.url}
          onChange={(e) => onChange({ ...block, url: e.target.value })}
        />
      </Field>
    </div>
  )
}

function ImageForm({ block, onChange, autoFocus }: FormProps<"image">) {
  const { toast } = useToast()
  const id = block._key
  const fileRef = useRef<HTMLInputElement>(null)
  // The upload can finish after more typing; it changes the latest block, not the one it started from.
  const latest = useRef(block)
  latest.current = block

  const upload = useCrmWrite((crm, file: File) => {
    const body = new FormData()
    body.append("image", file)
    return crm.post<{ id: string; url: string }>("/crm/mass-emails/images", body)
  })

  const onFile = async (file: File | undefined) => {
    if (!file) return
    try {
      const res = await upload.mutateAsync(file)
      onChange({ ...latest.current, url: res.url, alt: latest.current.alt || file.name.replace(/\.[^.]+$/, "") })
    } catch (err) {
      toast({ title: "Couldn't upload the image", description: crmErrorMessage(err), variant: "destructive" })
    }
  }

  return (
    <div className="space-y-3">
      <div className="flex flex-col gap-3 sm:flex-row">
        <div className="flex h-24 w-full shrink-0 items-center justify-center overflow-hidden rounded-md border border-border/70 bg-muted/40 sm:w-40">
          {block.url ? (
            // eslint-disable-next-line @next/next/no-img-element -- any address, as the email will show it
            <img src={block.url} alt={block.alt || ""} className="max-h-full max-w-full object-contain" referrerPolicy="no-referrer" />
          ) : (
            <ImageIcon className="h-6 w-6 text-muted-foreground" aria-hidden />
          )}
        </div>
        <div className="min-w-0 flex-1 space-y-2">
          <Button variant="outline" size="sm" disabled={upload.isPending} onClick={() => fileRef.current?.click()}>
            {upload.isPending ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <Upload className="mr-1.5 h-4 w-4" />}
            {upload.isPending ? "Uploading…" : block.url ? "Replace image" : "Upload an image"}
          </Button>
          <input
            ref={fileRef}
            type="file"
            accept="image/png,image/jpeg,image/gif,image/webp"
            className="hidden"
            onChange={(e) => {
              void onFile(e.target.files?.[0])
              e.target.value = ""
            }}
          />
          <Input
            aria-label="Image address"
            type="url"
            inputMode="url"
            placeholder="Or paste an image address: https://…"
            autoFocus={autoFocus}
            value={block.url}
            onChange={(e) => onChange({ ...block, url: e.target.value })}
          />
          <UrlWarning url={block.url} />
        </div>
      </div>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field id={`${id}-alt`} label="Alt text">
          <Input
            id={`${id}-alt`}
            placeholder="What the picture shows"
            value={block.alt ?? ""}
            onChange={(e) => onChange({ ...block, alt: e.target.value })}
          />
        </Field>
        <Field id={`${id}-link`} label="Link (optional)" hint={<UrlWarning url={block.link} />}>
          <Input
            id={`${id}-link`}
            type="url"
            inputMode="url"
            placeholder="https://"
            value={block.link ?? ""}
            onChange={(e) => onChange({ ...block, link: e.target.value })}
          />
        </Field>
      </div>
    </div>
  )
}

function HtmlForm({ block, onChange, autoFocus }: FormProps<"html">) {
  return (
    <div className="space-y-2">
      <Textarea
        aria-label="HTML"
        autoFocus={autoFocus}
        spellCheck={false}
        rows={8}
        className="min-h-[160px] font-mono text-xs"
        placeholder="<p>Your HTML</p>"
        value={block.html}
        onChange={(e) => onChange({ ...block, html: e.target.value })}
      />
      <p className="text-xs text-muted-foreground">
        Sent as it is, between SFLuv&apos;s header and footer. Scripts, event handlers and javascript: links are removed.
      </p>
    </div>
  )
}
