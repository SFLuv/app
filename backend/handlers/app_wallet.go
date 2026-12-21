package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/SFLuv/app/backend/structs"
	"github.com/SFLuv/app/backend/utils"
)

func (a *AppService) GetWalletsByUser(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	wallets, err := a.db.GetWalletsByUser(r.Context(), *userDid)
	if err != nil {
		a.logger.Logf("error getting wallets for user %s: %s", *userDid, err.Error())
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	bytes, err := json.Marshal(wallets)
	if err != nil {
		a.logger.Logf("error marshalling wallets struct:\n  %#v\nfor user %s: %s", wallets, *userDid, err.Error())
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	w.Write(bytes)
}

func (a *AppService) AddWallet(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		a.logger.Logf("error reading add wallet request body from user %s: %s", *userDid, err.Error())
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	defer r.Body.Close()

	var wallet structs.Wallet
	err = json.Unmarshal(body, &wallet)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	wallet.Owner = *userDid
	id, err := a.recordWallet(r.Context(), &wallet)
	if reason, refused := walletRefusal(err); refused {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(reason))
		return
	}
	if err != nil {
		a.logger.Logf("error adding wallet:\n  %#v\nfor user %s: %s", wallet, *userDid, err.Error())
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	if a.redeemer != nil && a.redeemer.IsEnabled() && !wallet.IsEoa && wallet.SmartIndex != nil && *wallet.SmartIndex == 0 {
		hasApprovedLocation, err := a.db.UserHasAnyApprovedLocation(r.Context(), wallet.Owner)
		if err != nil {
			a.logger.Logf("error checking approved locations for user %s after wallet add: %s", wallet.Owner, err)
		} else if hasApprovedLocation {
			if err := a.redeemer.EnsureMerchantHasRedeemerWallet(r.Context(), wallet.Owner); err != nil {
				a.logger.Logf("error auto-granting redeemer role for user %s after wallet add: %s", wallet.Owner, err)
			}
		}
	}
	// Payouts made to this address before anyone claimed it now belong to
	// somebody.
	//
	// Redemption is unauthenticated, so a reward QR can be scanned to an address
	// with no account behind it. There is nobody to ask for a W-9 in that case,
	// so the money goes out ungated. Attributing those payouts the moment the
	// wallet is linked is what stops that being a permanent way around the
	// annual threshold — redeem to a fresh address, link it afterwards, and
	// otherwise none of it would ever count.
	a.AttributeUnlinkedPayoutsForUser(r, *userDid)

	res := strconv.Itoa(id)

	w.WriteHeader(http.StatusCreated)
	w.Write([]byte(res))
}

func (a *AppService) UpdateWallet(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		a.logger.Logf("error reading update wallet request body from user %s: %s", *userDid, err.Error())
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	var wallet structs.Wallet
	err = json.Unmarshal(body, &wallet)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	wallet.Owner = *userDid

	err = a.db.UpdateWallet(r.Context(), &wallet)
	if err != nil {
		a.logger.Logf("error updating wallet:\n  %#v\nfor user %s: %s", wallet, *userDid, err.Error())
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusCreated)
}

func (a *AppService) LookupWalletOwnerByAddress(w http.ResponseWriter, r *http.Request) {
	userDid := utils.GetDid(r)
	if userDid == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	address := strings.TrimSpace(r.PathValue("address"))
	if address == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	lookup, err := a.db.GetWalletAddressOwnerLookup(r.Context(), address)
	if err != nil {
		a.logger.Logf("error looking up wallet owner by address %s: %s", address, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	response := map[string]any{
		"found":   false,
		"address": address,
	}
	if lookup != nil {
		response["found"] = true
		response["user_id"] = lookup.UserID
		response["is_merchant"] = lookup.IsMerchant
		response["wallet_name"] = lookup.WalletName
		response["address"] = lookup.MatchedAddress
		response["matched_primary_wallet"] = lookup.MatchedPrimaryWallet
		response["matched_payment_wallet"] = lookup.MatchedPaymentWallet
		response["pay_to_address"] = lookup.PayToAddress
		response["tip_to_address"] = lookup.TipToAddress
		if lookup.IsMerchant && strings.TrimSpace(lookup.MerchantName) != "" {
			response["merchant_name"] = strings.TrimSpace(lookup.MerchantName)
		}
	}

	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(response)
}
