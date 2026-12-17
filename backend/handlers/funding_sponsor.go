package handlers

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/clientconfig"
	"github.com/SFLuv/app/backend/funding"
	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
)

// sponsorSelector is sponsor() on the Citizen Wallet paymaster.
var sponsorSelector = crypto.Keccak256([]byte("sponsor()"))[:4]

// PaymasterSponsorResolver builds the lookup the funding service uses to find
// the account that actually pays gas, by calling sponsor() on the paymaster
// named in the client config.
//
// It returns nil when the paymaster or RPC is not configured, which leaves the
// funding service on the configured fallback address.
func PaymasterSponsorResolver(config *clientconfig.Config) (funding.SponsorResolver, error) {
	if config == nil {
		return nil, fmt.Errorf("client config is required")
	}
	account, err := config.PrimaryAccount()
	if err != nil {
		return nil, fmt.Errorf("primary account config is unreadable: %w", err)
	}
	paymaster := strings.TrimSpace(account.PaymasterAddress)
	if !common.IsHexAddress(paymaster) {
		return nil, fmt.Errorf("paymaster %q is not an address", paymaster)
	}
	rpcURL := strings.TrimSpace(config.ReadRPCURL())
	if rpcURL == "" {
		return nil, fmt.Errorf("read RPC URL is missing from client config")
	}
	client, err := ethclient.Dial(rpcURL)
	if err != nil {
		return nil, fmt.Errorf("dialing read RPC: %w", err)
	}
	to := common.HexToAddress(paymaster)

	return func(ctx context.Context) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		out, err := client.CallContract(ctx, ethereum.CallMsg{To: &to, Data: sponsorSelector}, nil)
		if err != nil {
			return "", fmt.Errorf("paymaster sponsor(): %w", err)
		}
		if len(out) != 32 {
			return "", fmt.Errorf("paymaster sponsor() returned %d bytes, want 32", len(out))
		}
		sponsor := common.BytesToAddress(out[12:])
		if sponsor == (common.Address{}) {
			return "", fmt.Errorf("paymaster sponsor() returned the zero address")
		}
		return sponsor.Hex(), nil
	}, nil
}

// SetSponsorResolver passes the paymaster sponsor lookup to the funding module.
func (s *FundingService) SetSponsorResolver(resolve funding.SponsorResolver) {
	if s == nil || s.inner == nil {
		return
	}
	s.inner.SetSponsorResolver(resolve)
}
