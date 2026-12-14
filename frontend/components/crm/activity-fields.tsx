"use client"

import { useRef, useState } from "react"

import { Textarea } from "@/components/ui/textarea"
import { Avatar } from "@/components/crm/parts"
import type { CrmPerson } from "@/lib/crm/api"

/**
 * Pieces the forms for notes, meetings and tasks share: a textarea that
 * mentions people, and conversions between the datetime inputs' local time
 * and the ISO times the server takes.
 */

/**
 * A textarea that offers CRM people after "@". The text shows "@Name"; the
 * names picked are turned into mention tokens when it's sent.
 */
export function MentionTextarea({
  value,
  onChange,
  people,
  onMention,
  placeholder,
  rows = 3,
}: {
  value: string
  onChange: (v: string) => void
  people: CrmPerson[]
  onMention: (p: CrmPerson) => void
  placeholder?: string
  rows?: number
}) {
  const ref = useRef<HTMLTextAreaElement>(null)
  const [query, setQuery] = useState<string | null>(null)
  const matches = query === null ? [] : people.filter((p) => p.name.toLowerCase().includes(query.toLowerCase())).slice(0, 6)

  const onInput = (text: string) => {
    onChange(text)
    const caret = ref.current?.selectionStart ?? text.length
    const before = text.slice(0, caret)
    const m = /(^|\s)@([\w.\- ]{0,30})$/.exec(before)
    setQuery(m ? m[2] : null)
  }

  const pick = (p: CrmPerson) => {
    const el = ref.current
    const caret = el?.selectionStart ?? value.length
    const before = value.slice(0, caret).replace(/@([\w.\- ]{0,30})$/, `@${p.name} `)
    onChange(before + value.slice(caret))
    onMention(p)
    setQuery(null)
    setTimeout(() => el?.focus(), 0)
  }

  return (
    <div className="relative">
      <Textarea
        ref={ref}
        rows={rows}
        value={value}
        placeholder={placeholder}
        onChange={(e) => onInput(e.target.value)}
        onKeyDown={(e) => {
          if (matches.length > 0 && (e.key === "Enter" || e.key === "Tab")) {
            e.preventDefault()
            pick(matches[0])
          }
          if (e.key === "Escape") setQuery(null)
        }}
      />
      {matches.length > 0 && (
        <div className="absolute left-2 top-full z-20 mt-1 w-64 rounded-lg border bg-popover p-1 shadow-md">
          {matches.map((p) => (
            <button
              key={p.id}
              type="button"
              className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm hover:bg-muted"
              onMouseDown={(e) => {
                e.preventDefault()
                pick(p)
              }}
            >
              <Avatar name={p.name} />
              <span className="truncate">{p.name}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  )
}

export function toTokens(text: string, mentioned: CrmPerson[]) {
  let out = text
  for (const p of mentioned) {
    out = out.split(`@${p.name}`).join(`@[${p.name}](user:${p.id})`)
  }
  return out
}

export function localNow() {
  const d = new Date()
  d.setMinutes(d.getMinutes() - d.getTimezoneOffset())
  return d.toISOString().slice(0, 16)
}

export function toISO(local: string) {
  return local ? new Date(local).toISOString() : undefined
}

/** An ISO time as a datetime-local input's value, in the browser's zone. */
export function toLocalInput(iso?: string) {
  if (!iso) return ""
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ""
  d.setMinutes(d.getMinutes() - d.getTimezoneOffset())
  return d.toISOString().slice(0, 16)
}

/** A datetime-local value moved by some minutes. */
export function addMinutes(local: string, minutes: number) {
  if (!local) return ""
  const d = new Date(local)
  d.setMinutes(d.getMinutes() + minutes)
  d.setMinutes(d.getMinutes() - d.getTimezoneOffset())
  return d.toISOString().slice(0, 16)
}

/** "@Name" in text back to the mention tokens the server stores, for editing. */
export function fromTokens(body: string) {
  return body.replace(/@\[([^\]]+)\]\(user:[^)]+\)/g, "@$1")
}

/** The people mentioned in a stored body, so editing it keeps them. */
export function mentionedIn(body: string, people: CrmPerson[]) {
  const ids = new Set(Array.from(body.matchAll(/@\[[^\]]+\]\(user:([^)]+)\)/g)).map((m) => m[1]))
  return people.filter((p) => ids.has(p.id))
}
