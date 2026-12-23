# Changelog

All notable changes to kemypay-go are listed here. The project follows [Semantic Versioning](https://semver.org).

## 0.1.0 — 2026-12-23

First release of the official KemyPay library for Go.

- `kemypay.NewClient(secretKey, options...)`: secret keys only (`sk_test_…`, `sk_live_…`), a publishable key is refused.
- Payment sessions: `Create`, `Retrieve`, `Cancel`, `List` (crypto and mobile money in one payment).
- Crypto: `CryptoAssets.List`, `CryptoPayments.Create`, `Retrieve`, `Cancel`, `List` and a cursor iterator.
- Mobile money: `MobileMoneyCollections.Create`, `Retrieve`, `List`; `MobileMoneyPaymentLinks.Create`, `Retrieve`,
  `Disable`, `List`.
- `webhook.ConstructEvent`: HMAC-SHA256 signature on the raw body, 5-minute tolerance, typed event data.
- `kemypay.CheckPublishableKey`: refuses a secret key before a key is sent to a page or an app.
- Typed errors (`*kemypay.Error` and one type per case), usable with `errors.As`; keys never appear in an error.
- Amounts are decimal strings, checked before sending.
- Retries with growing waits for reads (GET) only; a POST is never sent twice by the SDK.
- Options: `WithHTTPClient`, `WithTimeout`, `WithMaxRetries`, `WithMaxRetryDelay`, `WithBaseURL`.
- Zero dependencies outside the Go standard library. Go 1.22 or later.
- Example: `examples/checkout`, a `net/http` shop with kemypay.js (crypto first, then mobile money) and verified
  webhooks.
