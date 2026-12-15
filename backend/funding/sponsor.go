package funding

import (
	"context"
	"strings"
)

// AddressSourcePaymasterSponsor marks an account whose address is whatever the
// paymaster contract currently names as its sponsor.
//
// The sponsor belongs to Citizen Wallet, not us, and they rotate it: on
// 2026-12-15 it moved from 0x4e34…886e to 0x456d…89e3 and the old one was
// drained into the new. A hard-coded address then watched the empty old wallet
// and raised "sponsor at 0 CELO" while the real one held 38 CELO. Asking the
// paymaster each sweep means a rotation needs no config change, and anyone
// funding by hand is shown the address that actually pays.
const AddressSourcePaymasterSponsor = "paymaster_sponsor"

// SponsorResolver returns the paymaster's current sponsor address.
type SponsorResolver func(ctx context.Context) (string, error)

// SetSponsorResolver installs the lookup used by accounts whose address_source
// is paymaster_sponsor. Without one, those accounts use their configured
// address, which is how this behaved before the lookup existed.
func (s *Service) SetSponsorResolver(resolve SponsorResolver) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.sponsorResolver = resolve
	s.mu.Unlock()
}

// accountAddress is the address to read for an account right now, and an error
// to show for it when no address can be had at all.
//
// A failed lookup falls back to the configured address instead of blanking the
// account: the fallback is wrong only after a rotation, and an account shown as
// unknown is not alerted on, which would hide a genuinely empty sponsor behind
// one flaky RPC call.
func (s *Service) accountAddress(ctx context.Context, account Account) (string, string) {
	if account.AddressSource != AddressSourcePaymasterSponsor {
		return account.ResolvedAddress(), ""
	}
	fallback := account.ResolvedAddress()

	s.mu.Lock()
	resolve := s.sponsorResolver
	s.mu.Unlock()
	if resolve == nil {
		if fallback == "" {
			return "", "paymaster sponsor lookup is not available and no address is configured"
		}
		return fallback, ""
	}

	live, err := resolve(ctx)
	live = strings.TrimSpace(live)
	if err != nil || live == "" {
		reason := "empty answer"
		if err != nil {
			reason = err.Error()
		}
		if fallback == "" {
			return "", "could not read the paymaster's sponsor: " + reason
		}
		s.log("funding: could not read the paymaster's sponsor (%s); using the configured %s for %s",
			reason, fallback, account.Name)
		return fallback, ""
	}

	s.noteSponsor(account.Name, live, fallback)
	return live, ""
}

// noteSponsor logs the sponsor once at boot and again whenever it changes, and
// says when the configured fallback has gone stale.
func (s *Service) noteSponsor(name, live, fallback string) {
	s.mu.Lock()
	previous := s.lastSponsor
	s.lastSponsor = live
	s.mu.Unlock()

	if strings.EqualFold(previous, live) {
		return
	}
	switch {
	case previous == "":
		s.log("funding: %s is %s (read from the paymaster)", name, live)
	default:
		s.log("funding: %s ROTATED from %s to %s (read from the paymaster)", name, previous, live)
	}
	if fallback != "" && !strings.EqualFold(fallback, live) {
		s.log("funding: the configured fallback address for %s (%s) is no longer the sponsor; update funding-accounts.json",
			name, fallback)
	}
}
