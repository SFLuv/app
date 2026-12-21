"use client";

import type React from "react";

import { useEffect, useRef, useState } from "react";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { InfoTip } from "@/components/ui/info-tip";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { Card, CardContent } from "@/components/ui/card";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import {
  Send,
  AlertTriangle,
  CheckCircle,
  X,
  Copy,
  ArrowLeft,
  Camera,
  ImageUp,
  ChevronDown,
  ChevronUp,
} from "lucide-react";
import { useToast } from "@/hooks/use-toast";
import { useApp } from "@/context/AppProvider";
import { AppWallet } from "@/lib/wallets/wallets";
import { Address, Hash, parseUnits } from "viem";
import { useContacts } from "@/context/ContactsProvider";
import ContactOrAddressInput from "../contacts/contact-or-address-input";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import {
  extractEthereumAddressFromPayload,
  extractMerchantSendFromPayload,
  extractRedeemParamsFromPayload,
} from "@/lib/qr/payload";
import jsQR from "jsqr";
import { useChainConfig } from "@/context/ChainConfigProvider";

type SendFlowMode = "manual" | "scan";
type SendStep =
  | "form"
  | "confirm"
  | "sending"
  | "success"
  | "tip_sending"
  | "tip_success"
  | "error";
type SendErrorSource =
  | "w9_preflight"
  | "wallet_submission"
  | "tip_submission"
  | null;

const SEND_ERROR_SOURCE_LABELS: Record<Exclude<SendErrorSource, null>, string> =
  {
    w9_preflight: "W9 preflight (/admin/w9/precheck)",
    wallet_submission: "Wallet transaction submission (wallet.send)",
    tip_submission: "Tip transaction submission (wallet.send)",
  };

type WalletLookupResponse = {
  found?: boolean;
  user_id?: string;
  is_merchant?: boolean;
  merchant_name?: string;
  wallet_name?: string;
  address?: string;
  matched_primary_wallet?: boolean;
  matched_payment_wallet?: boolean;
  pay_to_address?: string;
  tip_to_address?: string;
};

type TipPromptState = {
  merchantName: string;
  tipToAddress: string;
  amount: string;
};

interface SendCryptoModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  wallet: AppWallet;
  balance: number;
  defaultFlow?: SendFlowMode;
  defaultRecipient?: string;
  defaultTipTo?: string;
}

export function SendCryptoModal({
  open,
  onOpenChange,
  wallet,
  balance,
  defaultFlow = "manual",
  defaultRecipient,
  defaultTipTo,
}: SendCryptoModalProps) {
  const [step, setStep] = useState<SendStep>("form");
  const [flowMode, setFlowMode] = useState<SendFlowMode>(defaultFlow);
  const [hash, setHash] = useState<Hash | null>(null);
  const [copied, setCopied] = useState<boolean>(false);
  const [w9Email, setW9Email] = useState<string | null>(null);
  const [w9Reason, setW9Reason] = useState<"w9_required" | "w9_pending" | null>(
    null,
  );
  const [w9Year, setW9Year] = useState<number | null>(null);
  const [w9EmailInput, setW9EmailInput] = useState<string>("");
  const [w9Submitting, setW9Submitting] = useState<boolean>(false);
  const [errorSource, setErrorSource] = useState<SendErrorSource>(null);
  const [formData, setFormData] = useState({
    recipient: defaultRecipient ?? "",
    amount: "",
    memo: "",
  });
  const [error, setError] = useState("");
  const [scanError, setScanError] = useState<string>("");
  const [scannerRunning, setScannerRunning] = useState<boolean>(false);
  const [scannerSupported, setScannerSupported] = useState<boolean>(true);
  const [photoScanLoading, setPhotoScanLoading] = useState<boolean>(false);
  const [scanInstruction, setScanInstruction] = useState<string>(
    "Point your camera at a QR code.",
  );
  const [showScanMoreOptions, setShowScanMoreOptions] =
    useState<boolean>(false);
  const [processingDetectedQr, setProcessingDetectedQr] =
    useState<boolean>(false);
  const [recipientMerchantName, setRecipientMerchantName] =
    useState<string>("");
  const [recipientIsMerchant, setRecipientIsMerchant] =
    useState<boolean>(false);
  const [recipientMatchedPaymentWallet, setRecipientMatchedPaymentWallet] =
    useState<boolean>(false);
  const [recipientTipToAddress, setRecipientTipToAddress] =
    useState<string>("");
  const [linkProvidedTipTo, setLinkProvidedTipTo] = useState<string>(
    defaultTipTo ?? "",
  );
  const [linkProvidedMerchantName, setLinkProvidedMerchantName] =
    useState<string>("");
  const [tipPrompt, setTipPrompt] = useState<TipPromptState | null>(null);
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const streamRef = useRef<MediaStream | null>(null);
  const scanIntervalRef = useRef<ReturnType<typeof setInterval> | null>(null);
  const scanLockedRef = useRef<boolean>(false);
  const isDetectingRef = useRef<boolean>(false);
  const router = useRouter();
  const pathname = usePathname();
  const pageSearchParams = useSearchParams();
  const { toast } = useToast();
  const { contacts } = useContacts();
  const { user, authFetch } = useApp();
  const chainConfig = useChainConfig();
  const tokenDecimals = chainConfig.tokenDecimals;
  const tokenSymbol = chainConfig.tokenSymbol;

  const isValidEmail = (email: string) =>
    /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email);

  const clearError = () => {
    setError("");
    setErrorSource(null);
  };

  const setErrorFromSource = (source: SendErrorSource, message: string) => {
    setErrorSource(source);
    setError(message);
  };

  const getUnknownErrorMessage = (err: unknown) => {
    if (err instanceof Error && err.message.trim()) return err.message.trim();
    if (typeof err === "string" && err.trim()) return err.trim();
    return "Unknown error.";
  };

  // Read from the digits typed, never multiplied as a number: 2.01 * 10 ** 6 is
  // 2009999.9999999998, which is not a whole number of base units. A number
  // field also accepts "1e2", which parseUnits does not.
  const toAmountWei = (amountValue: string) => {
    const typed = amountValue.trim();
    return parseUnits(
      /e/i.test(typed) ? Number(typed).toFixed(tokenDecimals) : typed,
      tokenDecimals,
    );
  };

  const resolveTipPrompt = (): TipPromptState | null => {
    const normalizedRecipient = normalizedRecipientAddress(formData.recipient);
    if (!normalizedRecipient) return null;

    // Prefer the tipTo provided by a scanned/pasted payment link or by the
    // /redirect handoff: those are an explicit instruction from the merchant
    // and don't depend on the recipient being registered in our DB. Fall back
    // to the merchant-lookup result for users entering an address manually.
    let tipSource: string | null = null;
    let merchantNameSource = "";

    const normalizedLinkTip = normalizedRecipientAddress(linkProvidedTipTo);
    if (normalizedLinkTip) {
      tipSource = normalizedLinkTip;
      merchantNameSource =
        linkProvidedMerchantName || recipientMerchantName || "";
    } else if (recipientIsMerchant && recipientMatchedPaymentWallet) {
      const normalizedLookupTip = normalizedRecipientAddress(
        recipientTipToAddress,
      );
      if (normalizedLookupTip) {
        tipSource = normalizedLookupTip;
        merchantNameSource = recipientMerchantName;
      }
    }

    if (!tipSource) return null;
    if (tipSource.toLowerCase() === normalizedRecipient.toLowerCase()) {
      return null;
    }

    return {
      merchantName: merchantNameSource || "this merchant",
      tipToAddress: tipSource,
      amount: "",
    };
  };

  const saveTransactionMemo = async (txHash: string) => {
    const memo = formData.memo.trim();
    if (!memo) return;

    try {
      const res = await authFetch("/transactions/memo", {
        method: "POST",
        // Mobile sends this; authFetch does not add it. The Go handler decodes
        // either way, but the two clients should post identically.
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          tx_hash: txHash,
          chain_id: chainConfig.chainId,
          memo,
        }),
      });
      if (!res.ok) {
        throw new Error("Failed to save transaction memo.");
      }
    } catch (memoError) {
      console.error(memoError);
      toast({
        title: "Memo Not Saved",
        description: "The transfer was sent, but the memo could not be saved.",
        variant: "destructive",
      });
    }
  };

  const stopScanner = () => {
    if (scanIntervalRef.current) {
      clearInterval(scanIntervalRef.current);
      scanIntervalRef.current = null;
    }
    if (streamRef.current) {
      for (const track of streamRef.current.getTracks()) {
        track.stop();
      }
      streamRef.current = null;
    }
    if (videoRef.current) {
      videoRef.current.srcObject = null;
    }
    setScannerRunning(false);
    isDetectingRef.current = false;
  };

  const processScannedPayload = async (rawValue: string) => {
    const value = rawValue.trim();
    if (!value || scanLockedRef.current) return;
    scanLockedRef.current = true;
    setProcessingDetectedQr(true);
    setScanError("");
    clearError();

    try {
      const redeemParams = extractRedeemParamsFromPayload(value);
      if (redeemParams) {
        const nextParams = new URLSearchParams(redeemParams.toString());
        nextParams.set("webWallet", "1");
        nextParams.set("source", "wallet");
        const currentSearch = pageSearchParams.toString();
        const returnTo = currentSearch
          ? `${pathname}?${currentSearch}`
          : pathname;
        nextParams.set("returnTo", returnTo);
        stopScanner();
        toast({
          title: "Redeem Code Detected",
          description: "Redirecting to redeem flow...",
          variant: "info",
        });
        handleClose();
        router.push(`/faucet/redeem?${nextParams.toString()}`);
        return;
      }

      const merchantSend = extractMerchantSendFromPayload(value);
      if (merchantSend) {
        setFormData((prev) => ({ ...prev, recipient: merchantSend.to }));
        setLinkProvidedTipTo(merchantSend.tipTo || "");
        setLinkProvidedMerchantName("");
        setScanInstruction("Payment link found. Opening payment details...");
        stopScanner();
        setStep("confirm");
        scanLockedRef.current = false;
        return;
      }

      const recipientAddress = extractEthereumAddressFromPayload(value);
      if (!recipientAddress) {
        setScanError(
          "Unsupported QR code. Scan a wallet address, CitizenWallet link, or faucet redeem code.",
        );
        scanLockedRef.current = false;
        return;
      }

      setFormData((prev) => ({ ...prev, recipient: recipientAddress }));
      setLinkProvidedTipTo("");
      setLinkProvidedMerchantName("");
      setScanInstruction("Address found. Opening payment details...");
      stopScanner();
      setStep("confirm");
      scanLockedRef.current = false;
    } finally {
      setProcessingDetectedQr(false);
    }
  };

  const detectFromSource = async (source: ImageBitmapSource) => {
    const barcodeDetector = (window as any)?.BarcodeDetector;
    if (barcodeDetector) {
      const detector = new barcodeDetector({ formats: ["qr_code"] });
      const codes = await detector.detect(source);
      if (codes && codes.length > 0 && codes[0]?.rawValue) {
        await processScannedPayload(codes[0].rawValue);
        return;
      }
    }

    const width =
      source instanceof HTMLVideoElement
        ? source.videoWidth || source.clientWidth
        : ((source as { width?: number }).width ?? 0);
    const height =
      source instanceof HTMLVideoElement
        ? source.videoHeight || source.clientHeight
        : ((source as { height?: number }).height ?? 0);

    if (!width || !height) {
      throw new Error("No QR code detected. Try again.");
    }

    const canvas = document.createElement("canvas");
    canvas.width = width;
    canvas.height = height;
    const ctx = canvas.getContext("2d", { willReadFrequently: true });
    if (!ctx) {
      throw new Error("No QR code detected. Try again.");
    }

    ctx.drawImage(source as CanvasImageSource, 0, 0, width, height);
    const imageData = ctx.getImageData(0, 0, width, height);
    const decoded = jsQR(imageData.data, width, height, {
      inversionAttempts: "attemptBoth",
    });
    if (!decoded?.data) {
      throw new Error("No QR code detected. Try again.");
    }

    await processScannedPayload(decoded.data);
  };

  const startScanner = async () => {
    if (scannerRunning || streamRef.current) return;
    setScanError("");
    setScannerSupported(true);
    setScanInstruction("Point your camera at a QR code.");
    scanLockedRef.current = false;

    if (!navigator?.mediaDevices?.getUserMedia) {
      setScannerSupported(false);
      setScanError(
        "Camera access is not supported in this browser. Switch to manual flow.",
      );
      return;
    }

    try {
      const stream = await navigator.mediaDevices.getUserMedia({
        video: {
          facingMode: { ideal: "environment" },
        },
      });

      streamRef.current = stream;
      if (videoRef.current) {
        videoRef.current.srcObject = stream;
        await videoRef.current.play();
      }

      setScannerRunning(true);
      scanIntervalRef.current = setInterval(async () => {
        if (
          !videoRef.current ||
          isDetectingRef.current ||
          scanLockedRef.current
        )
          return;
        isDetectingRef.current = true;
        try {
          await detectFromSource(videoRef.current);
        } catch {
          // Keep scanning until a valid payload is detected.
        } finally {
          isDetectingRef.current = false;
        }
      }, 600);
    } catch {
      setScanError("Camera permission denied or unavailable.");
      setScannerSupported(false);
      stopScanner();
    }
  };

  const handlePhotoScan = async (file: File) => {
    setPhotoScanLoading(true);
    setScanError("");
    try {
      const bitmap = await createImageBitmap(file);
      try {
        await detectFromSource(bitmap);
      } finally {
        bitmap.close();
      }
    } catch (err) {
      const message =
        err instanceof Error
          ? err.message
          : "Unable to read QR from selected photo.";
      setScanError(message);
    } finally {
      setPhotoScanLoading(false);
    }
  };

  const switchFlow = (nextFlow: SendFlowMode) => {
    if (nextFlow === flowMode) return;
    setFlowMode(nextFlow);
    clearError();
    setScanError("");
    setProcessingDetectedQr(false);
    setShowScanMoreOptions(false);
    if (nextFlow === "manual") {
      stopScanner();
    } else {
      setFormData((prev) => ({ ...prev, recipient: "" }));
    }
  };

  const normalizedRecipientAddress = (rawValue: string): string | null => {
    return extractEthereumAddressFromPayload(rawValue);
  };

  const openPhotoPicker = () => {
    fileInputRef.current?.click();
  };

  const handlePhotoInputChange = async (
    event: React.ChangeEvent<HTMLInputElement>,
  ) => {
    const file = event.target.files?.[0];
    if (!file) return;
    await handlePhotoScan(file);
    event.target.value = "";
  };

  const executeSend = async ({
    recipient,
    amount,
    memo,
    onSuccess,
    successToast,
    failureMessage = "Transaction failed. Please try again.",
  }: {
    recipient: string;
    amount: string;
    memo?: string;
    onSuccess: (receiptHash: Hash) => void | Promise<void>;
    successToast: string;
    failureMessage?: string;
  }) => {
    try {
      const amountWei = toAmountWei(amount);
      const receipt = await wallet.send(amountWei, recipient as Address);

      if (!receipt) {
        setStep("error");
        setErrorFromSource(
          "wallet_submission",
          "wallet.send returned null before submitting a transaction. The wallet may not be initialized or ready.",
        );
        return;
      }

      if (receipt.hash) {
        if (memo?.trim()) {
          await saveTransactionMemo(receipt.hash);
        }
        setHash(receipt.hash as Hash);
        toast({
          title: "Transaction Sent",
          description: successToast,
        });
        await onSuccess(receipt.hash as Hash);
        return;
      }

      setStep("error");
      setErrorFromSource(
        "wallet_submission",
        receipt.error
          ? `wallet.send returned an error: ${receipt.error}`
          : `wallet.send returned without a transaction hash. ${failureMessage}`,
      );
    } catch (err) {
      setStep("error");
      setErrorFromSource(
        "wallet_submission",
        `wallet.send threw before returning a receipt: ${getUnknownErrorMessage(err)}`,
      );
    }
  };

  const getConfiguredTipPrompt = (): TipPromptState | null => {
    if (!tipPrompt) return null;

    const tipAmount = tipPrompt.amount.trim();
    if (!tipAmount) return null;

    const tipAmountNumber = Number.parseFloat(tipAmount);
    const baseAmountNumber = Number.parseFloat(formData.amount);
    if (!Number.isFinite(tipAmountNumber) || tipAmountNumber <= 0) {
      setErrorFromSource(null, "Tip amount must be greater than 0.");
      return null;
    }
    if (!Number.isFinite(baseAmountNumber) || baseAmountNumber <= 0) {
      setErrorFromSource(null, "Amount must be greater than 0.");
      return null;
    }
    if (tipAmountNumber > Math.max(balance - baseAmountNumber, 0)) {
      setErrorFromSource(null, "Insufficient balance for this tip.");
      return null;
    }

    return {
      ...tipPrompt,
      amount: tipAmount,
    };
  };

  const finalizePrimarySend = async () => {
    setStep("success");
  };

  const handleSendTip = async () => {
    clearError();
    const currentTipPrompt = getConfiguredTipPrompt();
    if (!currentTipPrompt) {
      setErrorFromSource(null, "Enter a tip amount or tap Done.");
      return;
    }

    setStep("tip_sending");
    try {
      const amountWei = toAmountWei(currentTipPrompt.amount);
      const receipt = await wallet.send(
        amountWei,
        currentTipPrompt.tipToAddress as Address,
      );

      if (!receipt?.hash) {
        setErrorFromSource(
          "tip_submission",
          receipt?.error
            ? `Main payment sent, but tip wallet.send returned an error: ${receipt.error}`
            : "Main payment sent, but tip wallet.send returned without a transaction hash.",
        );
        setStep("success");
        return;
      }

      setHash(receipt.hash as Hash);
      toast({
        title: "Transaction Sent",
        description: `Successfully sent a ${currentTipPrompt.amount} ${tokenSymbol} tip to ${currentTipPrompt.merchantName}.`,
      });
      setTipPrompt((existing) =>
        existing
          ? { ...existing, amount: currentTipPrompt.amount }
          : currentTipPrompt,
      );
      setStep("tip_success");
    } catch (err) {
      setErrorFromSource(
        "tip_submission",
        `Main payment sent, but tip wallet.send threw before returning a receipt: ${getUnknownErrorMessage(err)}`,
      );
      setStep("success");
    }
  };

  // The inline "approve and send" flow that used to live here is gone.
  //
  // It called /w9/submit then /admin/w9/approve, which let an admin create and
  // immediately approve a W-9 that nobody had filled in — the control signed
  // off on itself, against an endpoint anyone on the internet could also call.
  //
  // Admin sends now preflight against /admin/w9/precheck. If the recipient owes
  // a form the send is refused, they are asked for one, and the admin sends
  // again once it is on file. There is no path from this modal to clearing
  // somebody's tax obligation.

  const copyHash = async () => {
    try {
      if (!hash) throw new Error("no hash to copy");
      await navigator.clipboard.writeText(hash);
      setCopied(true);
      toast({
        title: "Hash Copied",
        description: "Tx hash has been copied to clipboard",
      });
      setTimeout(() => setCopied(false), 2000);
    } catch (err) {
      toast({
        title: "Copy Failed",
        description: "Failed to copy hash to clipboard",
        variant: "destructive",
      });
    }
  };

  useEffect(() => {
    return () => {
      stopScanner();
    };
  }, []);

  useEffect(() => {
    if (!open) {
      stopScanner();
      return;
    }

    setFlowMode(defaultFlow);
    setScanInstruction("Point your camera at a QR code.");
    setScanError("");
    setProcessingDetectedQr(false);
    setShowScanMoreOptions(false);
    scanLockedRef.current = false;
    if (defaultRecipient) {
      setFormData((prev) => ({ ...prev, recipient: defaultRecipient }));
    }
    setLinkProvidedTipTo(defaultTipTo ?? "");
    setLinkProvidedMerchantName("");

    // When the modal is opened with a recipient already prefilled in the
    // scan flow (e.g. arriving from /redirect after scanning a merchant QR
    // with the system camera), skip the camera entirely and land directly
    // on the scan-style confirm screen — the camera step has nothing left
    // to do, and the confirm view has the better amount-entry UX.
    if (defaultFlow === "scan" && defaultRecipient) {
      stopScanner();
      setStep("confirm");
    }
  }, [open, defaultFlow, defaultRecipient, defaultTipTo]);

  useEffect(() => {
    if (!open || step !== "form") return;
    if (flowMode !== "scan") {
      stopScanner();
      return;
    }
    if (formData.recipient) {
      stopScanner();
      return;
    }
    startScanner();
  }, [flowMode, formData.recipient, open, step]);

  useEffect(() => {
    if (!open) return;

    const recipient = normalizedRecipientAddress(formData.recipient);
    if (!recipient) {
      setRecipientMerchantName("");
      setRecipientIsMerchant(false);
      setRecipientMatchedPaymentWallet(false);
      setRecipientTipToAddress("");
      return;
    }

    let cancelled = false;
    const lookupRecipient = async () => {
      try {
        const res = await authFetch(
          `/wallets/lookup/${encodeURIComponent(recipient)}`,
        );
        if (!res.ok) {
          if (!cancelled) {
            setRecipientMerchantName("");
            setRecipientIsMerchant(false);
            setRecipientMatchedPaymentWallet(false);
            setRecipientTipToAddress("");
          }
          return;
        }

        const data = (await res.json()) as WalletLookupResponse;
        if (cancelled) return;

        if (data.found && data.is_merchant) {
          const merchantName = (
            data.merchant_name ||
            data.wallet_name ||
            ""
          ).trim();
          setRecipientMerchantName(merchantName || "Merchant");
          setRecipientIsMerchant(true);
          setRecipientMatchedPaymentWallet(
            data.matched_payment_wallet === true ||
              data.matched_primary_wallet === true,
          );
          setRecipientTipToAddress((data.tip_to_address || "").trim());
          return;
        }

        setRecipientMerchantName("");
        setRecipientIsMerchant(false);
        setRecipientMatchedPaymentWallet(false);
        setRecipientTipToAddress("");
      } catch {
        if (cancelled) return;
        setRecipientMerchantName("");
        setRecipientIsMerchant(false);
        setRecipientMatchedPaymentWallet(false);
        setRecipientTipToAddress("");
      }
    };

    void lookupRecipient();

    return () => {
      cancelled = true;
    };
  }, [authFetch, formData.recipient, open]);

  useEffect(() => {
    if (!open) return;

    const nextTipPrompt = resolveTipPrompt();
    setTipPrompt((current) => {
      if (!nextTipPrompt) {
        return null;
      }

      return {
        ...nextTipPrompt,
        amount:
          current?.tipToAddress === nextTipPrompt.tipToAddress
            ? current.amount
            : "",
      };
    });
  }, [
    open,
    formData.recipient,
    linkProvidedTipTo,
    linkProvidedMerchantName,
    recipientIsMerchant,
    recipientMatchedPaymentWallet,
    recipientTipToAddress,
    recipientMerchantName,
  ]);

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    clearError();

    // Basic validation
    if (!formData.recipient || !formData.amount) {
      setErrorFromSource(null, "Please fill in all required fields");
      return;
    }

    if (Number.parseFloat(formData.amount) <= 0) {
      setErrorFromSource(null, "Amount must be greater than 0");
      return;
    }

    if (Number.parseFloat(formData.amount) > balance) {
      setErrorFromSource(null, "Insufficient balance");
      return;
    }

    const normalizedRecipient = normalizedRecipientAddress(formData.recipient);
    if (!normalizedRecipient) {
      setErrorFromSource(null, "Please enter or scan a valid Ethereum address");
      return;
    }

    if (normalizedRecipient !== formData.recipient) {
      setFormData((prev) => ({ ...prev, recipient: normalizedRecipient }));
    }

    setStep("confirm");
  };

  const handleConfirm = async () => {
    const normalizedRecipient = normalizedRecipientAddress(formData.recipient);
    if (!normalizedRecipient) {
      setErrorFromSource(null, "Please enter or scan a valid Ethereum address");
      return;
    }

    const amountNumber = Number.parseFloat(formData.amount);
    if (!Number.isFinite(amountNumber) || amountNumber <= 0) {
      setErrorFromSource(null, "Amount must be greater than 0");
      return;
    }

    if (toAmountWei(formData.amount) === BigInt(0)) {
      setErrorFromSource(null, "Amount is too small to send");
      return;
    }

    if (amountNumber > balance) {
      setErrorFromSource(null, "Insufficient balance");
      return;
    }

    setW9Reason(null);
    setW9Year(null);
    setW9Email(null);
    setW9EmailInput("");
    clearError();
    setStep("sending");

    if (user?.isAdmin) {
      try {
        const amountWei = toAmountWei(formData.amount);
        const res = await authFetch("/admin/w9/precheck", {
          method: "POST",
          body: JSON.stringify({
            address: normalizedRecipient,
            amount_base: amountWei.toString(),
          }),
        });

        // Refused, not held: this transfer is signed in the browser from the
        // admin's own wallet, so the backend never holds the money and cannot
        // escrow it. The recipient has been asked for a form; the admin sends
        // again once it is on file.
        if (res.status === 403) {
          const data = await res.json().catch(() => null);
          setW9Reason("w9_required");
          setW9Year(typeof data?.tax_year === "number" ? data.tax_year : null);
          setErrorFromSource(
            "w9_preflight",
            typeof data?.message === "string" && data.message.trim()
              ? data.message.trim()
              : "This person needs a W-9 on file before they can be paid.",
          );
          setStep("error");
          return;
        }

        if (res.status !== 200) {
          setErrorFromSource(
            "w9_preflight",
            `Unable to check the recipient's tax status. /admin/w9/precheck returned HTTP ${res.status}.`,
          );
          setStep("error");
          return;
        }
      } catch (err) {
        setErrorFromSource(
          "w9_preflight",
          `Unable to check the recipient's tax status: ${getUnknownErrorMessage(err)}`,
        );
        setStep("error");
        return;
      }
    }

    await executeSend({
      recipient: normalizedRecipient,
      amount: formData.amount,
      memo: formData.memo,
      successToast: `Successfully sent ${formData.amount} ${tokenSymbol} to ${normalizedRecipient.slice(0, 6)}...${normalizedRecipient.slice(-4)}`,
      onSuccess: async () => {
        await finalizePrimarySend();
      },
    });
  };

  const handleClose = () => {
    stopScanner();
    scanLockedRef.current = false;
    setStep("form");
    setFlowMode(defaultFlow);
    setFormData({ recipient: "", amount: "", memo: "" });
    clearError();
    setScanError("");
    setScanInstruction("Point your camera at a QR code.");
    setProcessingDetectedQr(false);
    setRecipientMerchantName("");
    setRecipientIsMerchant(false);
    setRecipientMatchedPaymentWallet(false);
    setRecipientTipToAddress("");
    setLinkProvidedTipTo("");
    setLinkProvidedMerchantName("");
    setTipPrompt(null);
    setShowScanMoreOptions(false);
    setHash(null);
    setW9Email(null);
    setW9Reason(null);
    setW9Year(null);
    setW9EmailInput("");
    setW9Submitting(false);
    onOpenChange(false);
  };

  const handleBackFromConfirm = () => {
    clearError();
    if (flowMode === "scan") {
      setFormData((prev) => ({ ...prev, recipient: "", amount: "" }));
      setScanError("");
      setScanInstruction("Point your camera at a QR code.");
      setProcessingDetectedQr(false);
      setRecipientMerchantName("");
      setRecipientIsMerchant(false);
      setRecipientMatchedPaymentWallet(false);
      setLinkProvidedTipTo("");
      setLinkProvidedMerchantName("");
      scanLockedRef.current = false;
      setTipPrompt(null);
    }
    setStep("form");
  };

  const shortenAddress = (address: string, start = 6, end = 4) => {
    if (!address) return "";
    if (address.length <= start + end) return address;
    return `${address.slice(0, start)}...${address.slice(-end)}`;
  };

  const renderContent = () => {
    switch (step) {
      case "form":
        return (
          <div className="space-y-4">
            <form onSubmit={handleSubmit} className="space-y-4">
              <div className="flex items-center justify-end">
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  onClick={() =>
                    switchFlow(flowMode === "manual" ? "scan" : "manual")
                  }
                >
                  Switch to{" "}
                  {flowMode === "manual" ? "Scan Flow" : "Manual Flow"}
                </Button>
              </div>

              {flowMode === "manual" ? (
                <>
                  <div className="space-y-2">
                    <Label htmlFor="recipient" className="text-sm font-medium">
                      Recipient Address *
                    </Label>
                    <ContactOrAddressInput
                      id="recipient"
                      initialValue={defaultRecipient}
                      includeMerchantLocations={true}
                      onChange={(value, resolvedOption) => {
                        // If the user pastes a payment link, lift out `to`
                        // and `tipTo` and store the address into the form
                        // (the contact-or-address-input would otherwise treat
                        // the whole URL as an unrecognized recipient).
                        const merchantSend =
                          extractMerchantSendFromPayload(value);
                        if (merchantSend) {
                          setFormData({
                            ...formData,
                            recipient: merchantSend.to,
                          });
                          setLinkProvidedTipTo(merchantSend.tipTo || "");
                          setLinkProvidedMerchantName("");
                          return;
                        }
                        setFormData({ ...formData, recipient: value });
                        if (resolvedOption?.kind === "merchant_location") {
                          setLinkProvidedTipTo(resolvedOption.tipToAddress || "");
                          setLinkProvidedMerchantName(resolvedOption.displayName);
                        } else {
                          // Clear any prior link-provided tipTo if the user is
                          // now editing the recipient by hand to a different
                          // value.
                          setLinkProvidedTipTo("");
                          setLinkProvidedMerchantName("");
                        }
                      }}
                      className="font-mono text-sm h-11"
                    />
                  </div>

                  <div className="space-y-2">
                    <Label htmlFor="amount" className="text-sm font-medium">
                      Amount *
                    </Label>
                    <div className="relative">
                      <Input
                        id="amount"
                        type="number"
                        step="0.00000001"
                        placeholder="0.00"
                        value={formData.amount}
                        onChange={(e) =>
                          setFormData({ ...formData, amount: e.target.value })
                        }
                        className="h-11 pr-16"
                      />
                      <div className="absolute right-3 top-1/2 -translate-y-1/2 text-sm text-muted-foreground font-medium">
                        {tokenSymbol}
                      </div>
                    </div>
                    <p className="text-xs text-muted-foreground">
                      Available: {balance} {tokenSymbol}
                    </p>
                  </div>
                </>
              ) : (
                <div className="space-y-3 rounded-lg border p-3">
                  <div className="space-y-2">
                    <Label className="text-sm font-medium">
                      Scan Recipient QR
                    </Label>
                    <div className="relative rounded-md bg-black/90 overflow-hidden border">
                      <video
                        ref={videoRef}
                        className="h-56 w-full object-cover"
                        muted
                        playsInline
                      />
                      {processingDetectedQr && (
                        <div className="pointer-events-none absolute inset-0">
                          <div className="absolute inset-4 rounded-lg border border-white/40 shadow-[0_0_24px_rgba(255,255,255,0.2)]" />
                          <div className="absolute left-4 right-4 h-0.5 bg-[#eb6c6c] shadow-[0_0_16px_rgba(235,108,108,0.85)] animate-qr-scan-line" />
                        </div>
                      )}
                    </div>
                    <p className="text-xs text-muted-foreground">
                      {scanInstruction}
                    </p>
                  </div>

                  {!scannerRunning && (
                    <Button
                      type="button"
                      variant="outline"
                      onClick={startScanner}
                    >
                      <Camera className="h-4 w-4 mr-2" />
                      Start Camera
                    </Button>
                  )}

                  {!scannerSupported && (
                    <p className="text-xs text-amber-600">
                      Browser QR detection support is limited. You can switch to
                      manual flow at any time.
                    </p>
                  )}

                  <div className="space-y-2">
                    <Button
                      type="button"
                      variant="ghost"
                      className="h-9 px-0 !bg-transparent hover:!bg-transparent active:!bg-transparent focus:!bg-transparent focus-visible:!bg-transparent focus-visible:!ring-0 focus-visible:!ring-offset-0"
                      onClick={() => setShowScanMoreOptions((prev) => !prev)}
                    >
                      {showScanMoreOptions ? (
                        <ChevronUp className="h-4 w-4 mr-2" />
                      ) : (
                        <ChevronDown className="h-4 w-4 mr-2" />
                      )}
                      More options
                    </Button>
                    {showScanMoreOptions && (
                      <div className="space-y-3 rounded-md border bg-secondary/20 p-3">
                        <Button
                          type="button"
                          variant="outline"
                          onClick={openPhotoPicker}
                          disabled={photoScanLoading}
                          className="w-full"
                        >
                          <ImageUp className="h-4 w-4 mr-2" />
                          {photoScanLoading ? "Reading..." : "Camera Roll"}
                        </Button>
                      </div>
                    )}
                  </div>
                </div>
              )}

              {flowMode === "manual" && (
                <div className="space-y-2">
                  <Label htmlFor="memo" className="text-sm font-medium">
                    Memo (Optional)
                  </Label>
                  <Textarea
                    id="memo"
                    placeholder="Add a note for this transaction"
                    value={formData.memo}
                    onChange={(e) =>
                      setFormData({ ...formData, memo: e.target.value })
                    }
                    rows={3}
                    className="resize-none"
                  />
                </div>
              )}

              <input
                ref={fileInputRef}
                type="file"
                accept="image/*"
                className="hidden"
                onChange={handlePhotoInputChange}
              />

              {error && (
                <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
                  <AlertTriangle className="h-4 w-4 flex-shrink-0" />
                  <span>{error}</span>
                </div>
              )}

              {scanError && (
                <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
                  <AlertTriangle className="h-4 w-4 flex-shrink-0" />
                  <span>{scanError}</span>
                </div>
              )}

              {flowMode === "manual" ? (
                <div className="flex flex-col gap-3 pt-4 border-t">
                  <Button type="submit" className="h-11 w-full">
                    Review Transaction
                  </Button>
                  <Button
                    type="button"
                    variant="outline"
                    onClick={handleClose}
                    className="h-11 w-full bg-transparent"
                  >
                    Cancel
                  </Button>
                </div>
              ) : null}
            </form>
          </div>
        );

      case "confirm":
        return (
          <div className="space-y-3">
            {flowMode !== "scan" && (
              <div className="text-center">
                <h3 className="text-lg font-semibold">
                  Confirm Transaction
                </h3>
              </div>
            )}

            {flowMode === "scan" ? (
              <Card className="overflow-hidden border-primary/25 bg-gradient-to-b from-primary/5 via-background to-background">
                <CardContent className="space-y-3 p-3 sm:p-4">
                  <div className="rounded-2xl border bg-background/90 p-3 shadow-sm">
                    <p className="text-[11px] font-medium uppercase tracking-wide text-muted-foreground text-center">
                      Amount
                    </p>
                    <div className="mt-1.5 flex items-center justify-center gap-1">
                      <span className="text-2xl sm:text-3xl font-semibold text-foreground">
                        $
                      </span>
                      <Input
                        id="confirm-amount"
                        type="number"
                        step="0.01"
                        min="0"
                        inputMode="decimal"
                        placeholder="0.00"
                        value={formData.amount}
                        onChange={(e) =>
                          setFormData({ ...formData, amount: e.target.value })
                        }
                        onWheel={(e) => e.currentTarget.blur()}
                        className="h-auto w-full max-w-[200px] border-0 bg-transparent px-0 text-center text-2xl sm:text-3xl font-semibold focus-visible:ring-0"
                      />
                    </div>
                    <p className="mt-1 text-center text-xs text-muted-foreground">
                      {tokenSymbol}
                    </p>
                    <p className="mt-2 text-center text-xs text-muted-foreground">
                      Available: {balance} {tokenSymbol}
                    </p>
                  </div>

                  <div className="space-y-2 rounded-xl border bg-background/80 p-3">
                    <div>
                      <p className="text-[11px] uppercase tracking-wide text-muted-foreground">
                        To
                      </p>
                      <p className="text-sm font-semibold leading-tight">
                        {contacts.find(
                          (contact) => contact.address === formData.recipient,
                        )?.name ||
                          recipientMerchantName ||
                          "Scanned Recipient"}
                      </p>
                      <p className="font-mono text-xs text-muted-foreground break-all">
                        {shortenAddress(formData.recipient, 8, 6)}
                      </p>
                    </div>
                    <div className="border-t pt-2">
                      <p className="text-[11px] uppercase tracking-wide text-muted-foreground">
                        From
                      </p>
                      <p className="text-sm font-semibold leading-tight">
                        {wallet.name}
                      </p>
                    </div>
                  </div>

                  <div className="space-y-2 rounded-xl border bg-background/80 p-3">
                    <Label
                      htmlFor="confirm-memo"
                      className="text-[11px] uppercase tracking-wide text-muted-foreground"
                    >
                      Memo (Optional)
                    </Label>
                    <Input
                      id="confirm-memo"
                      type="text"
                      placeholder="Add a note"
                      value={formData.memo}
                      onChange={(e) =>
                        setFormData({ ...formData, memo: e.target.value })
                      }
                      className="h-10"
                    />
                  </div>

                </CardContent>
              </Card>
            ) : (
              <Card className="overflow-hidden border-primary/20 bg-gradient-to-b from-primary/5 via-background to-background">
                <CardContent className="space-y-3 p-3 sm:p-4">
                  <div className="rounded-xl border bg-background/90 p-3 shadow-sm">
                    <p className="text-[11px] font-medium uppercase tracking-wide text-muted-foreground">
                      Amount
                    </p>
                    <p className="mt-1 text-lg font-semibold sm:text-xl">
                      {formData.amount} {tokenSymbol}
                    </p>
                  </div>

                  <div className="space-y-2 rounded-xl border bg-background/80 p-3">
                    <p className="text-[11px] uppercase tracking-wide text-muted-foreground">
                      To
                    </p>
                    <p className="text-sm font-semibold leading-tight">
                      {contacts.find(
                        (contact) => contact.address === formData.recipient,
                      )?.name ||
                        recipientMerchantName ||
                        shortenAddress(formData.recipient, 8, 6)}
                    </p>
                    <p className="font-mono text-xs text-muted-foreground break-all">
                      {formData.recipient}
                    </p>
                  </div>

                  <div className="flex items-center justify-between gap-3 rounded-xl border bg-background/80 p-3">
                    <div>
                      <p className="text-[11px] uppercase tracking-wide text-muted-foreground">
                        From
                      </p>
                      <p className="text-sm font-semibold leading-tight">
                        {wallet.name}
                      </p>
                    </div>
                    <Avatar className="h-8 w-8">
                      <AvatarImage
                        src={`/placeholder.svg?height=32&width=32&text=${wallet.name}`}
                      />
                      <AvatarFallback className="text-xs">
                        {wallet.name.slice(0, 2).toUpperCase()}
                      </AvatarFallback>
                    </Avatar>
                  </div>

                  {formData.memo && (
                    <div className="space-y-1 rounded-xl border bg-background/80 p-3">
                      <p className="text-[11px] uppercase tracking-wide text-muted-foreground">
                        Memo
                      </p>
                      <p className="text-sm break-words">{formData.memo}</p>
                    </div>
                  )}

                </CardContent>
              </Card>
            )}

            {error && (
              <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
                <AlertTriangle className="h-4 w-4 flex-shrink-0" />
                <span>{error}</span>
              </div>
            )}

            <div
              className={
                flowMode === "scan"
                  ? "grid grid-cols-2 gap-2 pt-3 border-t"
                  : "flex flex-col gap-3 pt-4 border-t"
              }
            >
              <Button onClick={handleConfirm} className="h-11 w-full">
                <Send className="h-4 w-4 mr-2" />
                Send
              </Button>
              <Button
                variant="outline"
                onClick={handleBackFromConfirm}
                className="h-11 w-full bg-transparent"
              >
                <ArrowLeft className="h-4 w-4 mr-2" />
                Back
              </Button>
            </div>
          </div>
        );

      case "sending":
        return (
          <div className="text-center space-y-6 py-8">
            <div className="h-16 w-16 mx-auto rounded-full bg-primary/10 flex items-center justify-center">
              <Send className="h-8 w-8 text-primary animate-pulse" />
            </div>
            <div>
              <h3 className="text-lg font-semibold">
                Sending Transaction
              </h3>
            </div>
          </div>
        );

      case "success":
        return (
          <div className="text-center space-y-6 py-4">
            <div className="h-16 w-16 mx-auto rounded-full bg-green-100 dark:bg-green-900/20 flex items-center justify-center">
              <CheckCircle className="h-8 w-8 text-green-600 dark:text-green-400" />
            </div>
            <div>
              <h3 className="text-lg font-semibold mb-2">Transaction Sent!</h3>
              <p className="text-muted-foreground text-sm mb-4">
                Your transaction has been broadcast to the network
              </p>
              <div className="space-y-2">
                <Label className="text-sm font-medium">Tranaction ID</Label>
                <div className="flex gap-2">
                  <Input
                    value={`${hash?.slice(0, 6)}...${hash?.slice(-4)}`}
                    readOnly
                    className="font-mono text-xs sm:text-sm h-11"
                  />
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={copyHash}
                    className="px-3 bg-transparent h-11 flex-shrink-0"
                  >
                    {copied ? (
                      <CheckCircle className="h-4 w-4 text-green-600" />
                    ) : (
                      <Copy className="h-4 w-4" />
                    )}
                  </Button>
                </div>
              </div>
            </div>
            {tipPrompt && (
              <div className="space-y-3 rounded-xl border bg-background/80 p-4 text-left">
                <div className="space-y-1">
                  <p className="text-[11px] uppercase tracking-wide text-muted-foreground">
                    Optional Tip
                  </p>
                  <p className="flex items-center gap-2 text-sm font-semibold leading-tight">
                    {tipPrompt.merchantName
                      ? `Tip ${tipPrompt.merchantName}`
                      : "Tip this merchant"}
                    <InfoTip>
                      Send a separate transfer to the merchant&apos;s tipping wallet.
                    </InfoTip>
                  </p>
                </div>
                <div className="relative">
                  <Input
                    id="post-send-tip-amount"
                    type="number"
                    step="0.00000001"
                    min="0"
                    placeholder="0.00"
                    value={tipPrompt.amount}
                    onChange={(e) =>
                      setTipPrompt((current) =>
                        current ? { ...current, amount: e.target.value } : current,
                      )
                    }
                    className="h-10 pr-16"
                  />
                  <div className="absolute right-3 top-1/2 -translate-y-1/2 text-sm text-muted-foreground font-medium">
                    {tokenSymbol}
                  </div>
                </div>
                {error && (
                  <div className="flex gap-2 rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20">
                    <AlertTriangle className="mt-0.5 h-4 w-4 flex-shrink-0" />
                    <div className="space-y-1">
                      <p>{error}</p>
                      {errorSource && (
                        <p className="text-xs text-red-500/80 dark:text-red-300/80">
                          Source: {SEND_ERROR_SOURCE_LABELS[errorSource]}
                        </p>
                      )}
                    </div>
                  </div>
                )}
                <div className="grid grid-cols-2 gap-2">
                  <Button
                    variant="outline"
                    onClick={handleClose}
                    className="h-11 w-full bg-transparent"
                  >
                    Done
                  </Button>
                  <Button onClick={handleSendTip} className="h-11 w-full">
                    <Send className="mr-2 h-4 w-4" />
                    Send Tip
                  </Button>
                </div>
              </div>
            )}
            {!tipPrompt && (
              <Button onClick={handleClose} className="w-full h-11">
                Done
              </Button>
            )}
          </div>
        );

      case "tip_sending":
        return (
          <div className="text-center space-y-6 py-8">
            <div className="h-16 w-16 mx-auto rounded-full bg-primary/10 flex items-center justify-center">
              <Send className="h-8 w-8 text-primary animate-pulse" />
            </div>
            <div>
              <h3 className="text-lg font-semibold">Sending Tip</h3>
            </div>
          </div>
        );

      case "tip_success":
        return (
          <div className="text-center space-y-6 py-4">
            <div className="h-16 w-16 mx-auto rounded-full bg-green-100 dark:bg-green-900/20 flex items-center justify-center">
              <CheckCircle className="h-8 w-8 text-green-600 dark:text-green-400" />
            </div>
            <div>
              <h3 className="text-lg font-semibold mb-2">Tip Sent!</h3>
              <p className="text-muted-foreground text-sm mb-4">
                {tipPrompt?.merchantName
                  ? `Your tip to ${tipPrompt.merchantName} has been broadcast to the network.`
                  : "Your tip has been broadcast to the network."}
              </p>
              <div className="space-y-2">
                <Label className="text-sm font-medium">Transaction ID</Label>
                <div className="flex gap-2">
                  <Input
                    value={`${hash?.slice(0, 6)}...${hash?.slice(-4)}`}
                    readOnly
                    className="font-mono text-xs sm:text-sm h-11"
                  />
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={copyHash}
                    className="px-3 bg-transparent h-11 flex-shrink-0"
                  >
                    {copied ? (
                      <CheckCircle className="h-4 w-4 text-green-600" />
                    ) : (
                      <Copy className="h-4 w-4" />
                    )}
                  </Button>
                </div>
              </div>
            </div>
            <Button onClick={handleClose} className="w-full h-11">
              Done
            </Button>
          </div>
        );

      case "error":
        if (w9Reason) {
          return (
            <div className="space-y-5 py-2">
              <div className="h-16 w-16 mx-auto rounded-full bg-amber-100 dark:bg-amber-900/20 flex items-center justify-center">
                <AlertTriangle className="h-8 w-8 text-amber-600 dark:text-amber-400" />
              </div>
              <div className="text-center space-y-2">
                <h3 className="text-lg font-semibold">W-9 needed first</h3>
                <p className="text-sm text-muted-foreground">
                  {error ||
                    "This person needs a W-9 on file before they can be paid."}
                </p>
                <p className="text-xs text-muted-foreground">
                  {/* Says plainly that the admin has nothing to do here but wait,
                      which is the point of removing the inline approve button. */}
                  We&apos;ve asked them to complete it in the app. Send again once
                  it&apos;s in — you&apos;ll be able to see their status in Tax &amp;
                  Escrow.
                </p>
              </div>
              <Button
                variant="outline"
                onClick={() => {
                  setStep("form");
                  clearError();
                  setW9Reason(null);
                  setW9Year(null);
                }}
                className="w-full h-11 bg-transparent"
              >
                Back
              </Button>
            </div>
          );
        }

        return (
          <div className="text-center space-y-6 py-4">
            <div className="h-16 w-16 mx-auto rounded-full bg-red-100 dark:bg-red-900/20 flex items-center justify-center">
              <X className="h-8 w-8 text-red-600 dark:text-red-400" />
            </div>
            <div>
              <h3 className="text-lg font-semibold mb-2">Transaction Failed</h3>
              <p className="text-muted-foreground text-sm">{error}</p>
              {errorSource && (
                <p className="mt-2 text-xs text-muted-foreground">
                  Source: {SEND_ERROR_SOURCE_LABELS[errorSource]}
                </p>
              )}
            </div>
            <div className="flex flex-col gap-3">
              <Button
                onClick={() => {
                  setStep("form");
                  clearError();
                  setW9Reason(null);
                  setW9Year(null);
                  setW9EmailInput("");
                }}
                className="w-full h-11"
              >
                Try Again
              </Button>
              <Button
                variant="outline"
                onClick={handleClose}
                className="w-full h-11 bg-transparent"
              >
                Close
              </Button>
            </div>
          </div>
        );

      default:
        return null;
    }
  };

  return (
    <Dialog open={open} onOpenChange={handleClose}>
      <DialogContent
        className="mx-auto w-[calc(100vw-1rem)] max-w-md max-h-[calc(100dvh-1rem)] rounded-lg overflow-x-hidden overflow-y-auto"
        aria-describedby={undefined}
      >
        <DialogHeader>
          <DialogTitle className="text-lg sm:text-xl">
            <span className="inline-flex items-center gap-1.5">
              Send Cryptocurrency
              <InfoTip>
                Send {tokenSymbol} from your {wallet.name.toUpperCase()} wallet
              </InfoTip>
            </span>
          </DialogTitle>
        </DialogHeader>
        {renderContent()}
      </DialogContent>
    </Dialog>
  );
}
