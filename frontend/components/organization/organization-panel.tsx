"use client"

import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import Link from "next/link"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Badge } from "@/components/ui/badge"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { InfoTip } from "@/components/ui/info-tip"
import { ArrowUpRight, Award, Crown, LogOut, Pencil, Upload } from "lucide-react"
import { useToast } from "@/hooks/use-toast"
import { useApp } from "@/context/AppProvider"
import { LogoCropModal } from "./logo-crop-modal"
import { formatCredentialLabel } from "@/lib/credential-labels"
import { cn } from "@/lib/utils"
import type { OrgMemberEndpoints, OrganizationView, OrgRoleType } from "@/types/organization"
import { MemberDirectory } from "@/components/organization/member-directory"
import { OrganizationSettingsCard } from "./organization-settings-card"
import { organizationPanels } from "@/lib/organization-panels"

const roleLabels: Record<OrgRoleType, string> = {
  affiliate: "Affiliate",
  proposer: "Proposer",
  supervisor: "Supervisor",
  issuer: "Issuer",
}

/**
 * The organization's panels, the same ones the sidebar lists under My
 * Organization and by the same rules (lib/organization-panels), so every panel
 * reachable from the sidebar is reachable from here too.
 *
 * Each panel is one tile that opens it anywhere it's clicked: its name is a
 * link stretched over the whole tile. What the panel is for sits in an InfoTip
 * layered above that link, since a tooltip can't sit inside one.
 */
function PanelsCard({ issuerScopes, beside }: { issuerScopes?: string[]; beside?: boolean }) {
  const { user } = useApp()
  const panels = organizationPanels(user)
  if (panels.length === 0) return null
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-lg text-black dark:text-white">
          Panels
          <InfoTip>Where the work of this organization&apos;s roles gets done.</InfoTip>
        </CardTitle>
      </CardHeader>
      <CardContent className={cn("grid gap-3", beside ? "sm:grid-cols-2 lg:grid-cols-1" : "sm:grid-cols-2")}>
        {panels.map((panel) => {
          const Icon = panel.icon
          return (
            <div
              key={panel.path}
              className="group relative flex flex-col gap-3 rounded-lg border p-4 transition-colors focus-within:ring-2 focus-within:ring-ring hover:border-primary/40 hover:bg-primary/[0.04]"
            >
              <div className="flex items-center gap-3">
                <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
                  <Icon className="h-4 w-4" aria-hidden />
                </span>
                <Link
                  href={panel.path}
                  className="min-w-0 flex-1 truncate text-sm font-semibold text-black outline-none after:absolute after:inset-0 after:rounded-lg dark:text-white"
                >
                  {panel.title}
                </Link>
                <InfoTip className="relative z-10" label={`About the ${panel.title}`}>
                  {panel.description}
                </InfoTip>
                <ArrowUpRight className="h-4 w-4 shrink-0 text-muted-foreground transition-colors group-hover:text-primary" aria-hidden />
              </div>
              {panel.role === "issuer" && (issuerScopes?.length ?? 0) > 0 && (
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="flex items-center gap-1 text-xs text-muted-foreground">
                    <Award className="h-3.5 w-3.5" /> Issuable:
                  </span>
                  {issuerScopes!.map((scope) => (
                    <Badge key={scope} variant="secondary">
                      {formatCredentialLabel(scope)}
                    </Badge>
                  ))}
                </div>
              )}
            </div>
          )
        })}
      </CardContent>
    </Card>
  )
}

export function OrganizationPanel() {
  const { authFetch, user } = useApp()
  const { toast } = useToast()
  const [view, setView] = useState<OrganizationView | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)

  const [editingName, setEditingName] = useState(false)
  const [nameDraft, setNameDraft] = useState("")
  const [requestRole, setRequestRole] = useState<OrgRoleType | "">("")
  const [requestEmail, setRequestEmail] = useState("")
  const [cropOpen, setCropOpen] = useState(false)
  const [cropSrc, setCropSrc] = useState<string | null>(null)
  const [leaveOpen, setLeaveOpen] = useState(false)
  const [transferTarget, setTransferTarget] = useState<{ user_id: string; name: string } | null>(null)
  const fileInputRef = useRef<HTMLInputElement>(null)

  const isAdmin = view?.my_role === "admin" || view?.my_role === "superadmin"
  const isSuperadmin = view?.my_role === "superadmin"

  // The loading placeholder is first-load-only; later loads (after any action,
  // or a background refresh) swap data in place so the panel never flashes or
  // resets scroll — hasLoaded gates the placeholder, not each fetch.
  const [hasLoaded, setHasLoaded] = useState(false)
  const load = useCallback(async () => {
    try {
      const res = await authFetch("/organizations/mine")
      // Only a definitive 404 means "no organization" — clear the view. A
      // transient error must NOT blank an already-loaded panel to the empty
      // state (that would flash "No organization yet" on a background reload
      // after any member action), so keep the prior view on failure.
      if (res.status === 404) {
        setView(null)
        return
      }
      if (!res.ok) throw new Error()
      setView((await res.json()) as OrganizationView)
    } catch {
      // keep prior view; transient failure shouldn't drop the org
    } finally {
      setHasLoaded(true)
      setLoading(false)
    }
  }, [authFetch])

  useEffect(() => {
    void load()
  }, [load])

  const act = async (fn: () => Promise<Response>, okMessage: string) => {
    setBusy(true)
    try {
      const res = await fn()
      if (!res.ok) {
        const text = await res.text()
        toast({ title: "Something went wrong", description: text || "Please try again.", variant: "destructive" })
        return false
      }
      toast({ title: okMessage })
      await load()
      return true
    } catch {
      toast({ title: "Something went wrong", description: "Please try again.", variant: "destructive" })
      return false
    } finally {
      setBusy(false)
    }
  }

  const saveName = () =>
    act(
      () => authFetch("/organizations/mine/name", { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name: nameDraft }) }),
      "Organization name updated",
    ).then((ok) => ok && setEditingName(false))

  const saveLogo = (dataUrl: string) =>
    act(
      () => authFetch("/organizations/mine/logo", { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ logo: dataUrl }) }),
      "Organization logo updated",
    )

  /**
   * Where the member surfaces write. Named rather than inlined because the
   * same modals are mounted by the admin panel against a partner organization,
   * and the only difference between the two is this object.
   */
  const ownOrgEndpoints: OrgMemberEndpoints = useMemo(
    () => ({
      permissions: "/organizations/mine/permissions",
      role: "/organizations/mine/members/role",
      invites: "/organizations/mine/invites",
      removeMember: (userId: string) => `/organizations/mine/members/${encodeURIComponent(userId)}`,
    }),
    [],
  )

  const confirmTransferSuperadmin = () => {
    const userId = transferTarget?.user_id
    setTransferTarget(null)
    if (!userId) return
    void act(
      () => authFetch("/organizations/mine/transfer-superadmin", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ user_id: userId }) }),
      "Superadmin transferred",
    )
  }

  const confirmLeaveOrg = () => {
    setLeaveOpen(false)
    void act(() => authFetch("/organizations/mine/leave", { method: "POST" }), "You left the organization")
  }

  const submitRoleRequest = () => {
    if (!requestRole) return
    void act(
      () =>
        authFetch("/organizations/mine/roles/request", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ role_type: requestRole, email: requestEmail }),
        }),
      "Role requested",
    ).then((ok) => {
      if (ok) {
        setRequestRole("")
        setRequestEmail("")
      }
    })
  }

  const onLogoFile = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0]
    e.target.value = ""
    if (!file) return
    const reader = new FileReader()
    reader.onload = () => {
      setCropSrc(reader.result as string)
      setCropOpen(true)
    }
    reader.readAsDataURL(file)
  }

  if (loading && !hasLoaded) {
    return <p className="py-8 text-center text-sm text-muted-foreground">Loading organization…</p>
  }

  if (!view) {
    return (
      <div className="space-y-6">
        <Card>
          <CardHeader>
            <CardTitle className="text-black dark:text-white">No organization yet</CardTitle>
            <CardDescription>
              Request an affiliate, proposer, supervisor, or issuer role to create your organization — or accept an email invite
              from an existing one.
            </CardDescription>
          </CardHeader>
        </Card>
        {/* Platform admins open these panels without an organization. */}
        <PanelsCard />
      </div>
    )
  }

  const org = view.organization
  const approvedRoles = view.roles.filter((r) => r.status === "approved")
  const pendingRoles = view.roles.filter((r) => r.status === "pending")
  const requestableRoles = (Object.keys(roleLabels) as OrgRoleType[]).filter(
    (rt) => !view.roles.some((r) => r.role_type === rt && r.status !== "rejected"),
  )
  // Panels and the role request sit side by side on a computer when both show.
  const hasPanels = organizationPanels(user).length > 0
  const canRequest = requestableRoles.length > 0
  const needsEmail = requestRole === "proposer" || requestRole === "supervisor" || requestRole === "issuer"

  return (
    <div className="space-y-6">
      {/* Org identity */}
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-4">
              <div className="relative">
                <Avatar className="h-16 w-16 rounded-lg">
                  <AvatarImage src={org.logo || undefined} alt={org.name} className="object-cover" />
                  <AvatarFallback className="rounded-lg bg-primary text-xl text-primary-foreground">
                    {org.name.split(" ").filter(Boolean).slice(0, 2).map((n) => n[0]).join("")}
                  </AvatarFallback>
                </Avatar>
                {isAdmin && (
                  <button
                    className="absolute -bottom-1 -right-1 rounded-full border bg-background p-1 shadow-sm hover:bg-muted"
                    onClick={() => fileInputRef.current?.click()}
                    title="Upload logo"
                  >
                    <Upload className="h-3.5 w-3.5" />
                  </button>
                )}
                <input ref={fileInputRef} type="file" accept="image/*" className="hidden" onChange={onLogoFile} />
              </div>
              <div>
                {editingName ? (
                  <div className="flex items-center gap-2">
                    <Input value={nameDraft} onChange={(e) => setNameDraft(e.target.value)} className="h-9 w-56" />
                    <Button size="sm" className="bg-primary hover:bg-primary/90" onClick={() => void saveName()} disabled={busy}>
                      Save
                    </Button>
                    <Button size="sm" variant="outline" onClick={() => setEditingName(false)}>Cancel</Button>
                  </div>
                ) : (
                  <div className="flex items-center gap-2">
                    <CardTitle className="text-black dark:text-white">{org.name}</CardTitle>
                    {isAdmin && (
                      <Button variant="ghost" size="icon" className="h-7 w-7" onClick={() => { setNameDraft(org.name); setEditingName(true) }}>
                        <Pencil className="h-3.5 w-3.5" />
                      </Button>
                    )}
                  </div>
                )}
                <div className="mt-1 flex flex-wrap items-center gap-2">
                  <Badge variant="outline" className="capitalize">{view.my_role}</Badge>
                  {approvedRoles.map((r) => (
                    <Badge key={r.role_type} className="bg-green-100 text-green-800 dark:bg-green-900/40 dark:text-green-200">
                      {roleLabels[r.role_type]}
                    </Badge>
                  ))}
                  {pendingRoles.map((r) => (
                    <Badge key={r.role_type} variant="outline" className="text-yellow-700 dark:text-yellow-300">
                      {roleLabels[r.role_type]} pending
                    </Badge>
                  ))}
                </div>
              </div>
            </div>
            <Button variant="outline" className="text-red-600 hover:bg-red-50 dark:hover:bg-red-950/30" onClick={() => setLeaveOpen(true)} disabled={busy}>
              <LogOut className="mr-2 h-4 w-4" />
              Leave organization
            </Button>
          </div>
        </CardHeader>
      </Card>

      <OrganizationSettingsCard org={org} canEdit={isAdmin} onSaved={() => void load()} />

      {(hasPanels || canRequest) && (
        <div className={cn("grid items-start gap-6", hasPanels && canRequest && "lg:grid-cols-2")}>
          <PanelsCard issuerScopes={view.issuer_scopes} beside={canRequest} />

          {canRequest && (
            <Card>
              <CardHeader>
                <CardTitle className="flex items-center gap-2 text-lg text-black dark:text-white">
                  Request a role
                  <InfoTip>Ask for another platform role for this organization. An admin reviews each request.</InfoTip>
                </CardTitle>
              </CardHeader>
              <CardContent className="space-y-4">
                <div className="space-y-1.5">
                  <Label htmlFor="org-request-role">Role</Label>
                  <Select value={requestRole} onValueChange={(v) => setRequestRole(v as OrgRoleType)}>
                    <SelectTrigger id="org-request-role">
                      <SelectValue placeholder="Select role" />
                    </SelectTrigger>
                    <SelectContent>
                      {requestableRoles.map((rt) => (
                        <SelectItem key={rt} value={rt}>{roleLabels[rt]}</SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
                {needsEmail && (
                  <div className="space-y-1.5">
                    <Label htmlFor="org-request-email">Notification email</Label>
                    <Input
                      id="org-request-email"
                      type="email"
                      placeholder="you@example.org"
                      value={requestEmail}
                      onChange={(e) => setRequestEmail(e.target.value)}
                    />
                  </div>
                )}
                <Button disabled={busy || !requestRole || (needsEmail && !requestEmail.trim())} onClick={submitRoleRequest}>
                  Submit request
                </Button>
              </CardContent>
            </Card>
          )}
        </div>
      )}

      <MemberDirectory
        members={view.members}
        invites={view.invites ?? []}
        endpoints={ownOrgEndpoints}
        canManage={isAdmin}
        // Only a superadmin changes who is an admin: an admin promoting
        // another admin, or demoting one, is the organization's own hierarchy
        // and not theirs to rearrange.
        canEditRoles={isSuperadmin}
        // In SFLuv an admin holds every administrative and CRM permission, so
        // inviting one is making one: the superadmin's call, as above.
        canInviteAdmin={isSuperadmin || !org.is_house}
        currentUserId={user?.id}
        onTransferSuperadmin={(member) =>
          setTransferTarget({
            user_id: member.user_id,
            name: member.contact_name || member.contact_email || member.user_id,
          })
        }
        administrativeEndpoint="/organizations/mine/permissions/administrative"
        crmEndpoint="/organizations/mine/permissions/crm"
        onChanged={() => void load()}
      />

      <LogoCropModal open={cropOpen} onOpenChange={setCropOpen} src={cropSrc} onCropped={(dataUrl) => void saveLogo(dataUrl)} />

      <Dialog open={leaveOpen} onOpenChange={setLeaveOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Leave {org.name}?</DialogTitle>
            <DialogDescription>
              You will lose access to this organization's roles and tools. An admin will need to re-invite you to rejoin.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter className="gap-2 sm:gap-2">
            <Button variant="outline" onClick={() => setLeaveOpen(false)} disabled={busy}>
              Cancel
            </Button>
            <Button
              className="bg-red-600 text-white hover:bg-red-700"
              onClick={confirmLeaveOrg}
              disabled={busy}
            >
              <LogOut className="mr-2 h-4 w-4" />
              Leave organization
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={transferTarget != null} onOpenChange={(open) => !open && setTransferTarget(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Transfer superadmin?</DialogTitle>
            <DialogDescription>
              {transferTarget?.name} will become the organization's superadmin, and you will be demoted to admin. This
              cannot be undone without the new superadmin transferring it back.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter className="gap-2 sm:gap-2">
            <Button variant="outline" onClick={() => setTransferTarget(null)} disabled={busy}>
              Cancel
            </Button>
            <Button onClick={confirmTransferSuperadmin} disabled={busy}>
              <Crown className="mr-2 h-4 w-4" />
              Transfer superadmin
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
