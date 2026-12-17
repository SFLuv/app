import { ConnectedWallet, EIP1193Provider } from "@privy-io/react-auth";
import { BrowserProvider, JsonRpcSigner, Signer, TypedDataDomain, TypedDataField } from "ethers";
import { toSimpleSmartAccount, ToSimpleSmartAccountReturnType } from "permissionless/accounts";
import { Address, createPublicClient, createWalletClient, custom, encodeFunctionData, formatUnits, Hex, hexToBytes, parseAbiItem, parseUnits, PublicClient } from "viem";
import { entryPoint07Address } from "viem/account-abstraction";
import { Hash } from "viem";
import { allowance, approve, balanceOf, decimals, depositFor, hasRole, minterRole, redeemerRole, transfer, underlying, withdrawTo, zapIn } from "../abi";
import type { ResolvedCommunityConfig } from "@/lib/community-config";
import { BundlerService } from "@citizenwallet/sdk";
import type { UserOpSigner } from "@/lib/signet/signer";

export type WalletType = "smartwallet" | "eoa"

export interface TxState {
  sending: boolean;
  error: string | null;
  hash: string | null;
}

// CashOutState is an unwrap's outcome. `held` is true when the SFLUV was
// unwrapped but its USDC hasn't gone on to the bank address, and so may be
// waiting in the wallet for sendUSDC to finish the payout.
export interface CashOutState extends TxState {
  held: boolean;
}

interface AppWalletOptions {
  index?: bigint
  id?: number
  isHidden?: boolean
  isRedeemer?: boolean
  isMinter?: boolean
}

const MAX_UINT256 = (1n << 256n) - 1n
const SMART_WALLET_DEPLOYMENT_TIMEOUT_MS = 90_000
const SMART_WALLET_DEPLOYMENT_POLL_INTERVAL_MS = 1_500

function requireConfiguredAddress(address: Address | undefined, label: string): Address {
  if (!address) {
    throw new Error(`${label} is not configured for this community`)
  }
  return address
}

export class AppWallet {

  owner: ConnectedWallet;
  index?: bigint;

  name: string;
  id?: number;
  isHidden: boolean;
  isRedeemer: boolean;
  isMinter: boolean;
  type: WalletType;
  address?: Address;
  wallet?: ConnectedWallet | ToSimpleSmartAccountReturnType<"0.7">;
  initialized: boolean;
  // unwrap: (amount: bigint, to: Address) => Promise<TxState | null>;
  // wrap: (amount: bigint) => Promise<TxState | null>;
  // send: (amount: bigint, to: Address) => Promise<TxState | null>;
  // getBalance: () => Promise<bigint>;

  private viemProvider?: EIP1193Provider;
  private ethersProvider?: BrowserProvider;
  private ethersSigner?: JsonRpcSigner;
  private publicClient?: PublicClient;
  private chainConfig: ResolvedCommunityConfig;
  private cwBundler: BundlerService;

  constructor(owner: ConnectedWallet, name: string, chainConfig: ResolvedCommunityConfig, options?: AppWalletOptions) {
    this.owner = owner
    this.chainConfig = chainConfig
    this.cwBundler = new BundlerService(chainConfig.community)
    this.index = options?.index
    this.id = options?.id
    this.isHidden = options?.isHidden === true
    this.isRedeemer = options?.isRedeemer === true
    this.isMinter = options?.isMinter === true
    this.name = name
    this.type = options?.index !== undefined ? "smartwallet" : "eoa"
    this.initialized = false
  }

  private get CHAIN() { return this.chainConfig.chain }
  private get SFLUV_TOKEN() { return this.chainConfig.tokenAddress }
  private get SFLUV_DECIMALS() { return this.chainConfig.tokenDecimals }
  private get FACTORY() { return this.chainConfig.factoryAddress }
  private get BYUSD_TOKEN() { return requireConfiguredAddress(this.chainConfig.byusdTokenAddress, "BYUSD token") }
  private get BYUSD_DECIMALS() { return this.chainConfig.byusdDecimals ?? 6 }
  private get HONEY_TOKEN() { return requireConfiguredAddress(this.chainConfig.honeyTokenAddress, "HONEY token") }
  private get HONEY_DECIMALS() { return this.chainConfig.honeyDecimals ?? this.chainConfig.tokenDecimals }
  private get ZAPPER_CONTRACT_ADDRESS() { return requireConfiguredAddress(this.chainConfig.zapperContractAddress, "Zapper contract") }

  async init(): Promise<boolean> {
    this.viemProvider = await this.owner.getEthereumProvider()
    this.ethersProvider = new BrowserProvider(this.viemProvider)
    this.ethersSigner = await this.ethersProvider.getSigner()
    this.publicClient = createPublicClient({
      chain: this.CHAIN,
      transport: custom(this.viemProvider)
    })

    if(this.index !== undefined) {
      const client = createWalletClient({
        account: this.owner.address as Hex,
        chain: this.CHAIN,
        transport: custom(this.viemProvider)
      })

      const smartWallet = await toSimpleSmartAccount({
        owner: client,
        client,
        entryPoint: {
          address: entryPoint07Address as Address,
          version: "0.7"
        },
        index: this.index,
        factoryAddress: this.FACTORY
      })


      const code = await this.publicClient.getCode({
        address: smartWallet.address
      })

      this.wallet = smartWallet
      this.type = "smartwallet"
      this.address = this.wallet.address
      if(code === "0x" || code == null) {
        this.initialized = true
        return false
      }
    }
    else {
      this.wallet = this.owner
      this.type = "eoa"
      this.address = this.wallet.address as Address
    }

    this.initialized = true

    return true
  }

  private _hasCodeAt = async (address: Address): Promise<boolean> => {
    if (!this.publicClient) {
      return false
    }

    try {
      const code = await this.publicClient.getCode({ address })
      return code !== undefined && code !== null && code !== "0x"
    }
    catch (error) {
      console.error("error checking deployed smart wallet code", error)
      return false
    }
  }

  private _waitForCodeAt = async (address: Address): Promise<boolean> => {
    const start = Date.now()

    while (Date.now() - start < SMART_WALLET_DEPLOYMENT_TIMEOUT_MS) {
      if (await this._hasCodeAt(address)) {
        return true
      }
      await new Promise((resolve) => setTimeout(resolve, SMART_WALLET_DEPLOYMENT_POLL_INTERVAL_MS))
    }

    return false
  }

  async ensureSmartWalletDeployed(): Promise<boolean> {
    if (!this.initialized || this.type !== "smartwallet" || !this.address) {
      return false
    }

    if (await this._hasCodeAt(this.address)) {
      return true
    }

    const deploymentReceipt = await this._setTokenAllowance(this.SFLUV_TOKEN, this.address, 0n)
    if (deploymentReceipt.error || !deploymentReceipt.hash) {
      console.error("error submitting smart wallet deployment user operation", deploymentReceipt.error)
      return false
    }

    const deployed = await this._waitForCodeAt(this.address)
    if (!deployed) {
      console.error("smart wallet deployment confirmation timed out", this.address)
    }

    return deployed
  }

  // async deploy(): Promise<boolean> {
  //   if(!this.initialized) {
  //     console.error("wallet not initialized when attempting to deploy")
  //     return false
  //   }




  //   return true
  // }



  private _beforeTx(): { wallet: ToSimpleSmartAccountReturnType<"0.7">, signer: Signer } | null
  private _beforeTx(options: { allowEOA: true }): { signer: Signer } | null
  private _beforeTx(options?: { allowEOA?: boolean }): { wallet: ToSimpleSmartAccountReturnType<"0.7">, signer: Signer } | { signer: Signer } | null {
    if(!this.initialized) {
      console.error("wallet not yet initialized")
      return null
    }

    if(!this.ethersSigner) {
      console.error("signer not ready")
      return null
    }

    if(this.type === "smartwallet") {
      if(!this.wallet) {
        console.error("smartwallet not available")
        return null
      }

      return {
        wallet: this.wallet as ToSimpleSmartAccountReturnType<"0.7">,
        // Signet when the user has opted in, the Privy key otherwise. The
        // bundler touches a signer exactly twice, getAddress() and
        // signMessage(userOpHash), which is the whole of what SignetSigner
        // implements — hence the cast rather than a fuller Signer.
        signer: (this.signetSigner as unknown as Signer) ?? this.ethersSigner,
      }
    }

    if (options?.allowEOA) {
      // Deliberately NOT Signet. The EOA path exists for calls that must come
      // from the Privy key itself; swapping the signer there would change who
      // is acting, not merely which key signs for the same account.
      return { signer: this.ethersSigner }
    }

    console.error("transaction type requires a smartwallet")
    return null
  }

  private _execTx = async (account: ToSimpleSmartAccountReturnType<"0.7">, signer: Signer, callData: Hash, contract?: Address): Promise<TxState> => {
    let receipt: TxState = {
      sending: false,
      error: null,
      hash: null
    }

    const data = hexToBytes(callData)

    try {
      const hash = await this._withTimeout(
        this.cwBundler.call(
          signer,
          contract || this.SFLUV_TOKEN,
          account.address,
          data,
          undefined,
          undefined,
          undefined,
          { smartAccountIndex: this.index ? Number(this.index) : undefined }
        ),
        60_000,
        "Transaction submission"
      )
      receipt.hash = hash
    }
    catch(error) {
      const message = error instanceof Error ? error.message : "unknown error"
      receipt.error = `error sending transaction: ${message}`
      console.error(error)
    }

    return receipt
  }

  /**
   * Sign EIP-712 typed data as the OWNER EOA, not as the Safe.
   *
   * Signet's registry accepts a binding only on the authority of the account it
   * names, so this signature must come from the Privy key — the same key that
   * is already a Safe owner. The Safe merely relays the result and pays for it.
   */
  signTypedData = async (
    domain: TypedDataDomain,
    types: Record<string, TypedDataField[]>,
    value: Record<string, unknown>,
  ): Promise<Hash> => {
    if (!this.ethersSigner) throw new Error("signer not ready")
    return (await this.ethersSigner.signTypedData(domain, types, value)) as Hash
  }

  /**
   * The Signet threshold signer, when the user has enabled it for this wallet.
   *
   * Installed from outside (the settings card) rather than constructed here:
   * building one needs an authenticated Signet session, which needs a user
   * signature, and AppWallet has no business prompting for that.
   *
   * Null means every transaction signs with the Privy key exactly as before.
   * That is the default, the fallback, and the kill switch — clearing this is
   * the whole of turning the feature off, and it takes effect on the next
   * transaction with nothing to undo on chain.
   */
  private signetSigner: UserOpSigner | null = null

  /**
   * Install or clear the Signet signer. Pass null to go back to the Privy key.
   *
   * The signer supplied may authenticate lazily: the bundler calls getAddress()
   * while building the operation and signMessage() only when it signs, so a
   * session need not exist until the user actually sends something.
   */
  setSignetSigner = (signer: UserOpSigner | null) => {
    this.signetSigner = signer
  }

  /**
   * Personal-sign a message as the OWNER EOA, not as the Safe.
   *
   * Signet's SIWE auth recovers an address from this signature and hands THAT
   * address to the resolver's `resolve()`, which is keyed on the account — so
   * a Safe signature (ERC-1271) would recover to nothing and resolve to a zero
   * subject. Same reasoning as `signTypedData` above, different primitive.
   *
   * Signs exactly one message per session: an ERC-4361 statement binding an
   * ephemeral session public key. It authorizes the session, never a transfer.
   */
  signMessage = async (message: string): Promise<Hash> => {
    if (!this.ethersSigner) throw new Error("signer not ready")
    return (await this.ethersSigner.signMessage(message)) as Hash
  }

  /**
   * Send an arbitrary sponsored call from this smart wallet.
   *
   * Exists for Signet enrolment, whose two writes must originate from the Safe
   * itself: `SafeBindingRegistry.bind` accepts only `account` or `safe` as
   * caller, and `addOwnerWithThreshold` is a Safe self-call. Neither has an
   * admin path, and the Privy EOA has no gas, so the module is the only route.
   *
   * Deliberately a thin pass-through to `_execTx` rather than a new code path —
   * it is the same bundler, paymaster and signer every transfer already uses.
   * Smart wallets only: an EOA-type AppWallet has no Safe to speak for.
   */
  execSponsored = async (contract: Address, callData: Hash): Promise<TxState> => {
    const receipt: TxState = { sending: false, error: null, hash: null }

    if (this.type !== "smartwallet") {
      receipt.error = "sponsored calls require a smart wallet"
      return receipt
    }

    const t = this._beforeTx()
    if (!t) {
      receipt.error = "smart wallet not ready"
      return receipt
    }

    return this._execTx(t.wallet, t.signer, callData, contract)
  }

  private _getAllowance = async (owner: Address, spender: Address, token: Address = this.SFLUV_TOKEN): Promise<bigint | null> => {
    if (!this.publicClient) return null

    try {
      return await this.publicClient.readContract({
        address: token,
        abi: [allowance],
        functionName: "allowance",
        args: [owner, spender]
      }) as bigint
    }
    catch (error) {
      console.error("error reading allowance", error)
      return null
    }
  }

  private _waitForAllowance = async (owner: Address, spender: Address, minAllowance: bigint, token: Address = this.SFLUV_TOKEN): Promise<boolean> => {
    const timeoutMs = 90_000
    const intervalMs = 1_500
    const start = Date.now()

    while (Date.now() - start < timeoutMs) {
      const currentAllowance = await this._getAllowance(owner, spender, token)
      if (currentAllowance !== null && currentAllowance >= minAllowance) {
        return true
      }
      await new Promise((resolve) => setTimeout(resolve, intervalMs))
    }

    return false
  }

  private _waitForAllowanceEquals = async (owner: Address, spender: Address, expectedAllowance: bigint, token: Address = this.SFLUV_TOKEN): Promise<boolean> => {
    const timeoutMs = 90_000
    const intervalMs = 1_500
    const start = Date.now()

    while (Date.now() - start < timeoutMs) {
      const currentAllowance = await this._getAllowance(owner, spender, token)
      if (currentAllowance !== null && currentAllowance === expectedAllowance) {
        return true
      }
      await new Promise((resolve) => setTimeout(resolve, intervalMs))
    }

    return false
  }

  private _waitForTokenBalanceAtMost = async (token: Address, owner: Address, maxBalance: bigint, timeoutMs = 120_000): Promise<boolean> => {
    const intervalMs = 2_000
    const start = Date.now()

    while (Date.now() - start < timeoutMs) {
      const currentBalance = await this.getBalanceOf(token, owner)
      if (currentBalance !== null && currentBalance <= maxBalance) {
        return true
      }
      await new Promise((resolve) => setTimeout(resolve, intervalMs))
    }

    return false
  }

  private _waitForTokenBalanceAtLeast = async (token: Address, owner: Address, minBalance: bigint, timeoutMs = 90_000): Promise<boolean> => {
    const intervalMs = 2_000
    const start = Date.now()

    while (Date.now() - start < timeoutMs) {
      const currentBalance = await this.getBalanceOf(token, owner)
      if (currentBalance !== null && currentBalance >= minBalance) {
        return true
      }
      await new Promise((resolve) => setTimeout(resolve, intervalMs))
    }

    return false
  }

  private _withTimeout = async <T>(promise: Promise<T>, timeoutMs: number, stage: string): Promise<T> => {
    let timeoutHandle: ReturnType<typeof setTimeout> | undefined

    try {
      return await Promise.race([
        promise,
        new Promise<T>((_, reject) => {
          timeoutHandle = setTimeout(() => {
            reject(new Error(`${stage} timed out after ${Math.floor(timeoutMs / 1000)}s`))
          }, timeoutMs)
        })
      ])
    } finally {
      if (timeoutHandle) {
        clearTimeout(timeoutHandle)
      }
    }
  }

  private _hasRedeemerRole = async (account: Address): Promise<boolean | null> => {
    if (!this.publicClient) return null

    try {
      const role = await this.publicClient.readContract({
        address: this.SFLUV_TOKEN,
        abi: [redeemerRole],
        functionName: "REDEEMER_ROLE"
      }) as Hash

      const walletHasRole = await this.publicClient.readContract({
        address: this.SFLUV_TOKEN,
        abi: [hasRole],
        functionName: "hasRole",
        args: [role, account]
      }) as boolean

      return walletHasRole
    }
    catch (error) {
      console.error("error verifying REDEEMER_ROLE", error)
      return null
    }
  }

  private _hasMinterRole = async (account: Address): Promise<boolean | null> => {
    if (!this.publicClient) return null

    try {
      const role = await this.publicClient.readContract({
        address: this.SFLUV_TOKEN,
        abi: [minterRole],
        functionName: "MINTER_ROLE"
      }) as Hash

      const walletHasRole = await this.publicClient.readContract({
        address: this.SFLUV_TOKEN,
        abi: [hasRole],
        functionName: "hasRole",
        args: [role, account]
      }) as boolean

      return walletHasRole
    }
    catch (error) {
      console.error("error verifying MINTER_ROLE", error)
      return null
    }
  }

  private _submitContractCall = async (contract: Address, callData: Hash, value: bigint = 0n): Promise<TxState> => {
    const receipt: TxState = {
      sending: false,
      error: null,
      hash: null
    }

    if (!this.initialized || !this.address) {
      receipt.error = "wallet not initialized"
      return receipt
    }

    try {
      if (this.type === "smartwallet") {
        const t = this._beforeTx()
        if (!t) {
          receipt.error = "smart wallet not ready"
          return receipt
        }
        const hash = await this._withTimeout(
          this.cwBundler.call(
            t.signer,
            contract,
            t.wallet.address,
            hexToBytes(callData),
            value,
            undefined,
            undefined,
            { smartAccountIndex: this.index ? Number(this.index) : undefined }
          ),
          60_000,
          "Transaction submission"
        )
        receipt.hash = hash
        return receipt
      }

      if (!this.ethersSigner) {
        receipt.error = "eoa signer not ready"
        return receipt
      }
      return this._submitEOATransaction(contract, callData, value)
    }
    catch (error) {
      const message = error instanceof Error ? error.message : "unknown error"
      receipt.error = `error sending transaction: ${message}`
      console.error(error)
      return receipt
    }
  }

  private _submitEOATransaction = async (contract: Address, callData: Hash, value: bigint = 0n): Promise<TxState> => {
    const receipt: TxState = {
      sending: false,
      error: null,
      hash: null
    }

    if (!this.initialized || !this.address) {
      receipt.error = "wallet not initialized"
      return receipt
    }

    if (!this.ethersSigner) {
      receipt.error = "eoa signer not ready"
      return receipt
    }

    try {
      const tx = await this._withTimeout(
        this.ethersSigner.sendTransaction({
          to: contract,
          data: callData,
          value
        }),
        60_000,
        "Transaction submission"
      )
      receipt.hash = tx.hash
      return receipt
    }
    catch (error) {
      const message = error instanceof Error ? error.message : "unknown error"
      receipt.error = `error sending transaction: ${message}`
      console.error(error)
      return receipt
    }
  }

  private _setTokenAllowance = async (token: Address, spender: Address, value: bigint): Promise<TxState> => {
    const callData = encodeFunctionData({
      abi: [approve],
      functionName: "approve",
      args: [spender, value]
    })

    return this._submitContractCall(token, callData)
  }

  private _clearTokenAllowance = async (token: Address, owner: Address, spender: Address): Promise<string | null> => {
    const clearReceipt = await this._setTokenAllowance(token, spender, 0n)
    if (clearReceipt.error || !clearReceipt.hash) {
      return "failed to submit allowance reset transaction"
    }

    const allowanceCleared = await this._waitForAllowanceEquals(owner, spender, 0n, token)
    if (!allowanceCleared) {
      return "allowance reset is still pending"
    }

    return null
  }

  private _simulateZapIn = async (from: Address, amount: bigint): Promise<string | null> => {
    if (!this.publicClient) {
      return "Unable to simulate mint transaction."
    }

    const data = encodeFunctionData({
      abi: [zapIn],
      functionName: "zapIn",
      args: [amount]
    })

    try {
      await this.publicClient.call({
        account: from,
        to: this.ZAPPER_CONTRACT_ADDRESS,
        data
      })
      return null
    }
    catch (error) {
      console.error("mint preflight failed", error)
      return "Mint preflight reverted."
    }
  }

  private _setZapperAllowance = async (account: ToSimpleSmartAccountReturnType<"0.7">, signer: Signer, value: bigint): Promise<TxState> => {
    const approveCallData = encodeFunctionData({
      abi: [approve],
      functionName: "approve",
      args: [this.ZAPPER_CONTRACT_ADDRESS, value]
    })

    return this._execTx(account, signer, approveCallData, this.SFLUV_TOKEN)
  }

  private _clearZapperAllowance = async (account: ToSimpleSmartAccountReturnType<"0.7">, signer: Signer): Promise<string | null> => {
    const clearReceipt = await this._setZapperAllowance(account, signer, 0n)
    if (clearReceipt.error || !clearReceipt.hash) {
      return "failed to submit allowance reset transaction"
    }

    const allowanceCleared = await this._waitForAllowanceEquals(account.address, this.ZAPPER_CONTRACT_ADDRESS, 0n)
    if (!allowanceCleared) {
      return "allowance reset is still pending"
    }

    return null
  }

  hasRedeemerRole = async (): Promise<boolean> => {
    if (this.type !== "smartwallet") {
      return false
    }
    if (!this.address) {
      return false
    }

    const hasRole = await this._hasRedeemerRole(this.address)
    return hasRole === true
  }

  hasMinterRole = async (): Promise<boolean> => {
    if (!this.address) {
      return false
    }

    const hasRole = await this._hasMinterRole(this.address)
    return hasRole === true
  }

  setId = (id: number) => {
    this.id = id
  }

  setHidden = (isHidden: boolean) => {
    this.isHidden = isHidden
  }

  // --- USDC (the SFLUV wrapper's underlying token on Celo) -------------------

  private _underlyingToken: Address | null = null
  private _underlyingDecimals: number | null = null

  // getUnderlyingToken reads (and caches) the SFLUV wrapper's underlying token
  // address (USDC on Celo) straight from the on-chain contract, so it stays
  // correct without any extra config.
  getUnderlyingToken = async (): Promise<Address | null> => {
    if (this._underlyingToken) return this._underlyingToken
    if (!this.publicClient) return null
    try {
      const address = await this.publicClient.readContract({
        address: this.SFLUV_TOKEN,
        abi: [underlying],
        functionName: "underlying",
      }) as Address
      this._underlyingToken = address
      return address
    } catch (error) {
      console.error("error reading underlying token", error)
      return null
    }
  }

  getUnderlyingDecimals = async (): Promise<number> => {
    if (this._underlyingDecimals !== null) return this._underlyingDecimals
    const token = await this.getUnderlyingToken()
    if (!token || !this.publicClient) return 6
    try {
      const d = await this.publicClient.readContract({
        address: token,
        abi: [decimals],
        functionName: "decimals",
      }) as number | bigint
      this._underlyingDecimals = Number(d)
      return this._underlyingDecimals
    } catch (error) {
      console.error("error reading underlying decimals", error)
      return 6
    }
  }

  getUSDCBalanceFormatted = async (): Promise<number | null> => {
    const token = await this.getUnderlyingToken()
    if (!token) return null
    const b = await this.getBalance(token)
    if (b === null) return null

    const dec = await this.getUnderlyingDecimals()
    const d = 10n ** BigInt(dec)
    return Number(b * 100n / d) / 100
  }

  // sendUSDC transfers the underlying USDC to another address, mirroring send().
  sendUSDC = async (amount: bigint, to: Address): Promise<TxState | null> => {
    if (!this._beforeTx({ allowEOA: true })) return null

    const token = await this.getUnderlyingToken()
    if (!token) {
      return { sending: false, error: "Unable to resolve the underlying USDC token", hash: null }
    }

    const callData = encodeFunctionData({
      abi: [transfer],
      functionName: "transfer",
      args: [to, amount],
    })

    if (this.type === "eoa") {
      return this._submitEOATransaction(token, callData)
    }
    return this._submitContractCall(token, callData)
  }

  // wrap deposits `amount` of the underlying USDC and mints SFLUV 1:1 to this
  // wallet (depositFor). It first ensures the SFLUV token is approved to pull the
  // USDC, following the existing allowance pattern. Smart wallets only.
  wrap = async (amount: bigint): Promise<TxState | null> => {
    const t = this._beforeTx()
    if (!t) return null

    if (amount <= 0n) {
      return { sending: false, error: "Enter a wrap amount greater than 0", hash: null }
    }

    const token = await this.getUnderlyingToken()
    if (!token) {
      return { sending: false, error: "Unable to resolve the underlying USDC token", hash: null }
    }

    const balance = await this.getBalance(token)
    if (balance !== null && balance < amount) {
      return { sending: false, error: "Insufficient USDC balance to wrap this amount", hash: null }
    }

    // Ensure the SFLUV token can pull `amount` of USDC from this wallet.
    const current = await this._getAllowance(t.wallet.address, this.SFLUV_TOKEN, token)
    if (current === null) {
      return { sending: false, error: "Unable to read USDC allowance", hash: null }
    }
    if (current < amount) {
      const approveReceipt = await this._setTokenAllowance(token, this.SFLUV_TOKEN, amount)
      if (approveReceipt.error || !approveReceipt.hash) {
        return { sending: false, error: approveReceipt.error ?? "Failed to approve USDC spend", hash: approveReceipt.hash }
      }
      const allowanceUpdated = await this._waitForAllowance(t.wallet.address, this.SFLUV_TOKEN, amount, token)
      if (!allowanceUpdated) {
        return { sending: false, error: "USDC approval is still pending, please try again", hash: approveReceipt.hash }
      }
    }

    const callData = encodeFunctionData({
      abi: [depositFor],
      functionName: "depositFor",
      args: [t.wallet.address, amount],
    })

    return this._execTx(t.wallet, t.signer, callData)
  }

  // cashOut unwraps `amount` of SFLUV and sends the USDC to `to`, a Bridge
  // liquidation address that settles to the merchant's bank. Called from a
  // location's own wallet, which holds REDEEMER_ROLE. It takes two operations,
  // both sponsored by the paymaster, and no fee is taken from the amount:
  //
  //   1. withdrawTo(this wallet, amount) burns the SFLUV and pays the backing
  //      USDC 1:1 into this wallet;
  //   2. a USDC transfer sends it from this wallet on to `to`.
  //
  // The second is built only once the first is visible on chain: both are this
  // wallet's operations, and the second needs the nonce the first consumes.
  //
  // Either step can report an error after it actually went through (an answer
  // lost on the way back, or the bundler's own timeout), so an error is checked
  // against the wallet's USDC balance before it is believed.
  //
  // If the first lands and the second doesn't, the USDC waits in this wallet.
  // `held` says so, and finishCashOut sends it on later. The hash returned is
  // the second operation's, the deposit Bridge sees. It can be null when the
  // transfer landed but its answer was lost, and findUnwrapTxHash finds it then.
  cashOut = async (amount: bigint, to: Address): Promise<CashOutState | null> => {
    const t = this._beforeTx()
    if (!t) return null

    const refuse = (error: string): CashOutState => ({ sending: false, error, hash: null, held: false })

    if (amount <= 0n) {
      return refuse("Enter an amount greater than zero")
    }
    if (!/^0x[0-9a-fA-F]{40}$/.test(to)) {
      return refuse("Invalid payout address")
    }

    const hasRole = await this._hasRedeemerRole(t.wallet.address)
    if (hasRole === null) {
      return refuse("Unable to verify this wallet's unwrap permission")
    }
    if (!hasRole) {
      return refuse("This wallet is not enabled to unwrap yet")
    }

    const balance = await this.getBalance(this.SFLUV_TOKEN)
    if (balance === null) {
      return refuse("Unable to read SFLUV balance")
    }
    if (balance < amount) {
      return refuse("Insufficient SFLUV balance")
    }

    const usdc = await this.getUnderlyingToken()
    if (!usdc) {
      return refuse("Unable to resolve the underlying USDC token")
    }
    // Read before the unwrap, so USDC already sitting here from an earlier
    // unfinished one is not mistaken for this one arriving.
    const usdcBefore = await this.getBalanceOf(usdc, t.wallet.address)
    if (usdcBefore === null) {
      return refuse("Unable to read this wallet's USDC balance")
    }

    const unwrap = await this._execTx(
      t.wallet,
      t.signer,
      encodeFunctionData({ abi: [withdrawTo], functionName: "withdrawTo", args: [t.wallet.address, amount] }),
    )
    const unwrapFailed = Boolean(unwrap.error || !unwrap.hash)
    // A submitted unwrap gets a minute and a half to show up. A failed one is
    // given a short look, in case it went through all the same.
    const arrived = await this._waitForTokenBalanceAtLeast(
      usdc,
      t.wallet.address,
      usdcBefore + amount,
      unwrapFailed ? 20_000 : 90_000,
    )
    if (!arrived) {
      if (unwrapFailed) {
        return { ...unwrap, error: unwrap.error ?? "The unwrap could not be submitted", held: false }
      }
      return {
        sending: false,
        error: "The unwrap was submitted but hasn't landed yet. Once it has, send it to your bank from this page.",
        hash: null,
        held: true,
      }
    }

    return this._sendUnwrapped(t, usdc, to, amount, usdcBefore + amount)
  }

  // finishCashOut is the recovery for an unwrap whose second step didn't go
  // through: it sends `amount` of the USDC waiting in this wallet on to `to`,
  // the location's bank address. `held` is true if it is still waiting.
  finishCashOut = async (amount: bigint, to: Address): Promise<CashOutState | null> => {
    const t = this._beforeTx()
    if (!t) return null

    const refuse = (error: string): CashOutState => ({ sending: false, error, hash: null, held: true })

    if (amount <= 0n) {
      return refuse("Nothing to send")
    }
    if (!/^0x[0-9a-fA-F]{40}$/.test(to)) {
      return refuse("Invalid payout address")
    }
    const usdc = await this.getUnderlyingToken()
    if (!usdc) {
      return refuse("Unable to resolve the underlying USDC token")
    }
    const usdcNow = await this.getBalanceOf(usdc, t.wallet.address)
    if (usdcNow === null) {
      return refuse("Unable to read this wallet's USDC balance")
    }
    if (usdcNow < amount) {
      return refuse("This wallet doesn't hold that much USDC any more. Refresh and try again.")
    }

    return this._sendUnwrapped(t, usdc, to, amount, usdcNow)
  }

  // _sendUnwrapped is an unwrap's second step, shared by cashOut and
  // finishCashOut: `amount` of USDC from this wallet to `to`. `holding` is the
  // wallet's USDC balance with that amount in it, so a transfer whose answer
  // was lost still shows as gone once the balance drops by it.
  private _sendUnwrapped = async (
    t: { wallet: ToSimpleSmartAccountReturnType<"0.7">; signer: Signer },
    usdc: Address,
    to: Address,
    amount: bigint,
    holding: bigint,
  ): Promise<CashOutState> => {
    const send = await this._execTx(
      t.wallet,
      t.signer,
      encodeFunctionData({ abi: [transfer], functionName: "transfer", args: [to, amount] }),
      usdc,
    )
    if (!send.error && send.hash) {
      return { ...send, held: false }
    }
    const left = await this._waitForTokenBalanceAtMost(usdc, t.wallet.address, holding - amount, 20_000)
    if (left) {
      return { sending: false, error: null, hash: send.hash, held: false }
    }
    return { ...send, error: send.error ?? "The transfer to the bank address could not be submitted", held: true }
  }

  /**
   * Resolve the on-chain transaction that delivered an unwrap to Bridge.
   *
   * `cashOut` and `finishCashOut` return whatever the bundler hands back, which on
   * Citizen Wallet's engine is the user-operation hash. That isn't a
   * transaction: it never shows on an explorer, and Bridge reports a different
   * hash for the same deposit. The engine doesn't answer
   * eth_getUserOperationReceipt, and its entry point emits no
   * UserOperationEvent. So the reliable signal is the deposit itself: a USDC
   * Transfer from this wallet to the payout address for exactly this amount.
   * Polls briefly; null when nothing has landed yet.
   */
  findUnwrapTxHash = async (to: Address, amount: bigint, opts?: { attempts?: number; intervalMs?: number }): Promise<Hash | null> => {
    if (!this.publicClient || !this.address) return null
    const usdc = await this.getUnderlyingToken()
    if (!usdc) return null
    const attempts = opts?.attempts ?? 12
    const intervalMs = opts?.intervalMs ?? 5_000
    const transferEvent = parseAbiItem("event Transfer(address indexed from, address indexed to, uint256 value)")

    for (let i = 0; i < attempts; i++) {
      try {
        const latest = await this.publicClient.getBlockNumber()
        const fromBlock = latest > 400n ? latest - 400n : 0n
        const logs = await this.publicClient.getLogs({
          address: usdc,
          event: transferEvent,
          args: { from: this.address as Address, to },
          fromBlock,
          toBlock: latest,
        })
        // Newest first: the transfer just submitted is the last one to land.
        for (const log of [...logs].reverse()) {
          if (log.args.value === amount && log.transactionHash) return log.transactionHash
        }
      } catch (error) {
        console.warn("findUnwrapTxHash: lookup failed, retrying", error)
      }
      await new Promise((r) => setTimeout(r, intervalMs))
    }
    return null
  }

  mintSFLUVFromBYUSD = async (amount: string): Promise<TxState | null> => {
    if (!this.address) {
      return {
        sending: false,
        error: "Wallet address is not available",
        hash: null
      }
    }

    let sendAmount: bigint
    try {
      sendAmount = parseUnits(amount, this.BYUSD_DECIMALS)
    }
    catch {
      return {
        sending: false,
        error: "Invalid mint amount",
        hash: null
      }
    }
    if (sendAmount <= 0n) {
      return {
        sending: false,
        error: "Mint amount must be greater than zero",
        hash: null
      }
    }

    const walletHasMinterRole = await this._hasMinterRole(this.address)
    if (walletHasMinterRole === null) {
      return {
        sending: false,
        error: "Unable to verify MINTER_ROLE on SFLUV contract",
        hash: null
      }
    }
    if (!walletHasMinterRole) {
      return {
        sending: false,
        error: "Wallet is missing MINTER_ROLE and cannot mint",
        hash: null
      }
    }

    const currentBalance = await this.getBalance(this.BYUSD_TOKEN)
    if (currentBalance === null) {
      return {
        sending: false,
        error: "Unable to read BYUSD balance",
        hash: null
      }
    }
    if (currentBalance < sendAmount) {
      return {
        sending: false,
        error: "Insufficient BYUSD balance for mint",
        hash: null
      }
    }

    const currentAllowance = await this._getAllowance(this.address, this.ZAPPER_CONTRACT_ADDRESS, this.BYUSD_TOKEN)
    if (currentAllowance === null) {
      return {
        sending: false,
        error: "Unable to verify BYUSD approval status",
        hash: null
      }
    }

    if (currentAllowance > 0n) {
      const clearError = await this._clearTokenAllowance(this.BYUSD_TOKEN, this.address, this.ZAPPER_CONTRACT_ADDRESS)
      if (clearError) {
        return {
          sending: false,
          error: `Unable to clear previous approval: ${clearError}`,
          hash: null
        }
      }
    }

    const approveReceipt = await this._setTokenAllowance(this.BYUSD_TOKEN, this.ZAPPER_CONTRACT_ADDRESS, MAX_UINT256)
    if (approveReceipt.error || !approveReceipt.hash) {
      return {
        sending: false,
        error: approveReceipt.error ?? "error approving BYUSD spend: check logs",
        hash: approveReceipt.hash
      }
    }

    const allowanceUpdated = await this._waitForAllowance(this.address, this.ZAPPER_CONTRACT_ADDRESS, MAX_UINT256, this.BYUSD_TOKEN)
    if (!allowanceUpdated) {
      return {
        sending: false,
        error: "Approval sent, but confirmation is still pending. Please retry in a moment.",
        hash: approveReceipt.hash
      }
    }

    const preflightError = await this._simulateZapIn(this.address, sendAmount)
    if (preflightError) {
      const cleanupError = await this._clearTokenAllowance(this.BYUSD_TOKEN, this.address, this.ZAPPER_CONTRACT_ADDRESS)
      return {
        sending: false,
        error: cleanupError
          ? `${preflightError} Also unable to reset approval: ${cleanupError}`
          : preflightError,
        hash: null
      }
    }

    const mintCallData = encodeFunctionData({
      abi: [zapIn],
      functionName: "zapIn",
      args: [sendAmount]
    })

    const mintReceipt = await this._submitContractCall(this.ZAPPER_CONTRACT_ADDRESS, mintCallData)
    if (mintReceipt.error || !mintReceipt.hash) {
      const cleanupError = await this._clearTokenAllowance(this.BYUSD_TOKEN, this.address, this.ZAPPER_CONTRACT_ADDRESS)
      if (cleanupError) {
        mintReceipt.error = `${mintReceipt.error ?? "mint failed"}. Also unable to reset approval: ${cleanupError}`
      }
      return mintReceipt
    }

    const cleanupError = await this._clearTokenAllowance(this.BYUSD_TOKEN, this.address, this.ZAPPER_CONTRACT_ADDRESS)
    if (cleanupError) {
      mintReceipt.error = `Mint submitted, but failed to clear leftover approval: ${cleanupError}`
    }

    return mintReceipt
  }

  mintSFLUVFromHONEY = async (amount: string): Promise<TxState | null> => {
    if (!this.address) {
      return {
        sending: false,
        error: "Wallet address is not available",
        hash: null
      }
    }

    let sendAmount: bigint
    try {
      sendAmount = parseUnits(amount, this.HONEY_DECIMALS)
    }
    catch {
      return {
        sending: false,
        error: "Invalid mint amount",
        hash: null
      }
    }
    if (sendAmount <= 0n) {
      return {
        sending: false,
        error: "Mint amount must be greater than zero",
        hash: null
      }
    }

    const walletHasMinterRole = await this._hasMinterRole(this.address)
    if (walletHasMinterRole === null) {
      return {
        sending: false,
        error: "Unable to verify MINTER_ROLE on SFLUV contract",
        hash: null
      }
    }
    if (!walletHasMinterRole) {
      return {
        sending: false,
        error: "Wallet is missing MINTER_ROLE and cannot mint",
        hash: null
      }
    }

    const currentBalance = await this.getBalance(this.HONEY_TOKEN)
    if (currentBalance === null) {
      return {
        sending: false,
        error: "Unable to read Honey balance",
        hash: null
      }
    }
    if (currentBalance < sendAmount) {
      return {
        sending: false,
        error: "Insufficient Honey balance for mint",
        hash: null
      }
    }

    const currentAllowance = await this._getAllowance(this.address, this.SFLUV_TOKEN, this.HONEY_TOKEN)
    if (currentAllowance === null) {
      return {
        sending: false,
        error: "Unable to verify Honey approval status",
        hash: null
      }
    }
    if (currentAllowance > 0n) {
      const clearError = await this._clearTokenAllowance(this.HONEY_TOKEN, this.address, this.SFLUV_TOKEN)
      if (clearError) {
        return {
          sending: false,
          error: `Unable to clear previous approval: ${clearError}`,
          hash: null
        }
      }
    }

    const approveReceipt = await this._setTokenAllowance(this.HONEY_TOKEN, this.SFLUV_TOKEN, MAX_UINT256)
    if (approveReceipt.error || !approveReceipt.hash) {
      return {
        sending: false,
        error: approveReceipt.error ?? "error approving Honey spend: check logs",
        hash: approveReceipt.hash
      }
    }

    const allowanceUpdated = await this._waitForAllowance(this.address, this.SFLUV_TOKEN, MAX_UINT256, this.HONEY_TOKEN)
    if (!allowanceUpdated) {
      return {
        sending: false,
        error: "Approval sent, but confirmation is still pending. Please retry in a moment.",
        hash: approveReceipt.hash
      }
    }

    const mintCallData = encodeFunctionData({
      abi: [depositFor],
      functionName: "depositFor",
      args: [this.address, sendAmount]
    })
    const mintReceipt = await this._submitContractCall(this.SFLUV_TOKEN, mintCallData)
    if (mintReceipt.error || !mintReceipt.hash) {
      const cleanupError = await this._clearTokenAllowance(this.HONEY_TOKEN, this.address, this.SFLUV_TOKEN)
      if (cleanupError) {
        mintReceipt.error = `${mintReceipt.error ?? "mint failed"}. Also unable to reset approval: ${cleanupError}`
      }
      return mintReceipt
    }

    const cleanupError = await this._clearTokenAllowance(this.HONEY_TOKEN, this.address, this.SFLUV_TOKEN)
    if (cleanupError) {
      mintReceipt.error = `Mint submitted, but failed to clear leftover approval: ${cleanupError}`
    }

    return mintReceipt
  }

  send = async (amount: bigint, to: Address): Promise<TxState | null> => {
    if(!this._beforeTx({ allowEOA: true })) return null

    const callData = encodeFunctionData({
      abi: [transfer],
      functionName: "transfer",
      args: [to, amount]
    })

    if (this.type === "eoa") {
      return this._submitEOATransaction(this.SFLUV_TOKEN, callData)
    }

    return this._submitContractCall(this.SFLUV_TOKEN, callData)
  }

  sendBYUSD = async (amount: bigint, to: Address): Promise<TxState | null> => {
    if(!this._beforeTx({ allowEOA: true })) return null

    const callData = encodeFunctionData({
      abi: [transfer],
      functionName: "transfer",
      args: [to, amount]
    })

    if (this.type === "eoa") {
      return this._submitEOATransaction(this.BYUSD_TOKEN, callData)
    }

    return this._submitContractCall(this.BYUSD_TOKEN, callData)
  }

  getBalance = async (token: Address): Promise<bigint | null> => {
    if(!this.initialized) return null
    if(!this.wallet) return null
    if(!this.publicClient) return null
    if(!this.address) return null

    try {
      const statement = {
        address: token,
        abi: [balanceOf],
        functionName: "balanceOf",
        args: [this.address],
      }
      const balance = await this.publicClient.readContract(statement) as bigint
      return balance
    } catch (error) {
      console.error("error reading token balance", error)
      return null
    }
  }

  getBalanceOf = async (token: Address, address: Address): Promise<bigint | null> => {
    if(!this.initialized) return null
    if(!this.wallet) return null
    if(!this.publicClient) return null
    if(!this.address) return null

    try {
      const statement = {
        address: token,
        abi: [balanceOf],
        functionName: "balanceOf",
        args: [address],
      }
      const balance = await this.publicClient.readContract(statement) as bigint
      return balance
    } catch (error) {
      console.error("error reading token balance", error)
      return null
    }
  }

  getGasTokenBalance = async (): Promise<bigint | null> => {
    if(!this.initialized) return null
    if(!this.publicClient) return null
    if(!this.address) return null

    try {
      const balance = await this.publicClient.getBalance({
        address: this.address
      })
      return balance
    }
    catch (error) {
      console.error("error reading gas token balance", error)
      return null
    }
  }

  getGasTokenBalanceFormatted = async (): Promise<number | null> => {
    const b = await this.getGasTokenBalance()
    if(b === null) return null

    const formatted = Number(formatUnits(b, this.CHAIN.nativeCurrency.decimals))
    if (!Number.isFinite(formatted)) return null
    return formatted
  }

  getSFLUVBalanceFormatted = async (): Promise<number | null> => {
    const b = await this.getBalance(this.SFLUV_TOKEN)
    if(b === null) return null

    const d = BigInt(10 ** this.SFLUV_DECIMALS)
    const q = Number(b * 100n / (d)) / 100

    return q
  }

  getBYUSDBalanceFormatted = async (): Promise<number | null> => {
    const b = await this.getBalance(this.BYUSD_TOKEN)
    if(b === null) return null

    const d = 10n ** BigInt(this.BYUSD_DECIMALS)
    const q = Number(b * 100n / (d)) / 100

    return q
  }

  getHoneyBalanceFormatted = async (): Promise<number | null> => {
    if (!this.HONEY_TOKEN || this.HONEY_TOKEN.length !== 42) return null
    const b = await this.getBalance(this.HONEY_TOKEN)
    if(b === null) return null

    const d = 10n ** BigInt(this.HONEY_DECIMALS)
    const q = Number(b * 100n / (d)) / 100

    return q
  }
}
