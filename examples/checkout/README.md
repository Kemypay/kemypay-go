# KemyPay checkout example (Go, net/http)

A complete, minimal shop that gets paid **in crypto by customers anywhere in the world, and by mobile money**, with
kemypay-go on the server and [kemypay.js](https://docs.kemypay.com/guides/kemypay-js) in the browser. No framework,
no database, no dependency: `net/http` and one binary (the page is embedded with `go:embed`). Everything runs in
**test mode**: no real money moves.

<p align="center"><img src="../../docs/screenshots/example-crypto.png" alt="Acme Shop: crypto payment with exact amount, address and QR code" width="720"></p>
<p align="center"><sub>Crypto first: the customer picks a network and a crypto, and gets the exact amount, the address and a QR code.</sub></p>

<p align="center"><img src="../../docs/screenshots/example-mobile-money.png" alt="Acme Shop: mobile money with country, operator and phone number" width="720"></p>
<p align="center"><sub>Mobile money (here in XAF): country, operator, phone number, approval on the phone.</sub></p>

<p align="center"><img src="../../docs/screenshots/example-crypto-mobile.png" alt="The crypto step on a phone" width="300"></p>
<p align="center"><sub>The same page on a phone.</sub></p>

What it shows:

| Feature | Where |
|---|---|
| Create a payment session with the **secret key**, the price set **on the server** | `main.go` → `handleCheckout` |
| **Payment methods**: crypto and mobile money by default, or only one (`Methods`) | `main.go` → `validMethods`, `public/app.js` |
| Send the **publishable key** to the page, never the secret key (`kemypay.CheckPublishableKey`) | `main.go` → `main`, `handleConfig` |
| **Crypto**: network and crypto, exact amount, address, QR code, memo, wallet link, live status | `public/app.js` → `loadCrypto`, `showCrypto`, `follow` |
| **Mobile money**: country, operator, total, phone number, approval, failure and retry | `public/app.js` → `fillOperators`, `mm-form` |
| **Language**: the `locale` option of kemypay.js (38 languages), right to left for Arabic and Hebrew | `public/app.js` → `makeClient` |
| **Hosted page**: `redirectToCheckout`, in the chosen language | `public/app.js` → `hosted` |
| **Webhooks** in one line (`webhook.ConstructEventFromRequest`), each event processed once | `main.go` → `handleWebhook`, `processEvent` |
| **Thank-you page** that asks the server (webhook + `PaymentSessions.Retrieve`), never trusts the browser | `public/thanks.html`, `main.go` → `handleOrder` |
| Typed API errors with code and request id, never a key | `main.go` → `sendAPIError` |

Files:

- `main.go`: the whole server side (routes, checkout, order status, webhooks), with an in-memory store of orders and
  processed webhook events (use your database in production).
- `main_test.go`: the checkout and the webhook against a local fake API (`go test ./...`).
- `public/`: the payment page (`index.html`, `app.js`, `style.css`) and the thank-you page (`thanks.html`), using
  kemypay.js with your **publishable key** only.

## Run it in 5 minutes

**You need:** Go 1.22 or later and a KemyPay business account (test mode works right away).

### 1. Get your test keys

In your KemyPay space, open **Developers → API keys** and copy:

- the test **secret key** `sk_test_…` (server only);
- the test **publishable key** `pk_test_…` (browser).

`localhost` and `127.0.0.1` are always allowed for test publishable keys, and test secret keys work from any IP
address: nothing else to configure.

### 2. Configure

```bash
cd examples/checkout
cp .env.example .env
```

Open `.env` and paste your keys (the file is ignored by Git: never commit it):

```bash
KEMYPAY_SECRET_KEY=sk_test_...
KEMYPAY_PUBLISHABLE_KEY=pk_test_...
KEMYPAY_WEBHOOK_SECRET=whsec_...   # step 4
```

Environment variables, when set, win over `.env`.

### 3. Start it and pay

```bash
go run .
```

Open [http://localhost:4242](http://localhost:4242). Choose:

- **Currency**: `USD` (9.00, the default) or `XAF` (5000). Both offer crypto and mobile money. The price is set by the
  server: the browser only sends the currency.
- **Payment methods**: *Crypto and mobile money* (the default), *Crypto only* or *Mobile money only*. The server sends
  `Methods` to KemyPay; the page, and the hosted page, then show only what is allowed.
- **Language of the payment**: one of the 38 languages, or the browser language.

Then click **Pay now** and:

- **Crypto**: choose a network and a crypto, click **Show the payment address**. You get the exact amount (network fee
  included), the address, a QR code, the memo when the network needs one, and the deadline. In test mode, pairs run
  on public test networks (for example USDT on Tron Nile): send the exact amount from a test wallet with free test
  coins from the network's faucet. The page shows "Payment seen…" within seconds, then redirects when it is paid.
- **Mobile money**: pick a country and an operator, type a test number, click **Pay by mobile money**. Nothing reaches
  a phone in test mode; the **last 3 digits** choose the outcome:

  | Number (Cameroon) | Outcome |
  |---|---|
  | `670000789` | Paid at once |
  | `670000129` | Pending about 60 seconds, then paid |
  | `670000049` | Failed: insufficient balance (try again with `…789` on the same session) |
  | `670000039` | Failed: not approved |

- Or click **Pay on the KemyPay hosted page** to use the ready-made page instead, in the chosen language.

When the session is paid, the page goes to `thanks.html`, which asks **your server** whether the order is paid. The
server knows it from the webhook (step 4) or, as a safety net, by reading the session with the secret key.

<p align="center"><img src="../../docs/screenshots/example-thanks.png" alt="Thank-you page: the order is paid" width="720"></p>

### 4. Receive webhooks (recommended)

KemyPay must reach your server over HTTPS to send webhooks. Expose port 4242 with any HTTPS tunnel, for example:

```bash
cloudflared tunnel --url http://localhost:4242
```

Then, in **Developers → Webhooks**, add the endpoint `https://<your-tunnel>/webhooks/kemypay` with the
`payment_session.*` events, copy its signing secret `whsec_…` into `.env`, and restart the server.

Send yourself a test event without paying:

```bash
curl -X POST https://api.kemypay.com/v1/webhooks/<endpoint code>/test-event \
  -H "Authorization: Bearer $KEMYPAY_SECRET_KEY" \
  -H "Content-Type: application/json" \
  -d '{"event": "payment_session.completed"}'
```

The server logs `Webhook payment_session.completed (test) …`. A delivery with a wrong signature is answered `400`.

## How the pieces fit

```
Browser                          main.go (sk_test_…)                      KemyPay API
───────                          ───────────────────                      ───────────
click "Pay now"  ──────────────▶ POST /api/checkout {currency, methods} ─▶ PaymentSessions.Create()
                                 (amount from the server's price list)    amount, currency, methods, reference
                 ◀────────────── { order, client_secret, url } ◀───────── PaymentSession
KemyPay('pk_test_…', { locale })
retrieveSession / getCryptoOptions / payWithCrypto / payWithMobileMoney / pollSession
                 ───────────────────────────────────────────────────────▶ /v1/public/payment-sessions/{id}
redirect to /thanks.html ──────▶ GET /api/orders/{ref}  (paid?)
                                 POST /webhooks/kemypay ◀──────────────── payment_session.completed (signed)
                                 → webhook.ConstructEventFromRequest, fulfil once
```

What to copy into your own project:

1. **Create the session on your server** (`handleCheckout`):

   ```go
   session, err := client.PaymentSessions.Create(ctx, &kemypay.PaymentSessionParams{
       Amount:    order.Total,              // a string, from your database
       Currency:  "USD",
       Reference: "order-" + order.ID,      // retries return the same session
       // Methods: []string{kemypay.MethodCrypto}, // leave empty for crypto and mobile money
   })
   ```

2. **Give the browser only `session.ClientSecret`** (or redirect to `session.URL`). Never the secret key.
3. **Pay in the browser** with kemypay.js (`public/app.js`), in the customer's language (`locale`).
4. **Fulfil the order on your server** when the signed `payment_session.completed` webhook arrives
   (`handleWebhook`), once per order: deliveries can be repeated, so remember `event.ID`. For crypto, check
   `session.Payment.IsFullyPaid()` (`paid` / `paid_over`); `wrong_amount` and `paid_late` also complete the session.
   Reading the session with `PaymentSessions.Retrieve` is a good safety net.

## Going live

1. Your business is verified by our team, and live crypto is opened for your account (write to
   [hi@kemypay.com](mailto:hi@kemypay.com)).
2. Switch to your live keys (`sk_live_…`, `pk_live_…`) and add your server's IP address to the IP allowlist.
3. Add your website's domain to the **allowed domains** of the live publishable key (`https://acmeshop.example`).
4. Add a live webhook endpoint and its `whsec_…`, and check `event.IsLive()` before shipping.
5. Replace the in-memory store with your database, and run behind HTTPS.

This example refuses live keys on purpose. Full checklist:
[Go live](https://docs.kemypay.com/guides/checkout/go-live).

## Need help?

Email [hi@kemypay.com](mailto:hi@kemypay.com) with the request id shown in the error, or read the docs at
[docs.kemypay.com](https://docs.kemypay.com).
