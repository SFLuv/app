"use client"

import { useCallback, useEffect, useMemo, useState } from "react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Checkbox } from "@/components/ui/checkbox"
import { InfoTip } from "@/components/ui/info-tip"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { ArrowDownToLine, CheckCircle2, ExternalLink, Landmark, Loader2, RefreshCw, ShieldCheck } from "lucide-react"
import { formatUnits, parseUnits, type Address } from "viem"
import { useToast } from "@/hooks/use-toast"
import { UnwrapDetailModal } from "@/components/merchant/unwrap-detail-modal"
import { useApp } from "@/context/AppProvider"
import { useChainConfig } from "@/context/ChainConfigProvider"
import type { AuthedLocation } from "@/types/location"
import type { AppWallet, TxState } from "@/lib/wallets/wallets"
import { openPlaidLink, PlaidExitError } from "@/lib/bridge/plaid"
import {
  kybStatusLabel,
  unwrapStatusLabel,
  type MerchantBankAccount,
  type MerchantPayoutStatusResponse,
  type ProvisionResponse,
  type Unwrap,
} from "@/types/merchant-payout"

interface LocationPayoutCardProps {
  location: AuthedLocation
  /** Called after an unwrap lands, so a host page can refresh balances it owns. */
  onUnwrapped?: () => void | Promise<void>
}

// LocationPayoutCard is the "Bank & Unwrap" section of a location's settings.
//
// The merchant sees three states in order — verify the business, connect a
// bank, unwrap — and never a crypto address. The destination is provisioned by
// the backend from Bridge the moment a bank is linked, so there is nothing for
// them to type and nothing to get wrong. An unwrap is two transactions signed
// by the location's own wallet: the SFLUV is unwrapped into that wallet, then
// its USDC is sent to the bank address. Tips, if the location has a tipping
// wallet, can go in the same go, the same way, from that wallet.
// Thrown when the connection is waiting on the merchant to sign Bridge's terms.
// Not a failure — like a Plaid exit, it means the flow paused on the person.
// Thrown once the failure has already been shown to the merchant, so the catch
// below does not report the same thing twice.
class HandledConnectionError extends Error {
  constructor() {
    super("handled")
    this.name = "HandledConnectionError"
  }
}

class PendingTermsError extends Error {
  constructor() {
    super("Waiting on terms of service acceptance")
    this.name = "PendingTermsError"
  }
}

export function LocationPayoutCard({ location, onUnwrapped }: LocationPayoutCardProps) {
  const { user, wallets, authFetch } = useApp()
  const chainConfig = useChainConfig()
  const { toast } = useToast()

  const [status, setStatus] = useState<MerchantPayoutStatusResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState<"" | "kyb" | "plaid" | "provision" | "bank" | "unwrap">("")
  // Set when Bridge says the terms are outstanding, so the card can offer them
  // even if the browser refused to open the tab for us.
  const [tosUrl, setTosUrl] = useState<string | null>(null)
  const [tosOpen, setTosOpen] = useState(false)
  // Bridge's verification link, kept on the card once fetched so the merchant
  // can reach the form even when the browser refused the tab.
  const [kybLink, setKybLink] = useState<{ url: string; opened: boolean } | null>(null)
  const [unwrapDetail, setUnwrapDetail] = useState<Unwrap | null>(null)

  const [amountInput, setAmountInput] = useState("")
  const [includeTips, setIncludeTips] = useState(false)
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [tillBalance, setTillBalance] = useState<bigint | null>(null)
  const [tipBalance, setTipBalance] = useState<bigint | null>(null)
  // USDC sitting in the location's wallets: an unwrap whose second step, the
  // transfer to the bank address, hasn't gone through.
  const [tillHeld, setTillHeld] = useState<bigint | null>(null)
  const [tipHeld, setTipHeld] = useState<bigint | null>(null)

  const payToAddress = (location.pay_to_address || "").trim()
  const tipToAddress = (location.tip_to_address || "").trim()

  const tillWallet = useMemo<AppWallet | undefined>(
    () => wallets.find((w) => w.type === "smartwallet" && w.address?.toLowerCase() === payToAddress.toLowerCase()),
    [wallets, payToAddress],
  )
  const tipWallet = useMemo<AppWallet | undefined>(
    () =>
      tipToAddress && tipToAddress.toLowerCase() !== payToAddress.toLowerCase()
        ? wallets.find((w) => w.type === "smartwallet" && w.address?.toLowerCase() === tipToAddress.toLowerCase())
        : undefined,
    [wallets, tipToAddress, payToAddress],
  )

  const loadStatus = useCallback(async () => {
    try {
      const res = await authFetch("/merchant/payout/status")
      if (!res.ok) throw new Error(`status ${res.status}`)
      const body = (await res.json()) as MerchantPayoutStatusResponse
      setStatus(body)
      return body
    } catch (error) {
      console.error("merchant payout status", error)
      return null
    } finally {
      setLoading(false)
    }
  }, [authFetch])

  // Bridge creates the bank record a few seconds after the Plaid exchange, and
  // the status endpoint re-reads it from Bridge on every call. Without this the
  // card falls back to "Connect bank account" while the record is in flight,
  // which reads as a failed connection and sends the merchant back through
  // Plaid — creating a second bank record for the same account.
  const waitForBank = useCallback(async () => {
    for (let attempt = 0; attempt < 10; attempt++) {
      await new Promise((resolve) => setTimeout(resolve, 3000))
      const body = await loadStatus()
      if ((body?.bank_accounts?.length ?? 0) > 0) return true
    }
    return false
  }, [loadStatus])

  useEffect(() => {
    void loadStatus()
  }, [loadStatus])

  useEffect(() => {
    let cancelled = false
    const read = async () => {
      if (tillWallet) {
        const b = await tillWallet.getBalance(chainConfig.tokenAddress as Address)
        if (!cancelled) setTillBalance(b)
        const usdc = await tillWallet.getUnderlyingToken()
        const held = usdc ? await tillWallet.getBalance(usdc) : null
        if (!cancelled) setTillHeld(held)
      }
      if (tipWallet) {
        const b = await tipWallet.getBalance(chainConfig.tokenAddress as Address)
        if (!cancelled) setTipBalance(b)
        const usdc = await tipWallet.getUnderlyingToken()
        const held = usdc ? await tipWallet.getBalance(usdc) : null
        if (!cancelled) setTipHeld(held)
      }
    }
    void read()
    return () => {
      cancelled = true
    }
  }, [tillWallet, tipWallet, chainConfig.tokenAddress, status])

  // The location's monthly allowance, read from the same eligibility check the
  // Unwrap button uses. Probing with the smallest possible amount returns the
  // last unwrap date and the follow-up minimum whether or not it is "allowed"
  // (a refusal is a 403 that still carries both).
  const [allowance, setAllowance] = useState<{ lastUnwrapAt: Date | null; minimum: bigint | null } | null>(null)
  useEffect(() => {
    const address = tillWallet?.address
    if (!address) return
    let cancelled = false
    const read = async () => {
      try {
        const res = await authFetch("/unwrap/eligibility", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ wallet_address: address, amount_wei: "1", location_id: location.id }),
        })
        const body = (await res.json().catch(() => null)) as
          | { last_unwrap_at?: string; minimum_followup_amount_wei?: string }
          | null
        if (cancelled || !body?.minimum_followup_amount_wei) return
        setAllowance({
          lastUnwrapAt: body.last_unwrap_at ? new Date(body.last_unwrap_at) : null,
          minimum: BigInt(body.minimum_followup_amount_wei),
        })
      } catch (error) {
        console.error("unwrap allowance", error)
      }
    }
    void read()
    return () => {
      cancelled = true
    }
  }, [authFetch, tillWallet?.address, location.id, status])

  if (user?.isMerchant !== true) return null

  const profile = status?.profile ?? null
  const kyb = kybStatusLabel(profile?.kyb_status)
  // Bridge reports terms separately from verification, and a business can be
  // approved with terms still outstanding — which blocks attaching a bank.
  const termsPending = Boolean(profile?.bridge_customer_id) && (profile?.tos_status ?? "") !== "" && profile?.tos_status !== "approved"
  const banks: MerchantBankAccount[] = status?.bank_accounts ?? []
  const liquidation = status?.locations.find((l) => Number(l.location_id) === Number(location.id)) ?? null
  const currentBank = liquidation
    ? banks.find((b) => b.bridge_external_account_id === liquidation.bridge_external_account_id) ?? null
    : null
  const recentUnwraps = (status?.unwraps ?? []).filter((u) => Number(u.location_id) === Number(location.id)).slice(0, 5)

  const fmt = (wei: bigint | null | undefined) =>
    wei === null || wei === undefined ? "—" : `${Number(formatUnits(wei, chainConfig.tokenDecimals)).toLocaleString(undefined, { maximumFractionDigits: 2 })} ${chainConfig.tokenSymbol}`
  // USDC in dollars. The token takes its decimals from USDC, its underlying
  // token, so the same figure formats both.
  const fmtUSD = (units: bigint) =>
    `$${Number(formatUnits(units, chainConfig.tokenDecimals)).toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`
  const heldTotal = (tillHeld ?? 0n) + (tipWallet ? tipHeld ?? 0n : 0n)

  // --- actions ---------------------------------------------------------------

  // The tab is opened on the click itself and sent to Bridge once the link
  // arrives. Opening it after the request instead leaves it to the browser
  // whether the click still counts, and Safari can silently refuse.
  const startKYB = async () => {
    // No "noopener": it makes window.open return null, which hides a blocked
    // tab. Clearing opener gives Bridge's page no handle on this one either.
    const tab = window.open("", "_blank")
    if (tab) {
      tab.opener = null
      tab.document.title = "Opening verification…"
      tab.document.body.textContent = "Opening verification…"
      tab.document.body.style.font = "16px system-ui, sans-serif"
      tab.document.body.style.padding = "32px"
    }
    setKybLink(null)
    setBusy("kyb")
    try {
      const res = await authFetch("/merchant/payout/kyb-link", { method: "POST" })
      const body = (await res.json().catch(() => ({}))) as { url?: string; error?: string }
      if (!res.ok || !body.url) throw new Error(body.error || "Could not start verification")
      const opened = tab !== null && !tab.closed
      if (opened) tab.location.replace(body.url)
      setKybLink({ url: body.url, opened })
      if (opened) {
        toast({ title: "Verification opened in a new tab", description: "Come back here when you're done — this page will update.", variant: "info" })
      }
    } catch (error) {
      tab?.close()
      toast({ title: "Couldn't start verification", description: error instanceof Error ? error.message : undefined, variant: "destructive" })
    } finally {
      setBusy("")
    }
  }

  // Ask for a link token, surfacing the terms of service when that is what is
  // standing in the way.
  //
  // Bridge refuses to attach a bank to a business that has not accepted its
  // terms, and it refuses at the very last step — after the merchant has already
  // logged into their bank through Plaid. So the terms are put in front of them
  // first, and the connection continues by itself once they are signed.
  const requestLinkToken = async (): Promise<string> => {
    const res = await authFetch("/merchant/payout/plaid/link-token", { method: "POST" })
    const body = (await res.json().catch(() => ({}))) as { link_token?: string; error?: string; tos_url?: string }
    if (res.ok && body.link_token) return body.link_token
    if (!body.tos_url) throw new Error(body.error || "Could not start the bank connection")

    // Ask in our own words, in a modal, with the terms one click away. Opening
    // Bridge's page unannounced reads as the app throwing the merchant at a
    // third party mid-flow, and a popup blocker turns that into nothing at all.
    setTosUrl(body.tos_url)
    setTosOpen(true)
    throw new PendingTermsError()
  }

  // Terms are their own gate, separate from verification, so they get their own
  // way in — a merchant should be able to clear them from the verification step
  // rather than discovering them when a bank connection fails at the last step.
  const openTermsModal = async () => {
    setBusy("kyb")
    try {
      const res = await authFetch("/merchant/payout/tos-link", { method: "POST" })
      const body = (await res.json().catch(() => ({}))) as { url?: string; tos_status?: string; error?: string }
      if (!res.ok) throw new Error(body.error || "Could not open the terms")
      if (!body.url) {
        // Already accepted — say so and refresh, rather than showing a modal
        // asking for something that is done.
        toast({ title: "Terms already accepted", description: "You're all set — you can connect a bank account.", variant: "info" })
        await loadStatus()
        return
      }
      setTosUrl(body.url)
      setTosOpen(true)
    } catch (error) {
      toast({ title: "Couldn't open the terms", description: error instanceof Error ? error.message : undefined, variant: "destructive" })
    } finally {
      setBusy("")
    }
  }

  const connectBank = async () => {
    setBusy("plaid")
    try {
      const linkToken = await requestLinkToken()
      const tokenBody = { link_token: linkToken }

      const { publicToken } = await openPlaidLink(tokenBody.link_token)

      const exchangeRes = await authFetch("/merchant/payout/plaid/exchange", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          link_token: tokenBody.link_token,
          public_token: publicToken,
          // This card's location is the one connecting a bank. Without it the
          // exchange links the bank to the business and attaches it to nothing,
          // which reads as a failed connection.
          location_id: location.id,
        }),
      })
      const exchangeBody = (await exchangeRes.json().catch(() => ({}))) as ProvisionResponse & {
        error?: string
        detail?: string
        tos_url?: string
        bank_connected?: boolean
      }
      if (!exchangeRes.ok) {
        // Terms are answerable, so answer them rather than reporting a failure.
        if (exchangeBody.tos_url) {
          setTosUrl(exchangeBody.tos_url)
          setTosOpen(true)
          throw new PendingTermsError()
        }
        // Show the reason, not just the outcome. `detail` is the banking
        // partner's own words — the thing that used to live only in a server log.
        toast({
          title: "Bank connection failed",
          description: [exchangeBody.error, exchangeBody.detail].filter(Boolean).join(" "),
          variant: "destructive",
        })
        // Bridge may still be creating the account: a rejected exchange is not
        // proof that nothing happened, so keep watching before giving up.
        const appeared = await waitForBank()
        if (appeared) {
          toast({
            title: "Bank connected after all",
            description: "Your bank came through. Finish setting up this location's payouts below.",
          })
          return
        }
        throw new HandledConnectionError()
      }

      // Bridge creates the bank record asynchronously, so a 200 is not proof it
      // exists yet. Say which of the two happened instead of always claiming
      // the payout address is ready.
      toast({
        title: exchangeBody.bank_connected ? "Bank connected" : "Bank submitted",
        description: exchangeBody.message,
      })
      await loadStatus()
      if (!exchangeBody.bank_connected) {
        // Keep the spinner on while Bridge catches up, so the card does not
        // offer "Connect bank account" again for an account already linked.
        const appeared = await waitForBank()
        if (!appeared) {
          toast({
            title: "Still waiting on your bank",
            description: "Your bank was submitted but hasn't come back yet. Refresh in a minute — don't reconnect, it's already on its way.",
            variant: "warning",
          })
        }
      }
    } catch (error) {
      if (error instanceof PlaidExitError) return
      // Waiting on the terms is not a failure — the card shows the button.
      if (error instanceof PendingTermsError) return
      if (error instanceof HandledConnectionError) return
      toast({ title: "Bank connection failed", description: error instanceof Error ? error.message : undefined, variant: "destructive" })
    } finally {
      setBusy("")
    }
  }

  const finishSetup = async () => {
    setBusy("provision")
    try {
      // Scoped to THIS location. Setting up one shop no longer routes every
      // other shop's takings to the same bank — a second location asks for its
      // own bank even when it is the same account.
      const res = await authFetch("/merchant/payout/provision", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ location_id: location.id }),
      })
      const body = (await res.json().catch(() => ({}))) as ProvisionResponse & { error?: string }
      if (!res.ok) throw new Error(body.error || "Setup could not be completed")
      if (body.message) toast({ title: body.message })
      await loadStatus()
    } catch (error) {
      toast({ title: "Setup failed", description: error instanceof Error ? error.message : undefined, variant: "destructive" })
    } finally {
      setBusy("")
    }
  }

  const changeBank = async (externalAccountId: string) => {
    if (!externalAccountId || externalAccountId === liquidation?.bridge_external_account_id) return
    setBusy("bank")
    try {
      const res = await authFetch(`/locations/${location.id}/payout-bank`, {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ bridge_external_account_id: externalAccountId }),
      })
      const body = (await res.json().catch(() => ({}))) as { error?: string }
      if (!res.ok) throw new Error(body.error || "Could not change the payout bank")
      toast({ title: "Payout bank updated" })
      await loadStatus()
    } catch (error) {
      toast({ title: "Couldn't change bank", description: error instanceof Error ? error.message : undefined, variant: "destructive" })
    } finally {
      setBusy("")
    }
  }

  const parsedAmount = (() => {
    try {
      const v = parseUnits(amountInput || "0", chainConfig.tokenDecimals)
      return v > 0n ? v : null
    } catch {
      return null
    }
  })()

  const openConfirm = async () => {
    if (!tillWallet || !liquidation || !parsedAmount || !tillWallet.address) return
    if (tillBalance !== null && parsedAmount > tillBalance) {
      toast({ title: "Not enough SFLUV in this location's wallet", variant: "destructive" })
      return
    }
    setBusy("unwrap")
    try {
      // Sweeping the till and its tips is one redemption against the
      // location's monthly allowance, so the check is on what leaves in
      // total — not on the till alone, which would let a merchant pass a
      // small till amount and then send the tips as a second redemption.
      const sweepingTips = includeTips && tipBalance !== null && tipBalance > 0n
      const redemptionTotal = parsedAmount + (sweepingTips ? (tipBalance as bigint) : 0n)
      const res = await authFetch("/unwrap/eligibility", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          wallet_address: tillWallet.address,
          amount_wei: redemptionTotal.toString(),
          location_id: location.id,
        }),
      })
      if (!res.ok) {
        const body = (await res.json().catch(() => ({}))) as { reason?: string }
        toast({ title: "Can't unwrap right now", description: body.reason || "This wallet is not eligible to unwrap.", variant: "destructive" })
        return
      }
      setConfirmOpen(true)
    } finally {
      setBusy("")
    }
  }

  const record = async (wallet: AppWallet, role: "payment" | "tipping", amount: bigint, receipt: TxState) => {
    if (!wallet.address || !liquidation) return
    // The bundler's hash is the user operation's, not the transaction's, and
    // is missing altogether when the transfer landed but its answer was lost.
    // Prefer the real one so the ledger and explorer links line up with what
    // Bridge sees; the sweep can still reconcile by amount and time if this
    // lookup comes back empty.
    const txHash = (await wallet.findUnwrapTxHash(liquidation.address as Address, amount)) ?? receipt.hash
    if (!txHash) {
      console.error("unwrap landed but neither its transaction nor its operation hash is known", { wallet: wallet.address, amount })
    }
    await authFetch("/unwrap/record", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        wallet_address: wallet.address,
        tx_hash: txHash,
        amount_wei: amount.toString(),
        destination_address: liquidation.address,
        location_id: location.id,
        wallet_role: role,
      }),
    })
  }

  const bankLabel = currentBank ? `${currentBank.bank_name} ····${currentBank.last_4}` : "your bank"

  const executeUnwrap = async () => {
    if (!tillWallet || !liquidation || !parsedAmount) return
    setBusy("unwrap")
    setConfirmOpen(false)
    try {
      const to = liquidation.address as Address
      const tillReceipt = await tillWallet.cashOut(parsedAmount, to)
      if (!tillReceipt || tillReceipt.error) {
        if (tillReceipt?.held) {
          // The SFLUV is unwrapped; only the transfer to the bank is missing.
          // That is a pause, not a loss, and the card offers to finish it.
          toast({
            title: "Unwrapped, not sent yet",
            description: `${fmt(parsedAmount)} was unwrapped, but sending it to ${bankLabel} didn't go through: ${tillReceipt.error}. Use "Send to bank" below to finish.`,
            variant: "destructive",
          })
          return
        }
        throw new Error(tillReceipt?.error || "The unwrap transaction could not be submitted")
      }
      await record(tillWallet, "payment", parsedAmount, tillReceipt)

      let tipsNote = ""
      if (includeTips && tipWallet && tipBalance && tipBalance > 0n) {
        const tipReceipt = await tipWallet.cashOut(tipBalance, to)
        if (!tipReceipt || tipReceipt.error) {
          tipsNote = tipReceipt?.held
            ? ` Tips were unwrapped but not sent yet: use "Send to bank" below to finish.`
            : ` Tips were not unwrapped: ${tipReceipt?.error || "transaction failed"}.`
        } else {
          await record(tipWallet, "tipping", tipBalance, tipReceipt)
          tipsNote = ` Tips (${fmt(tipBalance)}) are on their way too.`
        }
      }

      toast({
        title: "Unwrap submitted",
        description: `${fmt(parsedAmount)} is on its way to ${bankLabel}. Expect it in 1–2 business days.${tipsNote}`,
      })
      setAmountInput("")
      setIncludeTips(false)
    } catch (error) {
      toast({ title: "Unwrap failed", description: error instanceof Error ? error.message : undefined, variant: "destructive" })
    } finally {
      setBusy("")
      // Re-read whatever happened, a partial unwrap included: the balances
      // follow the status.
      await loadStatus()
      await onUnwrapped?.()
    }
  }

  // sendHeld finishes unwraps whose USDC is still in the location's wallets,
  // sending it on to the bank address and recording it like any other unwrap.
  const sendHeld = async () => {
    if (!liquidation) return
    setBusy("unwrap")
    const to = liquidation.address as Address
    const legs: Array<[AppWallet | undefined, "payment" | "tipping", bigint | null]> = [
      [tillWallet, "payment", tillHeld],
      [tipWallet, "tipping", tipHeld],
    ]
    let sent = 0n
    try {
      for (const [wallet, role, held] of legs) {
        if (!wallet || !held || held <= 0n) continue
        const receipt = await wallet.finishCashOut(held, to)
        if (!receipt || receipt.error) {
          throw new Error(receipt?.error || "The transfer could not be submitted")
        }
        await record(wallet, role, held, receipt)
        sent += held
      }
      toast({ title: "Sent to your bank", description: `${fmtUSD(sent)} is on its way to ${bankLabel}. Expect it in 1–2 business days.` })
    } catch (error) {
      toast({
        title: sent > 0n ? `Sent ${fmtUSD(sent)}, but not the rest` : "Couldn't send it",
        description: error instanceof Error ? error.message : undefined,
        variant: "destructive",
      })
    } finally {
      setBusy("")
      await loadStatus()
      await onUnwrapped?.()
    }
  }

  // --- render ------------------------------------------------------------------

  const header = (
    <div className="flex items-start justify-between gap-3">
      <div>
        <h3 className="flex items-center gap-2 text-sm font-semibold text-black dark:text-white">
          <Landmark className="h-4 w-4" />
          Bank &amp; Unwrap
          <InfoTip>Unwrap this location&apos;s SFLuv straight to your business bank account.</InfoTip>
        </h3>
      </div>
      <Button type="button" size="icon" variant="ghost" onClick={() => void loadStatus()} aria-label="Refresh" disabled={loading}>
        <RefreshCw className={`h-4 w-4 ${loading ? "animate-spin" : ""}`} />
      </Button>
    </div>
  )

  // The terms dialog is reachable from every step before unwrapping (the
  // verification step's "Accept banking terms" button, and connectBank when
  // Bridge says terms are still pending), so every step's return renders it.
  // It used to live only in the final return, so opening it from an earlier
  // step set tosOpen with nothing on the page to show.
  const termsDialog = (
    <Dialog open={tosOpen} onOpenChange={setTosOpen}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Accept the banking terms</DialogTitle>
          <DialogDescription>
            Payouts run through Bridge, our banking partner. Before a bank account can be linked to{" "}
            {location.name || "this location"}, your business has to accept their terms of service. It only has to be done once.
          </DialogDescription>
        </DialogHeader>
        <div className="text-sm">
          {tosUrl && (
            <a
              href={tosUrl}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-2 underline underline-offset-4"
            >
              <ExternalLink className="h-4 w-4" />
              Read and accept the terms of service
            </a>
          )}
          <p className="mt-3 text-xs text-muted-foreground">
            {kyb.done
              ? "Opens in a new tab. Come back here once you've accepted and continue — we'll check with Bridge before sending you to your bank."
              : "Opens in a new tab. Come back here once you've accepted — your bank can be connected once Bridge verifies your business."}
          </p>
        </div>
        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => setTosOpen(false)} disabled={busy !== ""}>
            Not now
          </Button>
          <Button
            type="button"
            onClick={() => {
              setTosOpen(false)
              // Before verification there is no bank step to continue to, so
              // just re-read status to pick up the acceptance.
              void (kyb.done ? connectBank() : loadStatus())
            }}
            disabled={busy !== ""}
          >
            {busy === "plaid" ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : null}
            {kyb.done ? "I've accepted — continue" : "I've accepted"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )

  if (loading) {
    return (
      <div className="rounded-xl border bg-background/70 p-4">
        {header}
        <div className="mt-4 flex items-center gap-2 text-sm text-muted-foreground">
          <Loader2 className="h-4 w-4 animate-spin" /> Checking payout status…
        </div>
      </div>
    )
  }

  if (!status?.enabled) {
    return (
      <div className="rounded-xl border bg-background/70 p-4">
        {header}
        <p className="mt-4 rounded-lg border border-dashed px-3 py-4 text-sm text-muted-foreground">
          Bank payouts aren&apos;t available yet. Check back soon.
        </p>
      </div>
    )
  }

  // Step 1 — verify the business.
  if (!kyb.done) {
    // While Bridge reviews, or waits on owners to verify themselves by email,
    // there is nothing to fill in here. Bridge's hosted link for an existing
    // customer opens what looks like a blank copy of the whole form, and
    // resubmitting it can overwrite what they entered or restart the review, so
    // the button is withheld unless the business form itself needs more
    // (not_started, incomplete, awaiting_questionnaire).
    const underReview = profile?.kyb_status === "under_review"
    const awaitingOwners = profile?.kyb_status === "awaiting_ubo"
    return (
      <div className="rounded-xl border bg-background/70 p-4">
        {header}
        <div className="mt-4 space-y-3">
          <div className="flex flex-wrap items-center gap-2 text-sm">
            <ShieldCheck className="h-4 w-4 text-muted-foreground" />
            <span className="text-muted-foreground">Business verification:</span>
            <span className={`rounded-full border px-2 py-0.5 text-xs ${kyb.failed ? "border-red-300 text-red-600" : ""}`}>{kyb.label}</span>
          </div>
          {underReview ? (
            <p className="text-xs text-muted-foreground">
              Bridge, our banking partner, is reviewing your business. There&apos;s nothing more to fill in. They&apos;ll email you if
              they need anything else, and once you&apos;re approved (usually within a business day) this card moves on to connecting
              your bank.
            </p>
          ) : awaitingOwners ? (
            <p className="text-xs text-muted-foreground">
              Your business details are in. Bridge, our banking partner, has emailed each owner you listed a link to verify their own
              identity (a photo ID, sometimes a selfie). Once every owner has done that, Bridge reviews the business, usually within a
              business day. Check each owner&apos;s inbox, including spam, for an email from Bridge. There&apos;s nothing more to fill in
              here.
            </p>
          ) : (
            <p className="text-xs text-muted-foreground">
              A one-time verification with Bridge, our banking partner. It asks for your business details and an ID for the owner,
              and takes a few minutes. Approval usually comes within a business day.
            </p>
          )}
          {termsPending && (
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <span className="text-muted-foreground">Banking terms:</span>
              <span className="rounded-full border px-2 py-0.5 text-xs">Not accepted</span>
            </div>
          )}
          <div className="flex flex-wrap gap-2">
            {!underReview && !awaitingOwners && (
              <Button type="button" onClick={() => void startKYB()} disabled={busy !== ""}>
                {busy === "kyb" ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <ExternalLink className="mr-2 h-4 w-4" />}
                {profile?.bridge_customer_id ? "Continue verification" : "Verify your business"}
              </Button>
            )}
            {termsPending && (
              <Button type="button" variant="outline" onClick={() => void openTermsModal()} disabled={busy !== ""}>
                Accept banking terms
              </Button>
            )}
          </div>
          {kybLink && !underReview && !awaitingOwners && (
            <p className="text-sm" role="status">
              {kybLink.opened ? "Don't see the new tab? " : "Your browser didn't open the new tab. Use this link instead: "}
              <a
                href={kybLink.url}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-1 underline underline-offset-4"
              >
                <ExternalLink className="h-4 w-4" />
                Open verification
              </a>
            </p>
          )}
          {status.production === false && <p className="text-[11px] text-muted-foreground">Sandbox mode — no real bank activity.</p>}
        </div>
        {termsDialog}
      </div>
    )
  }

  // Step 2 — connect a bank.
  if (banks.length === 0) {
    return (
      <div className="rounded-xl border bg-background/70 p-4">
        {header}
        <div className="mt-4 space-y-3">
          <div className="flex items-center gap-2 text-sm">
            <CheckCircle2 className="h-4 w-4 text-green-600" />
            <span>Business verified</span>
          </div>
          <p className="text-xs text-muted-foreground">
            Connect the bank account you want payouts in. You&apos;ll log in to your bank securely through Plaid — we never see your account number.
          </p>
          <Button type="button" onClick={() => void connectBank()} disabled={busy !== ""}>
            {busy === "plaid" ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Landmark className="mr-2 h-4 w-4" />}
            Connect bank account
          </Button>
          {termsPending && (
            <button
              type="button"
              className="text-xs underline text-muted-foreground"
              onClick={() => void openTermsModal()}
              disabled={busy !== ""}
            >
              Banking terms still need accepting
            </button>
          )}
        </div>
        {termsDialog}
      </div>
    )
  }

  // Step 2b — bank linked but this location has no destination yet.
  if (!liquidation) {
    return (
      <div className="rounded-xl border bg-background/70 p-4">
        {header}
        <div className="mt-4 space-y-3">
          {/* Deliberately its own step even when the business already banks
              with us elsewhere. Payouts are attached per location, so a second
              shop names its bank rather than inheriting the first one's. */}
          <p className="text-sm text-muted-foreground">
            Your bank is connected. Payouts are set up per location — connect this one to finish.
          </p>
          <Button type="button" onClick={() => void finishSetup()} disabled={busy !== ""}>
            {busy === "provision" ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <CheckCircle2 className="mr-2 h-4 w-4" />}
            Finish payout setup
          </Button>
        </div>
        {termsDialog}
      </div>
    )
  }

  // Step 3 — unwrap.
  const canUnwrap = Boolean(tillWallet && parsedAmount && busy === "")

  // Where this location stands against its monthly allowance. Months are UTC on
  // the server, so the reset is shown in the merchant's own time (late afternoon
  // on the last day of the month in California).
  const allowanceNote = (() => {
    // SFLUV is 1:1 with USD, and merchants think about payouts in dollars.
    const minimumLabel = allowance?.minimum
      ? `$${Number(formatUnits(allowance.minimum, chainConfig.tokenDecimals)).toLocaleString(undefined, { maximumFractionDigits: 2 })}`
      : "$500"
    const tail = "Sweeping tips with the till counts as one unwrap. No fees are taken from your payout."
    if (!allowance) {
      return (
        <p className="text-xs text-muted-foreground">
          This location&apos;s first unwrap each month can be any amount; further unwraps in the same month must be at least{" "}
          {minimumLabel}. {tail}
        </p>
      )
    }
    const now = new Date()
    const last = allowance.lastUnwrapAt
    const unwrappedThisMonth =
      last !== null && last.getUTCFullYear() === now.getUTCFullYear() && last.getUTCMonth() === now.getUTCMonth()
    const nextReset = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() + 1, 1))
    const resetLabel = nextReset.toLocaleString(undefined, { month: "long", day: "numeric", hour: "numeric", minute: "2-digit" })
    return (
      <div className="space-y-1 rounded-lg border bg-muted/30 px-3 py-2 text-xs">
        <p className="font-medium text-black dark:text-white">
          {unwrappedThisMonth ? "You've already unwrapped this month" : "You haven't unwrapped yet this month"}
        </p>
        {unwrappedThisMonth && last ? (
          <p className="text-muted-foreground">
            Last unwrap: {last.toLocaleDateString(undefined, { month: "long", day: "numeric" })}. Your next unwrap of any
            amount opens on {resetLabel}. Until then, you can still unwrap if it&apos;s {minimumLabel} or more.
          </p>
        ) : (
          <p className="text-muted-foreground">
            Your next unwrap can be any amount. After that, further unwraps this month need to be at least {minimumLabel}.
          </p>
        )}
        <p className="text-muted-foreground">{tail}</p>
      </div>
    )
  })()
  return (
    <div className="rounded-xl border bg-background/70 p-4">
      {header}

      <div className="mt-4 grid gap-4 md:grid-cols-2">
        <div className="space-y-2">
          <Label className="text-xs text-muted-foreground">Payout bank</Label>
          {banks.length > 1 ? (
            <Select value={liquidation.bridge_external_account_id} onValueChange={(v) => void changeBank(v)} disabled={busy !== ""}>
              <SelectTrigger>
                <SelectValue placeholder="Choose a bank" />
              </SelectTrigger>
              <SelectContent>
                {banks.map((b) => (
                  <SelectItem key={b.bridge_external_account_id} value={b.bridge_external_account_id}>
                    {b.bank_name || "Bank"} ····{b.last_4}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          ) : (
            <p className="text-sm font-medium text-black dark:text-white">
              {currentBank ? `${currentBank.bank_name || "Bank"} ····${currentBank.last_4}` : "Connected"}
            </p>
          )}
          <button type="button" className="text-xs text-[#eb6c6c] hover:underline" onClick={() => void connectBank()} disabled={busy !== ""}>
            + Connect another bank
          </button>
        </div>

        <div className="space-y-2">
          <Label className="text-xs text-muted-foreground">Available to unwrap</Label>
          <p className="text-sm font-medium text-black dark:text-white">{fmt(tillBalance)}</p>
          {tipWallet && <p className="text-xs text-muted-foreground">Tips: {fmt(tipBalance)}</p>}
          {!tillWallet && <p className="text-xs text-red-600">This location&apos;s wallet isn&apos;t loaded in this session.</p>}
        </div>
      </div>

      {heldTotal > 0n && (
        <div className="mt-4 flex flex-col gap-2 rounded-lg border bg-muted/30 px-3 py-2 sm:flex-row sm:items-center sm:justify-between">
          <p className="text-xs text-muted-foreground">
            <span className="font-medium text-black dark:text-white">{fmtUSD(heldTotal)} is waiting to go to your bank.</span> It was
            unwrapped, but the transfer to {bankLabel} didn&apos;t go through.
          </p>
          <Button type="button" size="sm" className="shrink-0" onClick={() => void sendHeld()} disabled={busy !== ""}>
            {busy === "unwrap" ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Landmark className="mr-2 h-4 w-4" />}
            Send to bank
          </Button>
        </div>
      )}

      <div className="mt-4 space-y-3">
        <div className="space-y-1.5">
          <Label htmlFor={`unwrap-amount-${location.id}`}>Amount ({chainConfig.tokenSymbol})</Label>
          <div className="flex gap-2">
            <Input
              id={`unwrap-amount-${location.id}`}
              type="number"
              inputMode="decimal"
              min="0"
              placeholder="0.00"
              value={amountInput}
              onChange={(e) => setAmountInput(e.target.value)}
              disabled={busy !== ""}
            />
            <Button
              type="button"
              variant="outline"
              onClick={() => tillBalance !== null && setAmountInput(formatUnits(tillBalance, chainConfig.tokenDecimals))}
              disabled={busy !== "" || tillBalance === null || tillBalance === 0n}
            >
              Max
            </Button>
          </div>
          {allowanceNote}
        </div>

        {tipWallet && tipBalance !== null && tipBalance > 0n && (
          <label className="flex items-center gap-2 text-sm">
            <Checkbox checked={includeTips} onCheckedChange={(v) => setIncludeTips(v === true)} disabled={busy !== ""} />
            Also unwrap all tips ({fmt(tipBalance)})
          </label>
        )}

        <Button type="button" className="w-full sm:w-auto" onClick={() => void openConfirm()} disabled={!canUnwrap}>
          {busy === "unwrap" ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <ArrowDownToLine className="mr-2 h-4 w-4" />}
          Unwrap
        </Button>
      </div>

      {recentUnwraps.length > 0 && (
        <div className="mt-5 space-y-2">
          <p className="text-xs font-medium text-muted-foreground">Recent unwraps</p>
          <ul className="divide-y rounded-lg border">
            {recentUnwraps.map((u) => {
              const s = unwrapStatusLabel(u.status)
              return (
                <li key={u.id}>
                  {/* Clickable because the status pill is the beginning of the
                      question, not the answer: a merchant chasing a payout needs
                      which bank, which address, and a link they can open. */}
                  <button
                    type="button"
                    onClick={() => setUnwrapDetail(u)}
                    className="flex w-full items-center justify-between gap-3 px-3 py-2 text-left text-sm transition-colors hover:bg-muted/50"
                  >
                    <div className="min-w-0">
                      <p className="font-medium text-black dark:text-white">
                        {fmt(BigInt(u.amount_wei))}
                        {u.wallet_role === "tipping" && <span className="ml-1 text-xs text-muted-foreground">(tips)</span>}
                      </p>
                      <p className="text-xs text-muted-foreground">
                        {new Date(u.created_at).toLocaleDateString()}
                        {u.bank_last_4 ? ` · ····${u.bank_last_4}` : ""}
                      </p>
                    </div>
                    <span
                      className={`shrink-0 rounded-full border px-2 py-0.5 text-xs ${
                        s.tone === "ok" ? "border-green-300 text-green-700" : s.tone === "bad" ? "border-red-300 text-red-600" : ""
                      }`}
                    >
                      {s.label}
                    </span>
                  </button>
                </li>
              )
            })}
          </ul>
        </div>
      )}

      <UnwrapDetailModal
        open={Boolean(unwrapDetail)}
        onOpenChange={(open) => !open && setUnwrapDetail(null)}
        unwrap={unwrapDetail}
      />

      {termsDialog}

      <Dialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Unwrap {parsedAmount ? fmt(parsedAmount) : ""}?</DialogTitle>
            <DialogDescription>
              This converts SFLuv to US dollars and sends it to{" "}
              <span className="font-medium">{currentBank ? `${currentBank.bank_name || "your bank"} ····${currentBank.last_4}` : "your bank"}</span>.
              It usually arrives in 1–2 business days and can&apos;t be reversed.
              {includeTips && tipBalance ? ` Tips (${fmt(tipBalance)}) will be unwrapped in a second transaction.` : ""}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setConfirmOpen(false)}>
              Cancel
            </Button>
            <Button type="button" onClick={() => void executeUnwrap()}>
              Confirm unwrap
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
