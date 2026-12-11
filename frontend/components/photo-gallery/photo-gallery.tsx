"use client"

import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { Images, Loader2, Search } from "lucide-react"

import { PageHeader } from "@/components/page-header"
import { Button } from "@/components/ui/button"
import { InfoTip } from "@/components/ui/info-tip"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { useApp } from "@/context/AppProvider"
import { cn } from "@/lib/utils"
import type { GalleryPhoto, GallerySort, GallerySource, PhotoGalleryResponse } from "@/types/photo-gallery"
import { GALLERY_SOURCES, SOURCE_META, formatMonth } from "./gallery-shared"
import { PhotoTile } from "./photo-tile"
import { PhotoViewer } from "./photo-viewer"

const PAGE_SIZE = 60

const SORTS: Array<{ value: GallerySort; label: string }> = [
  { value: "newest", label: "Newest first" },
  { value: "oldest", label: "Oldest first" },
  { value: "source", label: "By source" },
]

/** A yyyy-mm-dd day's local midnight, in unix seconds; `nextDay` gives the midnight after it. */
function dayToUnix(day: string, nextDay = false) {
  const [year, month, date] = day.split("-").map(Number)
  if (!year || !month || !date) return 0
  return Math.floor(new Date(year, month - 1, date + (nextDay ? 1 : 0)).getTime() / 1000)
}

type Load =
  | { status: "loading" }
  | { status: "forbidden" }
  | { status: "error" }
  | { status: "ready"; photos: GalleryPhoto[]; total: number; hasMore: boolean; counts: PhotoGalleryResponse["counts"] }

/**
 * The photo gallery: every photo on the platform in a grid, newest first,
 * grouped by month (or by source, sorted that way). Filters narrow it by
 * source and upload date, and search matches what a photo belongs to and the
 * people connected to it. The server decides who may open it.
 */
export function PhotoGallery() {
  const { authFetch } = useApp()

  const [search, setSearch] = useState("")
  const [query, setQuery] = useState("")
  const [sources, setSources] = useState<GallerySource[]>([])
  const [from, setFrom] = useState("")
  const [to, setTo] = useState("")
  const [sort, setSort] = useState<GallerySort>("newest")

  const [load, setLoad] = useState<Load>({ status: "loading" })
  const [page, setPage] = useState(0)
  const [loadingMore, setLoadingMore] = useState(false)
  // A filter changed while photos were showing: keep them, dimmed, until the
  // new ones arrive, rather than flashing the skeleton on every keystroke.
  const [refreshing, setRefreshing] = useState(false)
  const [viewing, setViewing] = useState<number | null>(null)
  const request = useRef(0)

  // Search waits for typing to pause.
  useEffect(() => {
    const timer = window.setTimeout(() => setQuery(search.trim()), 300)
    return () => window.clearTimeout(timer)
  }, [search])

  const params = useMemo(() => {
    const p = new URLSearchParams()
    if (sources.length > 0) p.set("source", sources.join(","))
    if (from) p.set("from", String(dayToUnix(from)))
    if (to) p.set("to", String(dayToUnix(to, true)))
    if (query) p.set("q", query)
    p.set("sort", sort)
    p.set("count", String(PAGE_SIZE))
    return p.toString()
  }, [sources, from, to, query, sort])

  const fetchPage = useCallback(
    async (pageNumber: number) => {
      const id = ++request.current
      if (pageNumber === 0) {
        setLoadingMore(false)
        setRefreshing(true)
        setLoad((current) => (current.status === "ready" ? current : { status: "loading" }))
      } else {
        setLoadingMore(true)
      }
      try {
        const res = await authFetch(`/photo-gallery/photos?${params}&page=${pageNumber}`)
        if (id !== request.current) return
        if (res.status === 403) {
          setLoad({ status: "forbidden" })
          return
        }
        if (!res.ok) throw new Error(String(res.status))
        const body = (await res.json()) as PhotoGalleryResponse
        if (id !== request.current) return
        setPage(pageNumber)
        setLoad((current) => ({
          status: "ready",
          photos: pageNumber === 0 || current.status !== "ready" ? body.photos : [...current.photos, ...body.photos],
          total: body.total,
          hasMore: body.has_more,
          counts: body.counts,
        }))
      } catch {
        if (id !== request.current) return
        if (pageNumber === 0) setLoad({ status: "error" })
      } finally {
        if (id === request.current) {
          setLoadingMore(false)
          setRefreshing(false)
        }
      }
    },
    // authFetch changes identity on every render of the provider; the query is what matters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [params],
  )

  useEffect(() => {
    setViewing(null)
    void fetchPage(0)
  }, [fetchPage])

  const ready = load.status === "ready" ? load : null
  const loadMore = useCallback(() => {
    if (ready?.hasMore && !loadingMore) void fetchPage(page + 1)
  }, [ready?.hasMore, loadingMore, fetchPage, page])

  // The next page loads as the bottom of the grid comes near.
  const sentinel = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const element = sentinel.current
    if (!element || !ready?.hasMore) return
    const observer = new IntersectionObserver((entries) => entries.some((e) => e.isIntersecting) && loadMore(), {
      rootMargin: "600px 0px",
    })
    observer.observe(element)
    return () => observer.disconnect()
  }, [ready?.hasMore, loadMore])

  // Nearing the last loaded photo in the viewer loads the next page.
  const view = (index: number) => {
    setViewing(index)
    if (ready && index >= ready.photos.length - 3) loadMore()
  }

  const filtered = sources.length > 0 || Boolean(from) || Boolean(to) || Boolean(query)
  const clearFilters = () => {
    setSearch("")
    setQuery("")
    setSources([])
    setFrom("")
    setTo("")
  }
  const toggleSource = (source: GallerySource) =>
    setSources((current) => (current.includes(source) ? current.filter((s) => s !== source) : [...current, source]))

  const header = (
    <PageHeader
      title={
        <span className="inline-flex items-center gap-2">
          Photo Gallery
          <InfoTip label="About the photo gallery">
            Every photo on the platform: workflow proof of work, event cover photos and website galleries, merchant
            storefronts and Bulletin posts. Logos holds uploaded logos; Renderings holds app assets, like map icons
            and the website&apos;s own images. Photos sent in chat or email are never included.
          </InfoTip>
        </span>
      }
    />
  )

  if (load.status === "forbidden") {
    return (
      <div className="container mx-auto">
        {header}
        <p className="text-sm text-muted-foreground">
          The photo gallery is for SFLuv team members it has been granted to. Your organization&apos;s superadmin can
          grant it under Administrative permissions.
        </p>
      </div>
    )
  }

  return (
    <div className="container mx-auto flex flex-col gap-6">
      {header}

      <div className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <div className="relative min-w-[12rem] flex-1">
            <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              type="search"
              className="pl-9"
              placeholder="Search people, workflows, events, merchants, logos"
              aria-label="Search the photo gallery"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />
          </div>
          <Select value={sort} onValueChange={(value) => setSort(value as GallerySort)}>
            <SelectTrigger className="w-full sm:w-40" aria-label="Sort">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {SORTS.map((option) => (
                <SelectItem key={option.value} value={option.value}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <div className="flex w-full items-center gap-2 sm:w-auto">
            <label className="flex flex-1 items-center gap-2 text-sm text-muted-foreground sm:flex-none">
              From
              <Input type="date" className="w-full sm:w-40" value={from} max={to || undefined} onChange={(e) => setFrom(e.target.value)} />
            </label>
            <label className="flex flex-1 items-center gap-2 text-sm text-muted-foreground sm:flex-none">
              To
              <Input type="date" className="w-full sm:w-40" value={to} min={from || undefined} onChange={(e) => setTo(e.target.value)} />
            </label>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2" role="group" aria-label="Sources">
          <SourceToggle label="All" active={sources.length === 0} onClick={() => setSources([])} />
          {GALLERY_SOURCES.map((source) => (
            <SourceToggle
              key={source}
              label={SOURCE_META[source].plural}
              icon={SOURCE_META[source].icon}
              count={ready?.counts[source]}
              active={sources.includes(source)}
              onClick={() => toggleSource(source)}
            />
          ))}
          {ready ? (
            <span className="ml-auto flex items-center gap-3 text-sm text-muted-foreground">
              <span className="tabular-nums">
                {ready.total.toLocaleString()} {ready.total === 1 ? "photo" : "photos"}
              </span>
              {filtered ? (
                <Button variant="link" size="sm" className="h-auto px-0" onClick={clearFilters}>
                  Clear filters
                </Button>
              ) : null}
            </span>
          ) : null}
        </div>
      </div>

      {load.status === "loading" ? (
        <GallerySkeleton />
      ) : load.status === "error" ? (
        <div className="flex flex-wrap items-center gap-3">
          <p className="text-sm text-muted-foreground">The photo gallery couldn&apos;t be loaded.</p>
          <Button size="sm" variant="outline" onClick={() => void fetchPage(0)}>
            Retry
          </Button>
        </div>
      ) : load.photos.length === 0 ? (
        <div className="flex flex-col items-center gap-4 py-16 text-center">
          <span className="flex h-12 w-12 items-center justify-center rounded-full bg-header">
            <Images className="h-6 w-6 text-muted-foreground" aria-hidden />
          </span>
          <p className="text-lg font-semibold">{filtered ? "No photos match" : "No photos yet"}</p>
          {filtered ? (
            <Button variant="outline" onClick={clearFilters}>
              Clear filters
            </Button>
          ) : null}
        </div>
      ) : (
        <>
          <div
            aria-busy={refreshing}
            className={cn("motion-safe:transition-opacity motion-safe:duration-150", refreshing && "pointer-events-none opacity-60")}
          >
            <GalleryGroups photos={load.photos} sort={sort} onOpen={view} />
          </div>
          <div ref={sentinel} className="flex justify-center">
            {load.hasMore ? (
              <Button variant="outline" onClick={loadMore} disabled={loadingMore}>
                {loadingMore ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : null}
                Load more
              </Button>
            ) : null}
          </div>
        </>
      )}

      <PhotoViewer
        photos={ready?.photos ?? []}
        index={viewing}
        total={ready?.total ?? 0}
        onIndexChange={view}
        onClose={() => setViewing(null)}
      />
    </div>
  )
}

function SourceToggle({
  label,
  icon: Icon,
  count,
  active,
  onClick,
}: {
  label: string
  icon?: (typeof SOURCE_META)[GallerySource]["icon"]
  count?: number
  active: boolean
  onClick: () => void
}) {
  return (
    <button
      type="button"
      aria-pressed={active}
      onClick={onClick}
      className={cn(
        "inline-flex h-9 items-center gap-2 rounded-md border px-3 text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background",
        active
          ? "border-primary bg-primary text-primary-foreground"
          : "border-border bg-card/80 text-foreground hover:border-primary/40 hover:bg-primary/[0.07]",
      )}
    >
      {Icon ? <Icon className="h-4 w-4" aria-hidden /> : null}
      {label}
      {count !== undefined ? (
        <span className={cn("tabular-nums", active ? "text-primary-foreground/80" : "text-muted-foreground")}>
          {count.toLocaleString()}
        </span>
      ) : null}
    </button>
  )
}

const GRID = "grid grid-cols-3 gap-1 sm:grid-cols-4 sm:gap-2 md:grid-cols-5 lg:grid-cols-6 xl:grid-cols-7"

/** The grid, in runs under a heading: each month, or each source when sorted by source. */
function GalleryGroups({ photos, sort, onOpen }: { photos: GalleryPhoto[]; sort: GallerySort; onOpen: (index: number) => void }) {
  const groups = useMemo(() => {
    const runs: Array<{ heading: string; items: Array<{ photo: GalleryPhoto; index: number }> }> = []
    photos.forEach((photo, index) => {
      const heading = sort === "source" ? SOURCE_META[photo.source].plural : formatMonth(photo.taken_at)
      const last = runs[runs.length - 1]
      if (last && last.heading === heading) last.items.push({ photo, index })
      else runs.push({ heading, items: [{ photo, index }] })
    })
    return runs
  }, [photos, sort])

  return (
    <div className="flex flex-col gap-8">
      {groups.map((group) => (
        <section key={`${group.heading}-${group.items[0].index}`} className="flex flex-col gap-3">
          <h2 className="text-lg font-semibold">{group.heading}</h2>
          <div className={GRID}>
            {group.items.map(({ photo, index }) => (
              <PhotoTile key={photo.key} photo={photo} onOpen={() => onOpen(index)} />
            ))}
          </div>
        </section>
      ))}
    </div>
  )
}

function GallerySkeleton() {
  return (
    <div className="flex flex-col gap-3" aria-label="Loading photos" role="status">
      <Skeleton className="h-7 w-40" />
      <div className={GRID}>
        {Array.from({ length: 21 }).map((_, i) => (
          <Skeleton key={i} className="aspect-square w-full" />
        ))}
      </div>
    </div>
  )
}
