# seed-merchant

Promotes a signed-in account to a merchant that owns an approved location, so
the merchant surfaces (mobile and web) can be tested. Exists because nobody can
sign in as the mock merchants. This promotes the account you CAN sign in as,
creating or approving a location for it directly in the local database.

```
./scripts/seed-merchant/seed-merchant.sh <did:privy:...>
```
