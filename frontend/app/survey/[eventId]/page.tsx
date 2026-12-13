"use client"

import { useEffect, useRef, useState } from "react"
import { useParams, useRouter } from "next/navigation"
import { usePrivy } from "@privy-io/react-auth"
import { useApp } from "@/context/AppProvider"
import { Button } from "@/components/ui/button"
import { Textarea } from "@/components/ui/textarea"
import {
  EventSurveyAnswer,
  EventSurveyQuestion,
  EventSurveySubmitResponse,
  EventSurveyView,
  ratingMax,
} from "@/types/event-survey"

type Phase = "loading" | "need_login" | "none" | "form" | "sending" | "done" | "error"

// The event survey: reached by scanning an already-redeemed QR code again (or
// from the "take the survey" button after redeeming). Made to be filled in
// quickly on a phone. See docs/features/event-surveys.md.
export default function EventSurveyPage() {
  const router = useRouter()
  const params = useParams<{ eventId: string }>()
  const eventId = decodeURIComponent(params?.eventId || "")
  const { ready, authenticated, login } = usePrivy()
  const { authFetch, status } = useApp()

  const [phase, setPhase] = useState<Phase>("loading")
  const [view, setView] = useState<EventSurveyView | null>(null)
  const [answers, setAnswers] = useState<Record<string, EventSurveyAnswer>>({})
  const [formError, setFormError] = useState("")
  const [result, setResult] = useState<EventSurveySubmitResponse | null>(null)
  const [message, setMessage] = useState("")
  // Set only by a submit on this visit, so reopening an answered survey
  // doesn't bounce the person straight to their wallet.
  const [justSubmitted, setJustSubmitted] = useState(false)
  const loadedRef = useRef(false)

  const submit = async (submitAnswers: EventSurveyAnswer[]) => {
    setPhase("sending")
    setFormError("")
    try {
      const res = await authFetch(`/event-surveys/${encodeURIComponent(eventId)}/responses`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ answers: submitAnswers }),
      })
      if (!res.ok) {
        const text = (await res.text()) || "We couldn't save your answers. Please try again."
        setFormError(text.charAt(0).toUpperCase() + text.slice(1) + (text.endsWith(".") ? "" : "."))
        setPhase("form")
        return
      }
      setResult((await res.json()) as EventSurveySubmitResponse)
      setJustSubmitted(true)
      setPhase("done")
    } catch {
      setFormError("We couldn't reach SFLuv. Check your connection and try again.")
      setPhase("form")
    }
  }

  useEffect(() => {
    if (!ready) return
    if (!authenticated) {
      setPhase("need_login")
      return
    }
    if (status !== "authenticated") return
    if (loadedRef.current) return
    loadedRef.current = true

    const load = async () => {
      try {
        const res = await authFetch(`/event-surveys/${encodeURIComponent(eventId)}`)
        if (res.status === 404) {
          setPhase("none")
          return
        }
        if (!res.ok) {
          setMessage("We couldn't load this survey. Please try again.")
          setPhase("error")
          return
        }
        const loaded = (await res.json()) as EventSurveyView
        setView(loaded)
        if (loaded.status === "answered") {
          if (loaded.payout_state === "blocked" || loaded.payout_state === "failed") {
            // Answered before, bonus not yet sent: claiming it is the same
            // submit, and the backend keeps the original answers.
            void submit([])
            return
          }
          setResult({
            payout_state: loaded.payout_state || "none",
            bonus_sfluv: loaded.bonus_sfluv,
            message: "You've already answered this survey. Thanks for your feedback!",
          })
          setPhase("done")
          return
        }
        if (loaded.status === "closed") {
          setMessage("This survey has closed.")
          setPhase("error")
          return
        }
        setPhase("form")
      } catch {
        setMessage("We couldn't load this survey. Please try again.")
        setPhase("error")
      }
    }
    void load()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ready, authenticated, status, eventId])

  const walletPath = result?.wallet_address ? `/wallets/${result.wallet_address}` : "/wallets"
  // A paid (or still confirming) bonus: show the "+N" for a moment, then take
  // them to the wallet it went to, so they see it arrive. A bonus held or
  // refused for a W-9 stays on screen: that message says what to do next.
  const bonusOnItsWay = result?.payout_state === "paid" || result?.payout_state === "pending" || result?.payout_state === "none"
  useEffect(() => {
    if (phase !== "done" || !justSubmitted || !bonusOnItsWay) return
    const timer = setTimeout(() => router.replace(walletPath), 2500)
    return () => clearTimeout(timer)
  }, [phase, justSubmitted, bonusOnItsWay, walletPath, router])

  const setAnswer = (q: EventSurveyQuestion, patch: Partial<EventSurveyAnswer>) => {
    setAnswers((prev) => ({ ...prev, [q.id]: { ...prev[q.id], ...patch, question_id: q.id } }))
  }

  const onSubmit = () => {
    if (!view) return
    for (const [i, q] of view.questions.entries()) {
      const a = answers[q.id]
      const answered =
        a && (a.rating != null || (a.choice || "").length > 0 || (a.choices?.length ?? 0) > 0 || (a.text || "").trim().length > 0)
      if (q.required && !answered) {
        setFormError(`Question ${i + 1} needs an answer.`)
        return
      }
    }
    void submit(Object.values(answers))
  }

  const card = (children: React.ReactNode) => (
    <main className="flex min-h-screen items-start justify-center px-4 py-8 sm:items-center">
      <div className="mx-auto w-full max-w-md">
        <div className="rounded-lg border bg-card/95 p-5 shadow-sm">{children}</div>
      </div>
    </main>
  )

  if (phase === "loading" || phase === "sending") {
    return card(
      <div className="space-y-4 py-6 text-center">
        <div className="m-auto h-10 w-10 animate-spin rounded-full border-b-2 border-t-2 border-[#eb6c6c]" />
        <p className="text-sm text-muted-foreground">{phase === "sending" ? "Sending your answers…" : "Loading the survey…"}</p>
      </div>,
    )
  }

  if (phase === "need_login") {
    return card(
      <div className="text-center">
        <img src="/icon.png" alt="SFLUV" className="mx-auto h-14 w-14 object-contain" />
        <h1 className="mt-3 text-xl font-bold text-black dark:text-white">Event survey</h1>
        <p className="mt-2 text-sm text-muted-foreground">Sign in with the SFLuv account you redeemed your code with.</p>
        <Button className="mt-5 w-full bg-[#eb6c6c] hover:bg-[#d55c5c]" onClick={() => login()}>
          Sign in
        </Button>
      </div>,
    )
  }

  if (phase === "none" || phase === "error") {
    return card(
      <div className="text-center">
        <h1 className="text-xl font-bold text-black dark:text-white">
          {phase === "none" ? "No survey here" : "Event survey"}
        </h1>
        <p className="mt-2 text-sm text-muted-foreground">
          {phase === "none"
            ? "There's no survey for you on this event. Surveys are for people who redeemed the event's code with this account."
            : message}
        </p>
        <Button variant="outline" className="mt-5 w-full" onClick={() => router.replace("/wallets")}>
          Go to my wallet
        </Button>
      </div>,
    )
  }

  if (phase === "done" && result) {
    const good = result.payout_state === "paid" || result.payout_state === "none" || result.payout_state === "pending"
    return card(
      <div className="text-center">
        <div className="text-4xl">{good ? "🎉" : "📝"}</div>
        <h1 className="mt-2 text-xl font-bold text-black dark:text-white">
          {result.payout_state === "paid" && result.bonus_sfluv > 0 ? `+${result.bonus_sfluv} SFLUV` : "Thank you!"}
        </h1>
        <p className="mt-2 text-sm text-muted-foreground">{result.message}</p>
        {justSubmitted && bonusOnItsWay && (
          <p className="mt-3 text-xs text-muted-foreground">Taking you to your wallet…</p>
        )}
        <Button className="mt-5 w-full" onClick={() => router.replace(walletPath)}>
          Go to my wallet
        </Button>
      </div>,
    )
  }

  if (!view) return null

  return card(
    <div>
      <p className="text-xs font-medium uppercase tracking-wide text-muted-foreground">Event survey</p>
      <h1 className="mt-1 text-xl font-bold text-black dark:text-white">{view.event_title}</h1>
      {view.intro && <p className="mt-2 whitespace-pre-line text-sm text-muted-foreground">{view.intro}</p>}
      {view.bonus_sfluv > 0 && (
        <p className="mt-3 rounded-md bg-[#fff7f7] px-3 py-2 text-sm text-[#b23c3c] dark:bg-[#3a1f1f] dark:text-[#ffb4a8]">
          Answer to get {view.bonus_sfluv} SFLUV.
        </p>
      )}

      <div className="mt-5 space-y-6">
        {view.questions.map((q, i) => (
          <fieldset key={q.id} className="space-y-2">
            <legend className="text-sm font-semibold text-foreground">
              {i + 1}. {q.prompt}
              {!q.required && <span className="ml-1 font-normal text-muted-foreground">(optional)</span>}
            </legend>
            {q.kind === "rating" && (
              <div className="space-y-1">
              <div className="grid gap-2" style={{ gridTemplateColumns: `repeat(${ratingMax(q)}, minmax(0, 1fr))` }}>
                {Array.from({ length: ratingMax(q) }, (_, i) => i + 1).map((n) => {
                  const selected = answers[q.id]?.rating === n
                  return (
                    <button
                      key={n}
                      type="button"
                      aria-pressed={selected}
                      onClick={() => setAnswer(q, { rating: n })}
                      className={`h-12 rounded-md border text-lg font-semibold transition ${
                        selected
                          ? "border-[#eb6c6c] bg-[#eb6c6c] text-white"
                          : "border-border bg-background text-foreground hover:border-[#eb6c6c]/60"
                      }`}
                    >
                      {n}
                    </button>
                  )
                })}
              </div>
              <div className="flex justify-between text-xs text-muted-foreground">
                <span>1 = poor</span>
                <span>{ratingMax(q)} = great</span>
              </div>
              </div>
            )}
            {q.kind === "choice" && (
              <div className="space-y-2">
                {(q.options || []).map((option) => {
                  const selected = answers[q.id]?.choice === option
                  return (
                    <button
                      key={option}
                      type="button"
                      aria-pressed={selected}
                      onClick={() => setAnswer(q, { choice: option })}
                      className={`block min-h-11 w-full rounded-md border px-3 py-2 text-left text-sm transition ${
                        selected
                          ? "border-[#eb6c6c] bg-[#fff7f7] font-semibold text-foreground dark:bg-[#3a1f1f]"
                          : "border-border bg-background text-foreground hover:border-[#eb6c6c]/60"
                      }`}
                    >
                      {option}
                    </button>
                  )
                })}
              </div>
            )}
            {q.kind === "multi" && (
              <div className="space-y-2">
                <p className="text-xs text-muted-foreground">Pick all that apply.</p>
                {(q.options || []).map((option) => {
                  const picked = answers[q.id]?.choices ?? []
                  const selected = picked.includes(option)
                  return (
                    <button
                      key={option}
                      type="button"
                      role="checkbox"
                      aria-checked={selected}
                      onClick={() =>
                        setAnswer(q, {
                          // Kept in the survey's option order, whatever order they're tapped in.
                          choices: (q.options || []).filter((o) => (o === option ? !selected : picked.includes(o))),
                        })
                      }
                      className={`flex min-h-11 w-full items-center gap-2 rounded-md border px-3 py-2 text-left text-sm transition ${
                        selected
                          ? "border-[#eb6c6c] bg-[#fff7f7] font-semibold text-foreground dark:bg-[#3a1f1f]"
                          : "border-border bg-background text-foreground hover:border-[#eb6c6c]/60"
                      }`}
                    >
                      <span
                        aria-hidden
                        className={`flex h-4 w-4 shrink-0 items-center justify-center rounded-sm border text-[10px] leading-none ${
                          selected ? "border-[#eb6c6c] bg-[#eb6c6c] text-white" : "border-muted-foreground/50"
                        }`}
                      >
                        {selected ? "✓" : ""}
                      </span>
                      {option}
                    </button>
                  )
                })}
              </div>
            )}
            {q.kind === "text" && (
              <Textarea
                rows={3}
                maxLength={1000}
                value={answers[q.id]?.text || ""}
                onChange={(e) => setAnswer(q, { text: e.target.value })}
                placeholder="Your answer"
              />
            )}
          </fieldset>
        ))}
      </div>

      {formError && <p className="mt-4 text-sm text-[#b42318] dark:text-[#ffb4a8]">{formError}</p>}
      <Button className="mt-6 w-full bg-[#eb6c6c] hover:bg-[#d55c5c]" onClick={onSubmit}>
        Send{view.bonus_sfluv > 0 ? ` and get ${view.bonus_sfluv} SFLUV` : ""}
      </Button>
    </div>,
  )
}
