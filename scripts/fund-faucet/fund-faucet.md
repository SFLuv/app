# fund-faucet

Tops the local faucet up with SFLUV from another holder on the fork, for when
testing has drained the balance dev-up gave it. An empty
faucet is the single most common reason a payout fails for a reason unrelated
to the code being tested.

anvil forks the real chain, so it impersonates a real holder at zero cost; the
transfer exists only on the local fork. Set `ALL_DONORS=1` to drain every
discoverable holder. If donors run dry entirely, use mint-to-faucet instead.

```
./scripts/fund-faucet/fund-faucet.sh
```
