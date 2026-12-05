"use client"

import { createContext, useCallback, useContext, useMemo, useState, type ReactNode } from "react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"

import { useAuthFetch } from "@/components/admin/website/use-auth-fetch"

/**
 * The CRM's data layer: one fetcher every CRM screen goes through, and the
 * react-query client that caches what it returns.
 *
 * Two things live here so no screen has to remember them:
 *   - Errors carry the HTTP status and the server's message, so a screen can
 *     tell "you can't see this" from "something broke".
 *   - A warp. While a CRM admin is working as somebody else, every request
 *     carries the warp session in a header, and every cache key starts with
 *     whose CRM it is, so nothing cached as one person is shown as another.
 */

export class CrmError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message || `Request failed (${status})`)
    this.status = status
  }
}

export const WARP_HEADER = "X-CRM-Warp"
const WARP_STORAGE_KEY = "sfluv.crm.warp"

export interface WarpState {
  id: string
  targetId: string
  targetName: string
  expiresAt: string
}

interface CrmClientContextValue {
  warp: WarpState | null
  setWarp: (next: WarpState | null) => void
  /** Whose CRM the cache is holding: "self", or the warp session. */
  scope: string
}

const CrmClientContext = createContext<CrmClientContextValue>({ warp: null, setWarp: () => {}, scope: "self" })

function readStoredWarp(): WarpState | null {
  try {
    const raw = window.sessionStorage.getItem(WARP_STORAGE_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw) as WarpState
    if (!parsed?.id || new Date(parsed.expiresAt).getTime() <= Date.now()) return null
    return parsed
  } catch {
    return null
  }
}

function storeWarp(next: WarpState | null) {
  try {
    if (next) window.sessionStorage.setItem(WARP_STORAGE_KEY, JSON.stringify(next))
    else window.sessionStorage.removeItem(WARP_STORAGE_KEY)
  } catch {
    // Storage can be unavailable (private windows); the warp then lasts only
    // as long as this page, which is the safe direction.
  }
}

export function CrmClientProvider({ children }: { children: ReactNode }) {
  const [queryClient] = useState(
    () =>
      new QueryClient({
        defaultOptions: {
          queries: {
            staleTime: 30_000,
            refetchOnWindowFocus: false,
            retry: (count, error) => !(error instanceof CrmError && error.status < 500) && count < 2,
          },
        },
      }),
  )
  // Kept per tab, so a warp in one tab never leaks into another.
  const [warp, setWarpState] = useState<WarpState | null>(() => (typeof window === "undefined" ? null : readStoredWarp()))

  const setWarp = useCallback(
    (next: WarpState | null) => {
      storeWarp(next)
      setWarpState(next)
      queryClient.removeQueries({ queryKey: ["crm"] })
    },
    [queryClient],
  )

  const value = useMemo(() => ({ warp, setWarp, scope: warp ? `warp:${warp.id}` : "self" }), [warp, setWarp])

  return (
    <CrmClientContext.Provider value={value}>
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    </CrmClientContext.Provider>
  )
}

export function useCrmClient() {
  return useContext(CrmClientContext)
}

/** A cache key inside whose-CRM-this-is. */
export function useCrmKey() {
  const { scope } = useCrmClient()
  return useCallback((...parts: unknown[]) => ["crm", scope, ...parts], [scope])
}

// Any JSON-encodable body: plain objects and typed request interfaces alike.
type Json = object | null

/**
 * The fetcher. `crm.get("/crm/contacts")`, `crm.post(path, body)` and so on;
 * each resolves to the parsed JSON (or null for an empty body) and rejects
 * with a CrmError.
 */
export function useCrmApi() {
  const authFetch = useAuthFetch()
  const { warp, setWarp } = useCrmClient()

  const request = useCallback(
    async <T,>(method: string, path: string, body?: Json | FormData, init?: { raw?: boolean }): Promise<T> => {
      const headers: Record<string, string> = {}
      if (warp) headers[WARP_HEADER] = warp.id
      let payload: BodyInit | undefined
      if (body instanceof FormData) payload = body
      else if (body !== undefined) {
        headers["Content-Type"] = "application/json"
        payload = JSON.stringify(body)
      }
      const res = await authFetch(path, { method, headers, body: payload })
      if (!res.ok) {
        const text = (await res.text()).trim()
        // The warp ended under us (expired, or the admin lost CRM admin):
        // drop back to the admin's own CRM rather than fail every request.
        if (warp && res.status === 409 && text.startsWith("warp:")) setWarp(null)
        throw new CrmError(res.status, text.replace(/^warp:\s*/, ""))
      }
      if (init?.raw) return res as unknown as T
      const text = await res.text()
      return (text ? JSON.parse(text) : null) as T
    },
    [authFetch, warp, setWarp],
  )

  return useMemo(
    () => ({
      get: <T,>(path: string) => request<T>("GET", path),
      post: <T,>(path: string, body?: Json | FormData) => request<T>("POST", path, body ?? {}),
      put: <T,>(path: string, body?: Json) => request<T>("PUT", path, body ?? {}),
      patch: <T,>(path: string, body?: Json) => request<T>("PATCH", path, body ?? {}),
      del: <T,>(path: string) => request<T>("DELETE", path),
      raw: (path: string) => request<Response>("GET", path, undefined, { raw: true }),
    }),
    [request],
  )
}

/** Builds a query string, leaving out empty values. */
export function qs(params: Record<string, string | number | boolean | null | undefined | string[]>) {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === "") continue
    if (Array.isArray(value)) {
      for (const item of value) search.append(key, item)
      continue
    }
    search.set(key, String(value))
  }
  const text = search.toString()
  return text ? `?${text}` : ""
}
