package webhook

import (
	"encoding/json"
	"strings"

	kemypay "github.com/Kemypay/kemypay-go"
)

// Event types of the payment flows covered by this SDK. Other types may reach the same endpoint (an event added
// later, a payout…): keep a default branch that answers 200 and ignores them.
const (
	PaymentSessionCompleted     = "payment_session.completed"
	PaymentSessionExpired       = "payment_session.expired"
	PaymentSessionCancelled     = "payment_session.cancelled"
	PaymentSessionPaymentFailed = "payment_session.payment_failed"

	CollectionCompleted = "mobile_money.collection.completed"
	CollectionFailed    = "mobile_money.collection.failed"

	CryptoPaymentCreated            = "crypto.payment.created"
	CryptoPaymentSeen               = "crypto.payment.seen"
	CryptoPaymentAccepted           = "crypto.payment.accepted"
	CryptoPaymentReversed           = "crypto.payment.reversed"
	CryptoPaymentWrongAmountWaiting = "crypto.payment.wrong_amount_waiting"
	CryptoPaymentPaid               = "crypto.payment.paid"
	CryptoPaymentPaidOver           = "crypto.payment.paid_over"
	CryptoPaymentWrongAmount        = "crypto.payment.wrong_amount"
	CryptoPaymentExpired            = "crypto.payment.expired"
	CryptoPaymentPaidLate           = "crypto.payment.paid_late"
	CryptoPaymentCancelled          = "crypto.payment.cancelled"
	CryptoPaymentReceived           = "crypto.payment.received"
	CryptoPaymentUnderReview        = "crypto.payment.under_review"
)

// Event is a verified webhook event.
type Event struct {
	// ID is stable: the same on every retry. Store it and process each event once.
	ID        string `json:"id"`
	Type      string `json:"type"`
	CreatedAt string `json:"created_at"`
	// Mode is "live" or "test". Never deliver a real order on a test event.
	Mode string `json:"mode"`
	// Data is the object of the event, as received. Read it with PaymentSession, Collection or CryptoPayment.
	Data json.RawMessage `json:"data"`
	// Raw is the whole body received.
	Raw []byte `json:"-"`
}

// IsLive reports whether the event comes from live mode.
func (e *Event) IsLive() bool { return e.Mode == "live" }

// PaymentSession decodes Data for a payment_session.* event. It returns nil and no error for another type.
func (e *Event) PaymentSession() (*kemypay.PaymentSession, error) {
	if !strings.HasPrefix(e.Type, "payment_session.") {
		return nil, nil
	}
	var s kemypay.PaymentSession
	return &s, e.decode(&s)
}

// Collection decodes Data for a mobile_money.collection.* event. It returns nil and no error for another type.
func (e *Event) Collection() (*kemypay.Collection, error) {
	if !strings.HasPrefix(e.Type, "mobile_money.collection.") {
		return nil, nil
	}
	var c kemypay.Collection
	return &c, e.decode(&c)
}

// CryptoPayment decodes Data for a crypto.payment.* event. It returns nil and no error for another type.
func (e *Event) CryptoPayment() (*CryptoPaymentData, error) {
	if !strings.HasPrefix(e.Type, "crypto.payment.") {
		return nil, nil
	}
	var p CryptoPaymentData
	return &p, e.decode(&p)
}

func (e *Event) decode(out any) error {
	if err := json.Unmarshal(e.Data, out); err != nil {
		return &PayloadError{Code: CodePayloadInvalid, Message: "The data of the " + e.Type + " event could not be read.", cause: err}
	}
	return nil
}

// CryptoPaymentData is the data of a crypto.payment.* event: the payment (without transfers and history) plus
// three fields.
type CryptoPaymentData struct {
	kemypay.CryptoPayment
	Object string `json:"object"`
	// ObjectVersion grows with every event (it can jump). Ignore an event with a lower number than the one you
	// processed.
	ObjectVersion int64 `json:"object_version"`
	// Transfer is set only on events caused by an incoming transfer.
	Transfer *CryptoEventTransfer `json:"transfer,omitempty"`
}

// CryptoEventTransfer is the incoming transfer that caused a crypto.payment.* event.
type CryptoEventTransfer struct {
	TxID       string `json:"txid"`
	Amount     string `json:"amount"`
	NetworkFee string `json:"network_fee"`
	Fee        string `json:"fee"`
	// Net is credited to your balance.
	Net string `json:"net"`
}
