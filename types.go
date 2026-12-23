package kemypay

// Types of the KemyPay API objects covered by this SDK, written from the OpenAPI contract
// (https://docs.kemypay.com/api-reference).
//
// Every amount is a decimal string in the unit of its currency ("49.00" USD, "25.000000" USDT), never a float and
// never in the smallest unit. Every date is an ISO 8601 string, for example "2026-12-22T10:05:00+00:00".

// Payment methods of a payment session.
const (
	MethodCrypto      = "crypto"
	MethodMobileMoney = "mobile_money"
)

// Who pays the mobile money fee.
const (
	FeeBearerMerchant = "merchant"
	FeeBearerCustomer = "customer"
)

// Metadata is up to 10 keys with text values. Never shown to the customer.
type Metadata map[string]string

// ResponseInfo describes the API answer an object came from.
type ResponseInfo struct {
	// HTTPStatus of the answer: 201 for a creation, 200 for a replay of the same reference, or a read.
	HTTPStatus int
	// RequestID of the call. Quote it when you write to hi@kemypay.com.
	RequestID string
	// Mode of the key: "test" or "live".
	Mode string
}

// Pagination of the lists that use page numbers.
type Pagination struct {
	Page  int `json:"page"`
	Limit int `json:"limit"`
	Total int `json:"total"`
	Pages int `json:"pages"`
}

// Page is one page of a list that uses page numbers.
type Page[T any] struct {
	Data       []T
	Pagination Pagination
	Response   ResponseInfo
}

// HasMore reports whether a next page exists.
func (p *Page[T]) HasMore() bool { return p.Pagination.Page < p.Pagination.Pages }

// CursorPage is one page of a list that uses a cursor.
type CursorPage[T any] struct {
	Data []T
	// NextCursor goes back as Cursor for the next page. Empty on the last page.
	NextCursor string
	Response   ResponseInfo
}

// HasMore reports whether a next page exists.
func (p *CursorPage[T]) HasMore() bool { return p.NextCursor != "" }

// ─────────────────────────── Payment sessions ───────────────────────────

// Statuses of a payment session.
const (
	SessionOpen      = "open"
	SessionCompleted = "completed"
	SessionExpired   = "expired"
	SessionCancelled = "cancelled"
)

// PaymentSessionParams creates a payment session.
type PaymentSessionParams struct {
	// Amount in the unit of the currency, as a decimal string: "49.00". Comes from your database, never from the
	// browser. Required.
	Amount string `json:"amount"`
	// Currency is an ISO 4217 code: "USD", "EUR", or a local currency. Required.
	Currency string `json:"currency"`
	// Reference is your order or invoice id (1 to 100 letters, digits and . _ : -). It makes the call idempotent: the
	// same reference with the same body returns the same session.
	Reference string `json:"reference,omitempty"`
	// Methods: leave it empty to offer crypto AND mobile money (the default), or send []string{kemypay.MethodCrypto}
	// or []string{kemypay.MethodMobileMoney}.
	Methods []string `json:"methods,omitempty"`
	// Service is the code of the mobile money service that receives the payment. Needed for mobile money only if
	// you have several services.
	Service string `json:"service,omitempty"`
	// Description is shown to the customer. 200 characters max.
	Description string `json:"description,omitempty"`
	// ReturnURL: where the hosted page sends the customer once paid (https://; http://localhost in test mode).
	ReturnURL string `json:"return_url,omitempty"`
	// CancelURL: where the hosted page sends a customer who gives up.
	CancelURL string `json:"cancel_url,omitempty"`
	// CustomerEmail receives the receipt.
	CustomerEmail string `json:"customer_email,omitempty"`
	// Metadata: up to 10 keys (40 characters max) with text values (255 characters max).
	Metadata Metadata `json:"metadata,omitempty"`
}

// PaymentSessionPayment says how a session was paid.
type PaymentSessionPayment struct {
	// Method is "crypto" or "mobile_money".
	Method string `json:"method"`
	// MobileMoneyPayment is the code of the mobile money payment (see MobileMoneyCollections.Retrieve).
	MobileMoneyPayment *string `json:"mobile_money_payment"`
	// CryptoStatus is the final status of the crypto payment: paid, paid_over, wrong_amount, paid_late.
	CryptoStatus *string `json:"crypto_status"`
}

// IsFullyPaid is true for a mobile money payment, and for a crypto payment whose full amount arrived on time
// (paid, paid_over). wrong_amount (less than asked) and paid_late also complete a session: decide yourself.
func (p *PaymentSessionPayment) IsFullyPaid() bool {
	if p == nil {
		return false
	}
	if p.Method != MethodCrypto {
		return true
	}
	return p.CryptoStatus != nil && (*p.CryptoStatus == CryptoPaid || *p.CryptoStatus == CryptoPaidOver)
}

// PaymentSession is one payment, payable by crypto (worldwide) or mobile money, for 15 minutes.
type PaymentSession struct {
	ID            string   `json:"id"`
	Object        string   `json:"object"`
	Status        string   `json:"status"`
	Amount        string   `json:"amount"`
	Currency      string   `json:"currency"`
	Description   *string  `json:"description"`
	Methods       []string `json:"methods"`
	ServiceCode   *string  `json:"service_code"`
	Reference     *string  `json:"reference"`
	CustomerEmail *string  `json:"customer_email"`
	Metadata      Metadata `json:"metadata"`
	ReturnURL     *string  `json:"return_url"`
	CancelURL     *string  `json:"cancel_url"`
	// ClientSecret goes to the browser (kemypay.js), never your secret key. Empty once the session is not open.
	ClientSecret string `json:"client_secret"`
	// URL of the hosted payment page. Empty once the session is not open.
	URL string `json:"url"`
	// Payment is nil until the session is paid.
	Payment     *PaymentSessionPayment `json:"payment"`
	Mode        string                 `json:"mode"`
	CreatedAt   string                 `json:"created_at"`
	ExpiresAt   string                 `json:"expires_at"`
	CompletedAt *string                `json:"completed_at"`
	CancelledAt *string                `json:"cancelled_at"`
	ExpiredAt   *string                `json:"expired_at"`

	// Response describes the API answer (status, request id). Zero for objects read from a list or a webhook.
	Response ResponseInfo `json:"-"`
}

// IsCompleted reports whether the session is paid.
func (s *PaymentSession) IsCompleted() bool { return s.Status == SessionCompleted }

// IsLive reports whether the session was created with a live key.
func (s *PaymentSession) IsLive() bool { return s.Mode == "live" }

// PaymentSessionListParams filters PaymentSessions.List. All fields are optional.
type PaymentSessionListParams struct {
	Status string // open, completed, expired, cancelled
	Page   int    // from 1
	Limit  int    // 1 to 100, default 20
}

// ─────────────────────────── Crypto ───────────────────────────

// Statuses of a crypto payment.
const (
	CryptoCreated            = "created"
	CryptoSeen               = "seen"
	CryptoAccepted           = "accepted"
	CryptoWrongAmountWaiting = "wrong_amount_waiting"
	CryptoPaid               = "paid"
	CryptoPaidOver           = "paid_over"
	CryptoWrongAmount        = "wrong_amount"
	CryptoPaidLate           = "paid_late"
	CryptoExpired            = "expired"
	CryptoCancelled          = "cancelled"
	CryptoUnderReview        = "under_review"
)

// CryptoAsset is a pair (currency + network) your key can use.
type CryptoAsset struct {
	// Currency: "USDT", "USDC", "BTC"…
	Currency string `json:"currency"`
	// Network: "TRON", "BASE", "SOLANA"…
	Network string `json:"network"`
	Name    string `json:"name"`
	// Decimals is the maximum number of decimals of an amount in this pair.
	Decimals int `json:"decimals"`
	// Available is true if you can create a payment on this pair right now.
	Available bool `json:"available"`
	// Testnet: with a test key, the test network used. Nil with a live key.
	Testnet *string `json:"testnet"`
}

// CryptoPaymentParams creates a crypto payment.
type CryptoPaymentParams struct {
	// Amount is the price of the order in the crypto, as a decimal string, with at most the Decimals of the pair.
	// Required.
	Amount string `json:"amount"`
	// Currency, for example "USDT". Required.
	Currency string `json:"currency"`
	// Network, for example "TRON". Required.
	Network string `json:"network"`
	// OrderID is your unique reference (1 to 100 letters, digits and . _ : -). It makes the call idempotent and is
	// used forever. Required.
	OrderID string `json:"order_id"`
	// ExpiresInMinutes: 5 to 1440, default 30.
	ExpiresInMinutes int `json:"expires_in_minutes,omitempty"`
	// UnderpaidTolerancePercent: from "0" to "5", up to 2 decimals. A payment short by at most this percentage
	// counts as paid.
	UnderpaidTolerancePercent string `json:"underpaid_tolerance_percent,omitempty"`
}

// CryptoPayment is a deposit address, the exact amount to send and a hosted page.
type CryptoPayment struct {
	ID          string  `json:"id"`
	OrderID     string  `json:"order_id"`
	ServiceCode *string `json:"service_code"`
	LinkID      *string `json:"link_id"`
	Status      string  `json:"status"`
	// IsFinal is true once the payment is closed. Late money can still change the status.
	IsFinal  bool   `json:"is_final"`
	Currency string `json:"currency"`
	Network  string `json:"network"`
	// Address is where your customer sends the money.
	Address string `json:"address"`
	// Memo (TON only): the reference your customer MUST put in the comment of the transfer. Empty elsewhere.
	Memo string `json:"memo,omitempty"`
	// Amount is the price you asked for.
	Amount string `json:"amount"`
	// NetworkFee is paid by your customer.
	NetworkFee string `json:"network_fee"`
	// AmountToPay is what your customer must send: Amount + NetworkFee.
	AmountToPay    string `json:"amount_to_pay"`
	AmountReceived string `json:"amount_received"`
	// Fee is the KemyPay fee taken so far.
	Fee string `json:"fee"`
	// NetworkFeeCharged is the part of NetworkFee taken so far.
	NetworkFeeCharged         string  `json:"network_fee_charged"`
	UnderpaidTolerancePercent string  `json:"underpaid_tolerance_percent"`
	ExpiresAt                 string  `json:"expires_at"`
	PaidAt                    *string `json:"paid_at"`
	CreatedAt                 string  `json:"created_at"`
	// CheckoutURL is the hosted payment page of this crypto payment.
	CheckoutURL string `json:"checkout_url"`

	// Response describes the API answer. Zero for objects read from a list or a webhook.
	Response ResponseInfo `json:"-"`
}

// IsFullyPaid reports whether the full amount arrived (paid or paid_over).
func (p *CryptoPayment) IsFullyPaid() bool {
	return p.Status == CryptoPaid || p.Status == CryptoPaidOver
}

// CryptoTransfer is an on-chain transfer to the address of a payment.
type CryptoTransfer struct {
	TxID   string `json:"txid"`
	Amount string `json:"amount"`
	// From is the sending address.
	From  string `json:"from"`
	Block int64  `json:"block"`
	// Status: seen, accepted, confirmed, orphaned.
	Status string `json:"status"`
	At     string `json:"at"`
	// Counted is false for another currency than the one of the payment (not credited automatically).
	Counted bool `json:"counted"`
}

// CryptoStatusChange is one step of the history of a payment.
type CryptoStatusChange struct {
	From *string `json:"from"`
	To   string  `json:"to"`
	At   string  `json:"at"`
}

// CryptoPaymentDetail is returned by CryptoPayments.Retrieve: the payment, its transfers and its status history.
type CryptoPaymentDetail struct {
	CryptoPayment
	Transfers []CryptoTransfer     `json:"transfers"`
	History   []CryptoStatusChange `json:"history"`
}

// CryptoPaymentListParams filters CryptoPayments.List. All fields are optional.
type CryptoPaymentListParams struct {
	Status string // one of the Crypto* statuses
	Cursor string // NextCursor of the previous page
	Limit  int    // 1 to 100, default 20
}

// ─────────────────────────── Mobile money ───────────────────────────

// Statuses of a mobile money payment.
const (
	CollectionPending    = "pending"
	CollectionProcessing = "processing"
	CollectionCompleted  = "completed"
	CollectionFailed     = "failed"
)

// CollectionParams requests a mobile money payment: your customer approves it on their phone.
type CollectionParams struct {
	// Service is the code of the service that collects. Required.
	Service string `json:"service"`
	// Amount is the value of the goods, as a decimal string. Respect the decimals of the operator. Required.
	Amount string `json:"amount"`
	// Currency, for example "XAF". Required.
	Currency string `json:"currency"`
	// PhoneNumber with the country code. Spaces, dashes and + are removed. Required.
	PhoneNumber string `json:"phone_number"`
	// Reference is your own unique reference (1 to 100 letters, digits, . _ : -). It makes the call safe to retry:
	// your customer is never charged twice. Required.
	Reference string `json:"reference"`
	// Country (ISO 3166-1 alpha-3), an optional check.
	Country string `json:"country,omitempty"`
	// Operator code. Guessed from the phone number when empty.
	Operator string `json:"operator,omitempty"`
	// FeeBearer: "merchant" or "customer". Default: the setting of the service.
	FeeBearer string `json:"fee_bearer,omitempty"`
	// Description shown on the payment prompt: 4 to 22 letters, digits or spaces.
	Description string `json:"description,omitempty"`
	// Metadata: up to 10 keys with text values, returned in the webhooks.
	Metadata Metadata `json:"metadata,omitempty"`
	// WebhookURL (https) takes priority over the webhook_url of the service for this payment.
	WebhookURL string `json:"webhook_url,omitempty"`
	// CallbackURL takes priority over the callback_url of the service for this payment.
	CallbackURL string `json:"callback_url,omitempty"`
}

// Collection is a mobile money payment.
type Collection struct {
	Code        string `json:"code"`
	Reference   string `json:"reference"`
	ServiceCode string `json:"service_code"`
	Status      string `json:"status"`
	Country     string `json:"country"`
	Operator    string `json:"operator"`
	PhoneNumber string `json:"phone_number"`
	Currency    string `json:"currency"`
	// Value of the goods you sent.
	Value string `json:"value"`
	// Amount the customer pays.
	Amount    string `json:"amount"`
	Fee       string `json:"fee"`
	FeeBearer string `json:"fee_bearer"`
	// NetAmount is credited to the balance of the service when the payment succeeds.
	NetAmount      string   `json:"net_amount"`
	Description    *string  `json:"description"`
	Metadata       Metadata `json:"metadata"`
	FailureCode    *string  `json:"failure_code"`
	FailureMessage *string  `json:"failure_message"`
	// OperatorTransactionID is the reference of the transaction at the operator, once paid.
	OperatorTransactionID *string `json:"operator_transaction_id"`
	CallbackURL           *string `json:"callback_url"`
	// PaymentLink is the code of the payment link this payment comes from.
	PaymentLink *string `json:"payment_link"`
	CreatedAt   string  `json:"created_at"`
	CompletedAt *string `json:"completed_at"`

	// Response describes the API answer. Zero for objects read from a list or a webhook.
	Response ResponseInfo `json:"-"`
}

// CollectionListParams filters MobileMoneyCollections.List. All fields are optional.
type CollectionListParams struct {
	Service string // code of a service
	Status  string // pending, processing, completed, failed
	Page    int
	Limit   int
}

// Statuses of a mobile money payment link.
const (
	LinkActive   = "active"
	LinkPaid     = "paid"
	LinkExpired  = "expired"
	LinkDisabled = "disabled"
)

// PaymentLinkParams creates a mobile money payment link: a page for a fixed amount, paid once, valid 24 hours.
type PaymentLinkParams struct {
	// Service is the code of the service that receives the payment. Required.
	Service string `json:"service"`
	// Amount is fixed: the customer cannot change it. Required.
	Amount string `json:"amount"`
	// Currency collected by mobile money (ISO 4217). Required.
	Currency string `json:"currency"`
	// Description (3 to 200 characters): what your customer pays for. Required.
	Description string `json:"description"`
	// Country (ISO 3166-1 alpha-3). Leave it empty to let the customer choose among the countries of the currency.
	Country string `json:"country,omitempty"`
	// Reference: your own reference, unique among your links.
	Reference string `json:"reference,omitempty"`
	// FeeBearer: "merchant" or "customer".
	FeeBearer     string `json:"fee_bearer,omitempty"`
	CustomerEmail string `json:"customer_email,omitempty"`
	CustomerName  string `json:"customer_name,omitempty"`
	// NotifyCustomer emails the customer when the payment succeeds or fails. Default false.
	NotifyCustomer *bool `json:"notify_customer,omitempty"`
	// CallbackURL: where to send your customer back after paying.
	CallbackURL string   `json:"callback_url,omitempty"`
	Metadata    Metadata `json:"metadata,omitempty"`
}

// PaymentLink is a mobile money payment link.
type PaymentLink struct {
	Code string `json:"code"`
	// URL of the page to share with your customer.
	URL            string   `json:"url"`
	ServiceCode    string   `json:"service_code"`
	Status         string   `json:"status"`
	Amount         string   `json:"amount"`
	Currency       string   `json:"currency"`
	Country        *string  `json:"country"`
	Description    string   `json:"description"`
	Reference      *string  `json:"reference"`
	FeeBearer      string   `json:"fee_bearer"`
	CustomerEmail  *string  `json:"customer_email"`
	CustomerName   *string  `json:"customer_name"`
	NotifyCustomer bool     `json:"notify_customer"`
	CallbackURL    *string  `json:"callback_url"`
	Metadata       Metadata `json:"metadata"`
	// Attempts made on the page.
	Attempts int `json:"attempts"`
	// Payment is the successful payment, once the link is paid.
	Payment   *Collection `json:"payment"`
	CreatedAt string      `json:"created_at"`
	ExpiresAt string      `json:"expires_at"`
	PaidAt    *string     `json:"paid_at"`

	// Response describes the API answer. Zero for objects read from a list.
	Response ResponseInfo `json:"-"`
}

// PaymentLinkListParams filters MobileMoneyPaymentLinks.List. All fields are optional.
type PaymentLinkListParams struct {
	Service string // code of a service
	Status  string // active, paid, expired, disabled
	Page    int
	Limit   int
}

// Bool returns a pointer to v, for optional boolean fields such as PaymentLinkParams.NotifyCustomer.
func Bool(v bool) *bool { return &v }
