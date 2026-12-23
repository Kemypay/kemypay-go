# KemyPay Go

**Get paid in crypto by customers anywhere in the world, and by mobile money where that is how they pay. From your Go
server, in a few lines, with typed structs and verified webhooks.**

[![Go Reference](https://pkg.go.dev/badge/github.com/Kemypay/kemypay-go.svg)](https://pkg.go.dev/github.com/Kemypay/kemypay-go)

`github.com/Kemypay/kemypay-go` is the official Go library of the [KemyPay](https://kemypay.com) API, for your server.
It creates payments with your **secret key** and verifies the webhooks KemyPay sends you. In the browser, use
[kemypay.js](https://docs.kemypay.com/guides/kemypay-js) with your publishable key.

- **Crypto, worldwide**: stablecoins (USDT, USDC) and major coins on the networks your customers already use. You get
  the deposit address, the exact amount to send and a hosted page.
- **Mobile money**, in the countries where people pay from their phone: the customer approves on their phone.
- **Payment sessions**: one payment, crypto and mobile money, on your own page (kemypay.js) or on the KemyPay hosted
  page, in 38 languages.
- **Idiomatic Go**: `context.Context` on every call, typed structs, typed errors for `errors.As`, functional options.
- **Safe by default**: amounts are decimal strings (checked before sending), reads are retried for you, writes are
  never sent twice, your keys never appear in an error.
- **Zero dependencies**: only the Go standard library (`net/http`, `crypto/hmac`). Go 1.22 or later.

```go
client, err := kemypay.NewClient(os.Getenv("KEMYPAY_SECRET_KEY"))
if err != nil {
	log.Fatal(err)
}

// One payment, crypto (worldwide) and mobile money: send the customer to the hosted page
session, err := client.PaymentSessions.Create(ctx, &kemypay.PaymentSessionParams{
	Amount:    "49.00",      // always a string
	Currency:  "USD",
	Reference: "order-1042", // idempotent: a retry never creates a second payment
})
if err != nil {
	return err
}
http.Redirect(w, r, session.URL, http.StatusSeeOther)
```

> **See it running first:** the [checkout example](#the-checkout-example) (payment session on the server, kemypay.js in
> the page, verified webhooks) runs on your machine in 5 minutes.

## Contents

- [What you can collect](#what-you-can-collect)
- [Install](#install)
- [Quick start](#quick-start)
- [The checkout example](#the-checkout-example)
- [Webhooks](#webhooks)
- [Errors](#errors)
- [Retries and idempotency](#retries-and-idempotency)
- [Lists and pagination](#lists-and-pagination)
- [Configuration](#configuration)
- [Test mode](#test-mode)
- [Going live](#going-live)
- [Security](#security)
- [API coverage](#api-coverage)
- [Support](#support)

## What you can collect

You price in **your** currency (USD by default, EUR or another one), and the customer pays the way they already pay.

### Crypto, from customers anywhere in the world

Stablecoins and major coins, on the networks people already use. KemyPay converts your price, gives the exact amount
to send (network fee included), the address and a QR code, watches the network and tells you when the money is in.

| Network | Cryptos |
|---|---|
| Tron | USDT, TRX |
| Ethereum | USDC, ETH, USDT |
| Base | USDC, ETH |
| Arbitrum | USDC, ETH, USDT |
| Optimism | USDC, ETH, USDT |
| BNB Chain | BNB, USDT, USDC |
| Polygon | USDC, POL, USDT |
| Solana | USDC, SOL, USDT |
| TON | TON, USDT |
| Bitcoin, Litecoin, Dogecoin | BTC, LTC, DOGE |

This is the catalog: pairs are opened one by one. The pairs open for your key right now come from
`client.CryptoAssets.List(ctx)` (and, inside a session, from kemypay.js): never hard-code them. Details:
[Crypto payments](https://docs.kemypay.com/guides/crypto/overview).

### Mobile money, where that is how people pay

The customer types their phone number and approves the payment on their phone. **12 countries, 24 operators**:

| Country | Operators |
|---|---|
| Benin | MTN, Moov |
| Cameroon | MTN, Orange |
| Congo-Brazzaville | MTN, Airtel |
| Côte d'Ivoire | MTN, Orange |
| DR Congo | Vodacom M-Pesa, Airtel, Orange |
| Gabon | Airtel, Moov |
| Kenya | M-Pesa |
| Rwanda | MTN, Airtel |
| Senegal | Orange, Free |
| Sierra Leone | Orange |
| Uganda | MTN, Airtel |
| Zambia | MTN, Airtel, Zamtel |

Operators open, close and change their limits: the live list, with limits and decimals per operator, is in
[Supported countries](https://docs.kemypay.com/supported-countries/mobile-money) and
`GET /v1/mobile-money/countries`.

## Install

```bash
go get github.com/Kemypay/kemypay-go
```

Go 1.22 or later. No other dependency.

## Quick start

Get your test secret key (`sk_test_…`) in **Developers → API keys** of your KemyPay space. Test mode works right away.

### 1. Payment sessions (crypto and mobile money)

The simplest way to get paid: one session, and the customer chooses crypto or mobile money.

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	kemypay "github.com/Kemypay/kemypay-go"
)

func main() {
	client, err := kemypay.NewClient(os.Getenv("KEMYPAY_SECRET_KEY"))
	if err != nil {
		log.Fatal(err)
	}
	session, err := client.PaymentSessions.Create(context.Background(), &kemypay.PaymentSessionParams{
		Amount:    "49.00", // a decimal string, from your database
		Currency:  "USD",
		Reference: "order-1042",
		ReturnURL: "https://acmeshop.example/thanks",
		// Methods: []string{kemypay.MethodCrypto}, // leave empty for crypto AND mobile money
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(session.URL)          // the hosted page, or…
	fmt.Println(session.ClientSecret) // …give this to kemypay.js in your own page
}
```

Then confirm the payment on your server with the `payment_session.completed` [webhook](#webhooks), and
`client.PaymentSessions.Retrieve(ctx, id)` as a safety net.

### 2. Crypto payments

When you want the address and the amount yourself (your own page, an invoice, a bot):

```go
payment, err := client.CryptoPayments.Create(ctx, &kemypay.CryptoPaymentParams{
	Amount:   "25.00", // in the crypto, never in its smallest unit
	Currency: "USDT",
	Network:  "TRON",
	OrderID:  "order-1043", // idempotent, used forever
})
// payment.Address, payment.AmountToPay (network fee included), payment.CheckoutURL
// On TON, always show payment.Memo to your customer.
```

### 3. Mobile money

```go
collection, err := client.MobileMoneyCollections.Create(ctx, &kemypay.CollectionParams{
	Service:     "acme-shop",     // the code of your service
	Amount:      "5000",
	Currency:    "XAF",
	PhoneNumber: "237670000789",  // test number: paid at once
	Reference:   "order-1044",    // safe to retry: the customer is never charged twice
})
// collection.Status is "processing": the customer approves on their phone, the result comes by webhook.
```

Or a link to share by chat, SMS or email, paid once, valid 24 hours:

```go
link, err := client.MobileMoneyPaymentLinks.Create(ctx, &kemypay.PaymentLinkParams{
	Service: "acme-shop", Amount: "5000", Currency: "XAF", Description: "Order 1045",
})
fmt.Println(link.URL)
```

## The checkout example

[`examples/checkout`](examples/checkout) is a complete one-product shop, **Acme Shop**, with `net/http` only: no
framework, no database, one binary (the page is embedded with `go:embed`).

1. `main.go` sets the price **on the server** (`9.00 USD`, or `5000 XAF` as a second example) and creates a payment
   session with your secret key.
2. The page gets only the session's `client_secret` and your publishable key, and lets the customer pay with
   [kemypay.js](https://docs.kemypay.com/guides/kemypay-js): **crypto first** (network, exact amount, address, QR
   code, live status), or **mobile money** (country, operator, phone number, approval on the phone). Or it sends the
   customer to the KemyPay hosted page.
3. The signed `payment_session.completed` webhook marks the order paid, **once**. The thank-you page asks the server,
   never the browser.

```bash
cd examples/checkout
cp .env.example .env    # paste sk_test_…, pk_test_… and whsec_…
go run .
```

Open [http://localhost:4242](http://localhost:4242), click **Pay now**, then **Show the payment address**. Step by
step, with test phone numbers and webhooks through a tunnel: [examples/checkout/README.md](examples/checkout/README.md).

**Your page, built with kemypay.js** (desktop and phone):

<p align="center"><img src="docs/screenshots/example-crypto.png" alt="Acme Shop example: USDT on Tron, exact amount, address and QR code" width="720"></p>
<p align="center"><sub>Crypto: the customer picks a network and a crypto, and gets the exact amount, the address and a QR code. The page follows the payment by itself.</sub></p>

<p align="center"><img src="docs/screenshots/example-crypto-mobile.png" alt="The same crypto step on a phone" width="300"></p>
<p align="center"><sub>The same step on a phone (390 px).</sub></p>

<p align="center"><img src="docs/screenshots/example-mobile-money.png" alt="Acme Shop example: mobile money with country, operator and phone number" width="720"></p>
<p align="center"><sub>Mobile money, here in XAF: country, operator, phone number. The customer approves on their phone.</sub></p>

<p align="center"><img src="docs/screenshots/example-thanks.png" alt="Thank-you page: the order is paid" width="720"></p>
<p align="center"><sub>The thank-you page: the order is confirmed by your server (webhook, and the API as a safety net), never by the browser.</sub></p>

**Or the KemyPay hosted page** (`http.Redirect(w, r, session.URL, http.StatusSeeOther)`), with nothing to build:

<p align="center"><img src="docs/screenshots/hosted-page-crypto.png" alt="Hosted page, crypto step: USDT on Tron, QR code and countdown" width="720"></p>
<p align="center"><sub>Crypto on the hosted page: exact amount, address, QR code, countdown and live status.</sub></p>

<p align="center"><img src="docs/screenshots/hosted-page-mobile-money.png" alt="Hosted page, mobile money step: choose your country" width="720"></p>
<p align="center"><sub>Mobile money on the hosted page: the customer picks their country and operator, then approves on their phone.</sub></p>

<sub>Screenshots taken in test mode. The example screenshots use a local stand-in for the API; the address shown is not a real one.</sub>

## Webhooks

KemyPay signs every delivery with your endpoint secret (`whsec_…`, in **Developers → Webhooks**). Verify it in one
line, on the **raw** body, then process each event `ID` once:

```go
import "github.com/Kemypay/kemypay-go/webhook"

http.HandleFunc("/webhooks/kemypay", func(w http.ResponseWriter, r *http.Request) {
	event, err := webhook.ConstructEventFromRequest(r, os.Getenv("KEMYPAY_WEBHOOK_SECRET"))
	if err != nil {
		http.Error(w, "invalid signature", http.StatusBadRequest) // never trust it
		return
	}
	if alreadyProcessed(event.ID) { // deliveries can be repeated: the ID stays the same
		w.WriteHeader(http.StatusOK)
		return
	}
	switch event.Type {
	case webhook.PaymentSessionCompleted:
		session, _ := event.PaymentSession()
		if !event.IsLive() { /* test event: never ship a real order */ }
		if !session.Payment.IsFullyPaid() {
			// crypto wrong_amount or paid_late: the money is on your balance, decide yourself
		}
		fulfil(*session.Reference)
	case webhook.CollectionCompleted, webhook.CollectionFailed:
		collection, _ := event.Collection()
		_ = collection
	case webhook.CryptoPaymentPaid:
		payment, _ := event.CryptoPayment() // ObjectVersion: ignore an older event than the one you processed
		_ = payment
	default:
		// other event types: answer 2xx and ignore them
	}
	w.WriteHeader(http.StatusOK) // answer 2xx fast, or KemyPay retries
})
```

- The header is `X-KemyPay-Signature: t=<timestamp>,v1=<HMAC-SHA256 of "timestamp.body">`; the comparison runs in
  constant time.
- Deliveries older or newer than **5 minutes** are refused (`webhook.WithTolerance` to change it).
- Already have the body? `webhook.ConstructEvent(body, r.Header.Get(webhook.SignatureHeader), secret)`.
- Errors: `*webhook.SignatureVerificationError` (do not trust it) and `*webhook.PayloadError` (signed, but not a
  KemyPay event). Answer `400` to both. Neither contains your secret.
- In your tests, `webhook.GenerateTestHeader(body, secret, 0)` builds a valid header.

## Errors

Every error returned by the client is a typed error that wraps a `*kemypay.Error`: match on its `Code` (stable), never
on the message.

```go
_, err := client.PaymentSessions.Create(ctx, params)

var kerr *kemypay.Error
if errors.As(err, &kerr) {
	log.Printf("KemyPay %s (HTTP %d, request %s): %s", kerr.Code, kerr.HTTPStatus, kerr.RequestID, kerr.Message)
}

var invalid *kemypay.InvalidRequestError
if errors.As(err, &invalid) {
	for field, message := range invalid.FieldErrors() { // VALIDATION_ERROR
		fmt.Println(field, message)
	}
}
```

| Type | When | Examples of `Code` |
|---|---|---|
| `*AuthenticationError` | 401, or a key that is not a secret key | `AUTHENTICATION_FAILED`, `INVALID_API_KEY` |
| `*PermissionError` | 403 | `IP_NOT_ALLOWED`, `BUSINESS_NOT_VERIFIED`, `CRYPTO_NOT_ENABLED` |
| `*NotFoundError` | 404 | `RESOURCE_NOT_FOUND` (check the id and test / live mode) |
| `*ConflictError` | 409 | `IDEMPOTENCY_CONFLICT`, `PAYMENT_SESSION_CLOSED` |
| `*InvalidRequestError` | 400, 422, or refused by the SDK before sending | `VALIDATION_ERROR`, `INVALID_ARGUMENT` |
| `*RateLimitError` | 429 | `RATE_LIMIT_EXCEEDED` (wait `RetryAfter()` seconds) |
| `*APIError` | 5xx, or an answer that is not from KemyPay | `INTERNAL_ERROR`, `API_ERROR` |
| `*ConnectionError` | no answer | `NETWORK_ERROR`, `TIMEOUT`, `ABORTED` (your context was cancelled) |

`Details` carries what the API sends (invalid fields, `retry_after`, `reason`…). Quote `RequestID` when you write to
[hi@kemypay.com](mailto:hi@kemypay.com). A `*ConnectionError` wraps its cause: `errors.Is(err, context.Canceled)` works.

## Retries and idempotency

- **Reads (GET)** are retried for you after a network error, a timeout, a 5xx answer or a 429: 2 retries by default,
  waiting 0.5 s, then 1 s (doubled each time, capped at 8 s; a 429 waits what the API asks). Every attempt sends a new
  `X-Request-ID`.
- **Writes (POST) are never retried by the SDK**, so nothing is ever created twice behind your back. If a creation
  fails with a `*ConnectionError`, send it again yourself **with the same `Reference` (or `OrderID`)**: KemyPay returns
  the same object (HTTP 200) instead of a new one. The same reference with a different body gives a `*ConflictError`
  `IDEMPOTENCY_CONFLICT`.
- Your own request id for one call: `client.PaymentSessions.Retrieve(kemypay.WithRequestID(ctx, "order-1042-check"), id)`.

## Lists and pagination

```go
page, err := client.PaymentSessions.List(ctx, &kemypay.PaymentSessionListParams{Status: kemypay.SessionCompleted, Limit: 50})
for _, s := range page.Data { /* … */ }
if page.HasMore() { /* Page: page.Pagination.Page + 1 */ }

// Crypto payments use a cursor; Iter walks every page for you
it := client.CryptoPayments.Iter(ctx, &kemypay.CryptoPaymentListParams{Status: kemypay.CryptoPaid})
for it.Next() {
	fmt.Println(it.Current().OrderID, it.Current().AmountReceived)
}
if err := it.Err(); err != nil { /* … */ }
```

## Configuration

```go
client, err := kemypay.NewClient(os.Getenv("KEMYPAY_SECRET_KEY"),
	kemypay.WithTimeout(15*time.Second),     // per attempt; default 30 s
	kemypay.WithMaxRetries(3),               // reads only; default 2, 0 turns retries off
	kemypay.WithMaxRetryDelay(5*time.Second), // default 8 s
	kemypay.WithHTTPClient(myHTTPClient),    // proxy, tracing, custom transport…
)
```

| Option | Default | Meaning |
|---|---|---|
| `WithBaseURL` | `https://api.kemypay.com/v1` | Same for test and live keys. `https://` only (`http://` for localhost, for your own tests). |
| `WithTimeout` | `30s` | Longest time for one HTTP attempt. Your `context` can cut it shorter. |
| `WithMaxRetries` | `2` | Retries of a read (GET). 0 to 10. |
| `WithMaxRetryDelay` | `8s` | Longest wait between two retries. |
| `WithHTTPClient` | built in | Your own `*http.Client`. The built-in one never follows a redirect with your key. |

The client is safe for concurrent use: create it once and share it.

## Test mode

Use your `sk_test_` key (and `pk_test_` in the page): payments, sessions and webhooks behave like live, **without real
money**, and the hosted page shows a "Test mode" banner.

- **Crypto** test payments run on public test networks (Tron Nile, Base Sepolia…) with free test coins: real delays,
  real events. `CryptoAssets.List` gives the test network of each pair in `Testnet`.
- **Mobile money** is simulated: the last 3 digits of the phone number choose the result (`789` paid, `049`
  insufficient balance, `129` pending about 60 seconds then paid…). See [Test mode](https://docs.kemypay.com/test-mode).
- **Webhooks without paying**: `POST /v1/webhooks/{code}/test-event` with `{"event": "payment_session.completed"}`
  sends a signed test event to your endpoint.

## Going live

1. Your business is verified by our team; live crypto is opened for your account on request
   ([hi@kemypay.com](mailto:hi@kemypay.com)).
2. Live keys: `sk_live_…` on your server (turn on the IP allowlist with your servers' IP addresses), `pk_live_…` in
   your page.
3. Your `https://` domains in the allowed domains of the live publishable key (if you use kemypay.js).
4. A live webhook endpoint (`payment_session.*`, and `crypto.payment.*` or `mobile_money.collection.*` if you use them)
   and its `whsec_…` on your server. Check `event.IsLive()` before delivering.
5. Orders fulfilled from the webhook, once per event `ID`, never from a redirect alone.

Full checklist: [Go live](https://docs.kemypay.com/guides/checkout/go-live).

## Security

- **The secret key stays on your server.** `NewClient` refuses a publishable key (`pk_…`), and
  `kemypay.CheckPublishableKey(key)` refuses a secret key before you send a key to a page or an app:

  ```go
  pk, err := kemypay.CheckPublishableKey(os.Getenv("KEMYPAY_PUBLISHABLE_KEY"))
  ```

- **The amount comes from your database**, never from the browser.
- **Confirm payments on the server** (webhook + `Retrieve`), never from a redirect alone.
- **Verify every webhook** on the raw body; process each event `ID` once.
- Errors never contain a key, a client secret or a webhook secret (they are masked if the API ever echoes one).

## API coverage

| Service | Methods | API |
|---|---|---|
| `PaymentSessions` | `Create`, `Retrieve`, `Cancel`, `List` | `/payment-sessions` |
| `CryptoAssets` | `List` | `/crypto/assets` |
| `CryptoPayments` | `Create`, `Retrieve`, `Cancel`, `List`, `Iter` | `/crypto/payments` |
| `MobileMoneyCollections` | `Create`, `Retrieve`, `List` | `/mobile-money/collections` |
| `MobileMoneyPaymentLinks` | `Create`, `Retrieve`, `Disable`, `List` | `/mobile-money/payment-links` |
| `webhook` | `ConstructEvent`, `ConstructEventFromRequest`, `VerifySignature`, `ComputeSignature`, `GenerateTestHeader` | signed events |

The browser endpoints (`/public/payment-sessions/…`, publishable key) are covered by kemypay.js.

## Development

```bash
go vet ./...
go test -race ./...   # no network call, no real key: a local fake API (httptest)
```

## Support

- Documentation: [docs.kemypay.com](https://docs.kemypay.com)
- Email: [hi@kemypay.com](mailto:hi@kemypay.com), with the request id of the call (`kerr.RequestID`).

## License

MIT, © Kemite Group, LLC. See [LICENSE](LICENSE).
