"use client"

import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from "react"
import { AlertTriangle, Loader2, Search, X } from "lucide-react"

import { Avatar as AvatarRoot, AvatarFallback, AvatarImage } from "@/components/ui/avatar"
import { badgeVariants } from "@/components/ui/badge"
import { useDebounced } from "@/components/crm/record-picker"
import {
  initials,
  LOOKS_LIKE_EMAIL,
  PERSON_SOURCE_LABEL,
  useCrmAddressLookup,
  useCrmPeopleSuggest,
  type CrmAddressLookup,
  type CrmPersonSuggestion,
} from "@/lib/crm/api"
import { cn } from "@/lib/utils"

/**
 * Finding people by name or address, the way Gmail's address fields do: the
 * CRM's contacts and team, plus the person's Google contacts, their
 * organization's directory and everyone they've emailed. Typing a whole
 * address checks it can take mail and finds whose it is, even if they're in
 * none of those. Used by the mail composer, meeting guests and new contacts.
 */

export function PersonPhoto({ name, photo, className }: { name: string; photo?: string; className?: string }) {
  return (
    <AvatarRoot aria-hidden className={cn("h-7 w-7", className)}>
      {photo ? <AvatarImage src={photo} alt="" referrerPolicy="no-referrer" /> : null}
      <AvatarFallback className="bg-primary/15 text-[10px] font-semibold text-primary">{initials(name || "?")}</AvatarFallback>
    </AvatarRoot>
  )
}

/** One row a people field can offer. */
export interface PersonOption {
  email: string
  name: string
  photo?: string
  /** Where it came from; "typed" is a whole address that matched nobody. */
  source: CrmPersonSuggestion["source"] | "typed"
  detail?: string
  person?: CrmPersonSuggestion
  /** For a typed address: whether its domain takes mail. */
  domain?: CrmAddressLookup["mail_domain"]
}

function fromSuggestion(s: CrmPersonSuggestion, domain?: CrmAddressLookup["mail_domain"]): PersonOption {
  return {
    email: s.email,
    name: s.name || [s.first_name, s.last_name].filter(Boolean).join(" "),
    photo: s.photo,
    source: s.source,
    detail: [s.title, s.organization].filter(Boolean).join(" · ") || undefined,
    person: s,
    domain,
  }
}

/**
 * What to offer for some typed text: a whole address first (whoever it
 * belongs to, or the bare address), then matches by name or address.
 */
export function usePeopleOptions(text: string, active: boolean, taken: Set<string>) {
  const q = useDebounced(text.trim(), 180)
  const suggest = useCrmPeopleSuggest(q, active && q.length > 0)
  const full = LOOKS_LIKE_EMAIL.test(q) ? q.toLowerCase() : ""
  const lookup = useCrmAddressLookup(full, active && full !== "")

  const options = useMemo(() => {
    if (!active || !text.trim()) return []
    const out: PersonOption[] = []
    const seen = new Set<string>()
    const push = (o: PersonOption) => {
      const k = o.email.toLowerCase()
      if (seen.has(k) || taken.has(k)) return
      seen.add(k)
      out.push(o)
    }
    if (full && lookup.data?.valid) {
      const found = lookup.data.person
      push(found ? fromSuggestion(found, lookup.data.mail_domain) : { email: full, name: "", source: "typed", domain: lookup.data.mail_domain })
    }
    for (const s of suggest.data?.items ?? []) push(fromSuggestion(s))
    return out.slice(0, 8)
  }, [active, text, full, lookup.data, suggest.data, taken])

  return {
    options,
    loading: suggest.isFetching || lookup.isFetching,
    /** No Google account could be searched: connecting one again would add it. */
    googleMissing: Boolean(suggest.data?.google_missing),
  }
}

export function SourceTag({ source }: { source: PersonOption["source"] }) {
  if (source === "typed") return null
  return <span className="shrink-0 rounded bg-muted px-1.5 py-0.5 text-[10px] font-medium text-muted-foreground">{PERSON_SOURCE_LABEL[source]}</span>
}

/** The drop-down under a people field. */
export function PeopleOptionList({
  options,
  active,
  onPick,
  loading,
  googleMissing,
  label = "Suggestions",
}: {
  options: PersonOption[]
  active: number
  onPick: (o: PersonOption) => void
  loading?: boolean
  googleMissing?: boolean
  label?: string
}) {
  if (options.length === 0 && !loading) return null
  return (
    <div className="absolute left-0 right-0 top-full z-50 mt-1 overflow-hidden rounded-lg border bg-popover p-1 shadow-md">
      <ul role="listbox" aria-label={label}>
        {options.map((o, i) => (
          <li key={o.email} role="option" aria-selected={i === active}>
            <button
              type="button"
              // Keeps focus in the input, so its blur doesn't commit the half-typed text first.
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => onPick(o)}
              className={cn("flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm", i === active ? "bg-muted" : "hover:bg-muted")}
            >
              <PersonPhoto name={o.name || o.email} photo={o.photo} />
              <span className="min-w-0 flex-1">
                <span className="block truncate font-medium">{o.name || o.email}</span>
                <span className="block truncate text-xs text-muted-foreground">
                  {o.name ? o.email : null}
                  {o.name && o.detail ? " · " : null}
                  {o.detail}
                </span>
                {o.domain === "none" && (
                  <span className="mt-0.5 flex items-center gap-1 text-xs text-red-600">
                    <AlertTriangle className="h-3 w-3" /> {o.email.split("@")[1]} doesn&apos;t take email
                  </span>
                )}
              </span>
              <SourceTag source={o.source} />
            </button>
          </li>
        ))}
      </ul>
      {loading && options.length === 0 && (
        <p className="flex items-center gap-2 px-2 py-1.5 text-xs text-muted-foreground">
          <Loader2 className="h-3 w-3 animate-spin" /> Looking…
        </p>
      )}
      {googleMissing && (
        <p className="border-t px-2 pb-1 pt-1.5 text-[11px] text-muted-foreground">
          Connect your Google account again in CRM settings to search your Google contacts too.
        </p>
      )}
    </div>
  )
}

/**
 * An address as a chip. It looks the address up once: a name found for it
 * fills in a nameless chip, and an address whose domain takes no mail is
 * flagged before anything is sent to it.
 */
export function AddressChip({
  email,
  name,
  onRemove,
  onNamed,
  disabled,
  extra,
}: {
  email: string
  name?: string
  onRemove?: () => void
  /** Called once with a name found for a chip that had none. */
  onNamed?: (name: string) => void
  disabled?: boolean
  extra?: ReactNode
}) {
  const syntaxOk = LOOKS_LIKE_EMAIL.test(email.trim())
  const lookup = useCrmAddressLookup(email, syntaxOk)
  const found = lookup.data?.person
  const foundName = found?.name || [found?.first_name, found?.last_name].filter(Boolean).join(" ")
  const named = useRef(false)
  useEffect(() => {
    if (named.current || name || !foundName || !onNamed) return
    named.current = true
    onNamed(foundName)
  }, [foundName, name, onNamed])

  const noMail = lookup.data?.mail_domain === "none"
  const bad = !syntaxOk || noMail
  const title = !syntaxOk
    ? `${email} isn't an email address`
    : noMail
      ? `${email.split("@")[1]} doesn't take email, so this address can't receive anything`
      : name
        ? `${name} <${email}>`
        : email
  return (
    <span title={title} className={cn(badgeVariants({ variant: bad ? "destructive" : "secondary" }), "max-w-full gap-1 py-0.5 pl-0.5 font-normal")}>
      <PersonPhoto name={name || foundName || email} photo={found?.photo} className="h-5 w-5" />
      <span className="truncate">{name || foundName || email}</span>
      {noMail && <AlertTriangle className="h-3 w-3 shrink-0" aria-label="Doesn't take email" />}
      {extra}
      {onRemove && !disabled && (
        <button
          type="button"
          aria-label={`Remove ${email}`}
          className="-mr-0.5 rounded-full opacity-70 hover:opacity-100"
          onClick={(e) => {
            e.stopPropagation()
            onRemove()
          }}
        >
          <X className="h-3 w-3" />
        </button>
      )}
    </span>
  )
}

/** A person's name and address, as a people field holds them, and who they are in the CRM. */
export interface PersonEntry {
  email: string
  name: string
  kind?: "team" | "contact" | "guest"
  contact_id?: number
  user_id?: string
  response?: string
}

/** A picked option as an entry. */
export function entryFromOption(o: PersonOption): PersonEntry {
  return {
    email: o.email,
    name: o.name,
    kind: o.source === "contact" ? "contact" : o.source === "team" ? "team" : "guest",
    contact_id: o.person?.contact_id,
    user_id: o.person?.user_id,
  }
}

function parseTyped(raw: string): PersonEntry[] {
  return raw
    .split(/[,;\n]+/)
    .map((part) => {
      const t = part.trim()
      const m = t.match(/^(.*?)\s*<([^<>]+)>$/)
      if (m) return { name: m[1].replace(/^"|"$/g, "").trim(), email: m[2].trim() }
      return { name: "", email: t }
    })
    .filter((p) => p.email)
}

/**
 * Several people as chips, for meeting guests: type a name or address and
 * pick, or type an address and press Enter.
 */
export function PeopleField({
  value,
  onChange,
  placeholder = "Name or email",
  disabled,
  renderExtra,
  ariaLabel = "Guests",
}: {
  value: PersonEntry[]
  onChange: (next: PersonEntry[]) => void
  placeholder?: string
  disabled?: boolean
  /** Something to show inside a chip, after the name. */
  renderExtra?: (p: PersonEntry) => ReactNode
  ariaLabel?: string
}) {
  const [text, setText] = useState("")
  const [focused, setFocused] = useState(false)
  const [highlight, setHighlight] = useState(0)
  const inputRef = useRef<HTMLInputElement>(null)
  const taken = useMemo(() => new Set(value.map((v) => v.email.toLowerCase())), [value])
  const { options, loading, googleMissing } = usePeopleOptions(text, focused, taken)
  const active = Math.min(highlight, Math.max(options.length - 1, 0))

  const add = (items: PersonEntry[]) => {
    const next = [...value]
    for (const p of items) {
      if (!next.some((n) => n.email.toLowerCase() === p.email.toLowerCase())) next.push({ ...p, email: p.email.trim().toLowerCase() })
    }
    if (next.length !== value.length) onChange(next)
    setText("")
    setHighlight(0)
  }

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "ArrowDown" && options.length > 0) {
      e.preventDefault()
      setHighlight((active + 1) % options.length)
    } else if (e.key === "ArrowUp" && options.length > 0) {
      e.preventDefault()
      setHighlight((active - 1 + options.length) % options.length)
    } else if (e.key === "Enter" || e.key === "," || e.key === ";" || (e.key === "Tab" && text.trim())) {
      if (!text.trim()) {
        if (e.key === "Enter") e.preventDefault()
        return
      }
      e.preventDefault()
      if ((e.key === "Enter" || e.key === "Tab") && options[active]) add([entryFromOption(options[active])])
      else add(parseTyped(text))
    } else if (e.key === "Backspace" && !text && value.length > 0) {
      onChange(value.slice(0, -1))
    }
  }

  return (
    <div className="relative">
      <div
        className={cn(
          "flex min-h-10 flex-wrap items-center gap-1 rounded-lg border border-input bg-card/90 px-2 py-1.5 shadow-sm focus-within:border-primary/55 focus-within:ring-2 focus-within:ring-ring/35",
          disabled && "opacity-60",
        )}
        onClick={() => inputRef.current?.focus()}
      >
        {value.map((p) => (
          <AddressChip
            key={p.email}
            email={p.email}
            name={p.name}
            disabled={disabled}
            extra={renderExtra?.(p)}
            onRemove={() => onChange(value.filter((v) => v !== p))}
            onNamed={(name) => onChange(value.map((v) => (v.email === p.email ? { ...v, name } : v)))}
          />
        ))}
        <input
          ref={inputRef}
          value={text}
          disabled={disabled}
          aria-label={ariaLabel}
          autoComplete="off"
          className="h-7 min-w-[8rem] flex-1 bg-transparent px-1 text-sm outline-none placeholder:text-muted-foreground"
          placeholder={value.length === 0 ? placeholder : ""}
          onChange={(e) => {
            setText(e.target.value)
            setHighlight(0)
          }}
          onKeyDown={onKeyDown}
          onFocus={() => setFocused(true)}
          onBlur={() => {
            setFocused(false)
            const typed = parseTyped(text).filter((p) => LOOKS_LIKE_EMAIL.test(p.email))
            if (typed.length > 0) add(typed)
          }}
        />
      </div>
      {focused && (
        <PeopleOptionList
          options={options}
          active={active}
          loading={loading && text.trim().length > 0}
          googleMissing={googleMissing}
          onPick={(o) => add([entryFromOption(o)])}
        />
      )}
    </div>
  )
}

/**
 * One search box that finds a person and hands them over whole: for filling
 * in a new contact from someone in Google or the directory.
 */
export function PersonFinder({ onPick, autoFocus }: { onPick: (o: PersonOption) => void; autoFocus?: boolean }) {
  const [text, setText] = useState("")
  const [focused, setFocused] = useState(false)
  const [highlight, setHighlight] = useState(0)
  const none = useMemo(() => new Set<string>(), [])
  const { options, loading, googleMissing } = usePeopleOptions(text, focused, none)
  const active = Math.min(highlight, Math.max(options.length - 1, 0))
  const pick = (o: PersonOption) => {
    onPick(o)
    setText("")
  }
  return (
    <div className="relative">
      <div className="flex h-9 items-center gap-2 rounded-lg border border-input bg-card/90 px-3 shadow-sm focus-within:border-primary/55 focus-within:ring-2 focus-within:ring-ring/35">
        <Search className="h-4 w-4 shrink-0 text-muted-foreground" />
        <input
          value={text}
          autoFocus={autoFocus}
          aria-label="Find a person"
          autoComplete="off"
          placeholder="Find someone by name or email to fill this in"
          className="h-full min-w-0 flex-1 bg-transparent text-sm outline-none placeholder:text-muted-foreground"
          onChange={(e) => {
            setText(e.target.value)
            setHighlight(0)
          }}
          onFocus={() => setFocused(true)}
          onBlur={() => setFocused(false)}
          onKeyDown={(e) => {
            if (e.key === "ArrowDown" && options.length > 0) {
              e.preventDefault()
              setHighlight((active + 1) % options.length)
            } else if (e.key === "ArrowUp" && options.length > 0) {
              e.preventDefault()
              setHighlight((active - 1 + options.length) % options.length)
            } else if (e.key === "Enter" && options[active]) {
              e.preventDefault()
              pick(options[active])
            }
          }}
        />
        {loading && <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-muted-foreground" />}
      </div>
      {focused && <PeopleOptionList options={options} active={active} googleMissing={googleMissing} onPick={pick} label="People" />}
    </div>
  )
}
