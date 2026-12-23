package kemypay

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// decimalPattern accepts "49", "49.00", "0.000001": a decimal string, never a float, an exponent or a sign.
var decimalPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

func checkAmount(name, value string, required bool) error {
	if value == "" {
		if required {
			return invalidArgument("%q is required: a decimal string, like \"25.00\".", name)
		}
		return nil
	}
	if !decimalPattern.MatchString(value) {
		return invalidArgument("%q must be a decimal string, like \"25.00\" (no sign, no exponent, a dot for decimals): got %q.", name, value)
	}
	return nil
}

func required(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return invalidArgument("%q is required.", name)
	}
	return nil
}

// pathID checks an id or a code and encodes it for the URL path.
func pathID(name, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", invalidArgument("The %s is required.", name)
	}
	return url.PathEscape(value), nil
}

func pageQuery(page, limit int, extra map[string]string) url.Values {
	q := url.Values{}
	for k, v := range extra {
		if v != "" {
			q.Set(k, v)
		}
	}
	if page > 0 {
		q.Set("page", strconv.Itoa(page))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	return q
}

func decodePage[T any](resp *apiResponse) (*Page[T], error) {
	page := &Page[T]{Response: resp.info}
	if err := decode(resp, &page.Data); err != nil {
		return nil, err
	}
	if len(resp.pagination) > 0 {
		_ = json.Unmarshal(resp.pagination, &page.Pagination)
	}
	return page, nil
}

// ─────────────────────────── Payment sessions ───────────────────────────

// PaymentSessionService manages payment sessions: one payment, paid by crypto (worldwide) or mobile money, on your
// own page with kemypay.js or on the KemyPay hosted page. Docs: https://docs.kemypay.com/guides/payment-sessions
type PaymentSessionService struct{ r *requestor }

// Create creates a payment session (POST /payment-sessions), payable for 15 minutes.
//
// Amount (decimal string) and Currency are required. Reference makes the call idempotent: the same reference with
// the same body returns the same session (HTTP 200); with a different body, a *ConflictError IDEMPOTENCY_CONFLICT.
// Leave Methods empty to offer crypto and mobile money.
func (s *PaymentSessionService) Create(ctx context.Context, params *PaymentSessionParams) (*PaymentSession, error) {
	if params == nil {
		return nil, invalidArgument("The parameters are required (Amount and Currency).")
	}
	if err := checkAmount("amount", params.Amount, true); err != nil {
		return nil, err
	}
	if err := required("currency", params.Currency); err != nil {
		return nil, err
	}
	for _, m := range params.Methods {
		if m != MethodCrypto && m != MethodMobileMoney {
			return nil, invalidArgument("Unknown payment method %q: use kemypay.MethodCrypto or kemypay.MethodMobileMoney.", m)
		}
	}
	return s.write(ctx, "/payment-sessions", params)
}

// Retrieve reads a session with its status up to date (GET /payment-sessions/{id}). Use it as a safety net next to
// the payment_session.completed webhook, never the browser's word alone.
func (s *PaymentSessionService) Retrieve(ctx context.Context, id string) (*PaymentSession, error) {
	p, err := pathID("payment session id", id)
	if err != nil {
		return nil, err
	}
	return s.read(ctx, "/payment-sessions/"+p)
}

// Cancel cancels an open session (POST /payment-sessions/{id}/cancel). A session that is no longer open: a
// *ConflictError PAYMENT_SESSION_CLOSED. A mobile money request already on the customer's phone can still be
// approved: money received always counts.
func (s *PaymentSessionService) Cancel(ctx context.Context, id string) (*PaymentSession, error) {
	p, err := pathID("payment session id", id)
	if err != nil {
		return nil, err
	}
	return s.write(ctx, "/payment-sessions/"+p+"/cancel", nil)
}

// List lists your sessions, newest first, in the mode of your key (GET /payment-sessions). params may be nil.
func (s *PaymentSessionService) List(ctx context.Context, params *PaymentSessionListParams) (*Page[PaymentSession], error) {
	if params == nil {
		params = &PaymentSessionListParams{}
	}
	resp, err := s.r.do(ctx, http.MethodGet, "/payment-sessions", pageQuery(params.Page, params.Limit, map[string]string{"status": params.Status}), nil)
	if err != nil {
		return nil, err
	}
	return decodePage[PaymentSession](resp)
}

func (s *PaymentSessionService) read(ctx context.Context, path string) (*PaymentSession, error) {
	return one[PaymentSession](ctx, s.r, http.MethodGet, path, nil, func(v *PaymentSession, i ResponseInfo) { v.Response = i })
}

func (s *PaymentSessionService) write(ctx context.Context, path string, body any) (*PaymentSession, error) {
	return one[PaymentSession](ctx, s.r, http.MethodPost, path, body, func(v *PaymentSession, i ResponseInfo) { v.Response = i })
}

// one sends a call that returns one object.
func one[T any](ctx context.Context, r *requestor, method, path string, body any, setInfo func(*T, ResponseInfo)) (*T, error) {
	resp, err := r.do(ctx, method, path, nil, body)
	if err != nil {
		return nil, err
	}
	out := new(T)
	if err := decode(resp, out); err != nil {
		return nil, err
	}
	setInfo(out, resp.info)
	return out, nil
}

// ─────────────────────────── Crypto ───────────────────────────

// CryptoAssetService lists the cryptos and networks your key can use. Docs: https://docs.kemypay.com/guides/crypto/overview
type CryptoAssetService struct{ r *requestor }

// List lists the pairs (currency + network) open for your key (GET /crypto/assets). With a test key, Testnet gives
// the test network used. Never hard-code the pairs: they open one by one.
func (s *CryptoAssetService) List(ctx context.Context) ([]CryptoAsset, error) {
	resp, err := s.r.do(ctx, http.MethodGet, "/crypto/assets", nil, nil)
	if err != nil {
		return nil, err
	}
	var out []CryptoAsset
	if err := decode(resp, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// CryptoPaymentService manages crypto payments: a deposit address, the exact amount to send and a hosted page, with
// signed webhooks at every step. Docs: https://docs.kemypay.com/guides/crypto/create-payment
type CryptoPaymentService struct{ r *requestor }

// Create creates a crypto payment (POST /crypto/payments).
//
// Amount is a decimal string in the crypto (never in wei, sun or satoshi), with at most the Decimals of the pair.
// OrderID makes the call idempotent: the same OrderID with the same amount, pair and tolerance returns the existing
// payment (HTTP 200). On TON, always show Memo to your customer.
func (s *CryptoPaymentService) Create(ctx context.Context, params *CryptoPaymentParams) (*CryptoPayment, error) {
	if params == nil {
		return nil, invalidArgument("The parameters are required (Amount, Currency, Network, OrderID).")
	}
	if err := checkAmount("amount", params.Amount, true); err != nil {
		return nil, err
	}
	if err := checkAmount("underpaid_tolerance_percent", params.UnderpaidTolerancePercent, false); err != nil {
		return nil, err
	}
	for _, f := range [][2]string{{"currency", params.Currency}, {"network", params.Network}, {"order_id", params.OrderID}} {
		if err := required(f[0], f[1]); err != nil {
			return nil, err
		}
	}
	return one[CryptoPayment](ctx, s.r, http.MethodPost, "/crypto/payments", params, func(v *CryptoPayment, i ResponseInfo) { v.Response = i })
}

// Retrieve reads a payment with its on-chain transfers and its status history (GET /crypto/payments/{id}).
func (s *CryptoPaymentService) Retrieve(ctx context.Context, id string) (*CryptoPaymentDetail, error) {
	p, err := pathID("crypto payment id", id)
	if err != nil {
		return nil, err
	}
	return one[CryptoPaymentDetail](ctx, s.r, http.MethodGet, "/crypto/payments/"+p, nil, func(v *CryptoPaymentDetail, i ResponseInfo) { v.Response = i })
}

// Cancel cancels a payment while nothing was received (POST /crypto/payments/{id}/cancel). A payment already
// cancelled is returned again. Once money is on its way: an *InvalidRequestError VALIDATION_ERROR.
func (s *CryptoPaymentService) Cancel(ctx context.Context, id string) (*CryptoPayment, error) {
	p, err := pathID("crypto payment id", id)
	if err != nil {
		return nil, err
	}
	return one[CryptoPayment](ctx, s.r, http.MethodPost, "/crypto/payments/"+p+"/cancel", nil, func(v *CryptoPayment, i ResponseInfo) { v.Response = i })
}

// List lists your payments, newest first, in the mode of your key (GET /crypto/payments). Pass the NextCursor of a
// page as Cursor for the next one, or use Iter. params may be nil.
func (s *CryptoPaymentService) List(ctx context.Context, params *CryptoPaymentListParams) (*CursorPage[CryptoPayment], error) {
	if params == nil {
		params = &CryptoPaymentListParams{}
	}
	q := pageQuery(0, params.Limit, map[string]string{"status": params.Status, "cursor": params.Cursor})
	resp, err := s.r.do(ctx, http.MethodGet, "/crypto/payments", q, nil)
	if err != nil {
		return nil, err
	}
	page := &CursorPage[CryptoPayment]{Response: resp.info}
	if err := decode(resp, &page.Data); err != nil {
		return nil, err
	}
	if len(resp.pagination) > 0 {
		var p struct {
			NextCursor *string `json:"next_cursor"`
		}
		if json.Unmarshal(resp.pagination, &p) == nil && p.NextCursor != nil {
			page.NextCursor = *p.NextCursor
		}
	}
	return page, nil
}

// Iter walks every payment matching the filters, page after page (one call per page, only when you reach it):
//
//	it := client.CryptoPayments.Iter(ctx, &kemypay.CryptoPaymentListParams{Status: kemypay.CryptoPaid})
//	for it.Next() {
//		p := it.Current()
//	}
//	if err := it.Err(); err != nil { … }
func (s *CryptoPaymentService) Iter(ctx context.Context, params *CryptoPaymentListParams) *CryptoPaymentIter {
	p := CryptoPaymentListParams{}
	if params != nil {
		p = *params
	}
	return &CryptoPaymentIter{ctx: ctx, svc: s, params: p}
}

// CryptoPaymentIter walks the pages of CryptoPayments.List. Not safe for concurrent use.
type CryptoPaymentIter struct {
	ctx     context.Context
	svc     *CryptoPaymentService
	params  CryptoPaymentListParams
	page    []CryptoPayment
	index   int
	current *CryptoPayment
	done    bool
	err     error
}

// Next moves to the next payment. It returns false at the end or on an error (see Err).
func (it *CryptoPaymentIter) Next() bool {
	for it.index >= len(it.page) {
		if it.done || it.err != nil {
			return false
		}
		page, err := it.svc.List(it.ctx, &it.params)
		if err != nil {
			it.err = err
			return false
		}
		it.page, it.index = page.Data, 0
		it.params.Cursor = page.NextCursor
		it.done = page.NextCursor == ""
	}
	it.current = &it.page[it.index]
	it.index++
	return true
}

// Current is the payment reached by the last call to Next.
func (it *CryptoPaymentIter) Current() *CryptoPayment { return it.current }

// Err is the error that stopped the walk, if any.
func (it *CryptoPaymentIter) Err() error { return it.err }

// ─────────────────────────── Mobile money ───────────────────────────

// MobileMoneyCollectionService manages mobile money payments: your customer gets a prompt on their phone and
// confirms with their PIN. The result arrives by webhook. Docs: https://docs.kemypay.com/guides/collections
type MobileMoneyCollectionService struct{ r *requestor }

// Create requests a payment (POST /mobile-money/collections). Reference makes the call safe to retry: the same
// request again returns the same payment (HTTP 200), your customer is never charged twice.
func (s *MobileMoneyCollectionService) Create(ctx context.Context, params *CollectionParams) (*Collection, error) {
	if params == nil {
		return nil, invalidArgument("The parameters are required (Service, Amount, Currency, PhoneNumber, Reference).")
	}
	if err := checkAmount("amount", params.Amount, true); err != nil {
		return nil, err
	}
	for _, f := range [][2]string{{"service", params.Service}, {"currency", params.Currency}, {"phone_number", params.PhoneNumber}, {"reference", params.Reference}} {
		if err := required(f[0], f[1]); err != nil {
			return nil, err
		}
	}
	return one[Collection](ctx, s.r, http.MethodPost, "/mobile-money/collections", params, func(v *Collection, i ResponseInfo) { v.Response = i })
}

// Retrieve reads a payment and its current status (GET /mobile-money/collections/{code}). Prefer webhooks to polling.
func (s *MobileMoneyCollectionService) Retrieve(ctx context.Context, code string) (*Collection, error) {
	p, err := pathID("mobile money payment code", code)
	if err != nil {
		return nil, err
	}
	return one[Collection](ctx, s.r, http.MethodGet, "/mobile-money/collections/"+p, nil, func(v *Collection, i ResponseInfo) { v.Response = i })
}

// List lists your payments, newest first, in the mode of your key (GET /mobile-money/collections). params may be nil.
func (s *MobileMoneyCollectionService) List(ctx context.Context, params *CollectionListParams) (*Page[Collection], error) {
	if params == nil {
		params = &CollectionListParams{}
	}
	resp, err := s.r.do(ctx, http.MethodGet, "/mobile-money/collections", pageQuery(params.Page, params.Limit, map[string]string{"service": params.Service, "status": params.Status}), nil)
	if err != nil {
		return nil, err
	}
	return decodePage[Collection](resp)
}

// MobileMoneyPaymentLinkService manages mobile money payment links: a page for a fixed amount to share (chat, SMS,
// email), paid once, valid 24 hours. Docs: https://docs.kemypay.com/guides/payment-links
type MobileMoneyPaymentLinkService struct{ r *requestor }

// Create creates a payment link (POST /mobile-money/payment-links). Share its URL.
func (s *MobileMoneyPaymentLinkService) Create(ctx context.Context, params *PaymentLinkParams) (*PaymentLink, error) {
	if params == nil {
		return nil, invalidArgument("The parameters are required (Service, Amount, Currency, Description).")
	}
	if err := checkAmount("amount", params.Amount, true); err != nil {
		return nil, err
	}
	for _, f := range [][2]string{{"service", params.Service}, {"currency", params.Currency}, {"description", params.Description}} {
		if err := required(f[0], f[1]); err != nil {
			return nil, err
		}
	}
	return one[PaymentLink](ctx, s.r, http.MethodPost, "/mobile-money/payment-links", params, func(v *PaymentLink, i ResponseInfo) { v.Response = i })
}

// Retrieve reads a link, its status and, once paid, the payment (GET /mobile-money/payment-links/{code}).
func (s *MobileMoneyPaymentLinkService) Retrieve(ctx context.Context, code string) (*PaymentLink, error) {
	p, err := pathID("payment link code", code)
	if err != nil {
		return nil, err
	}
	return one[PaymentLink](ctx, s.r, http.MethodGet, "/mobile-money/payment-links/"+p, nil, func(v *PaymentLink, i ResponseInfo) { v.Response = i })
}

// Disable closes an active link at once: the page refuses any new payment (POST /mobile-money/payment-links/{code}/disable).
func (s *MobileMoneyPaymentLinkService) Disable(ctx context.Context, code string) (*PaymentLink, error) {
	p, err := pathID("payment link code", code)
	if err != nil {
		return nil, err
	}
	return one[PaymentLink](ctx, s.r, http.MethodPost, "/mobile-money/payment-links/"+p+"/disable", nil, func(v *PaymentLink, i ResponseInfo) { v.Response = i })
}

// List lists your links, newest first, in the mode of your key (GET /mobile-money/payment-links). params may be nil.
func (s *MobileMoneyPaymentLinkService) List(ctx context.Context, params *PaymentLinkListParams) (*Page[PaymentLink], error) {
	if params == nil {
		params = &PaymentLinkListParams{}
	}
	resp, err := s.r.do(ctx, http.MethodGet, "/mobile-money/payment-links", pageQuery(params.Page, params.Limit, map[string]string{"service": params.Service, "status": params.Status}), nil)
	if err != nil {
		return nil, err
	}
	return decodePage[PaymentLink](resp)
}
