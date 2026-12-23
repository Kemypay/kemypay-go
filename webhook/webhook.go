// Package webhook verifies the webhooks KemyPay sends to your server.
//
// Every delivery carries the header X-KemyPay-Signature: t=<unix timestamp>,v1=<hex>, where
// v1 = HMAC-SHA256(key: your endpoint secret, message: "<timestamp>.<raw body>").
//
//	http.HandleFunc("/webhooks/kemypay", func(w http.ResponseWriter, r *http.Request) {
//		event, err := webhook.ConstructEventFromRequest(r, os.Getenv("KEMYPAY_WEBHOOK_SECRET"))
//		if err != nil {
//			http.Error(w, "invalid signature", http.StatusBadRequest)
//			return
//		}
//		// Process event.ID once, then answer 2xx quickly.
//		w.WriteHeader(http.StatusOK)
//	})
package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// SignatureHeader is the name of the header that carries the signature.
const SignatureHeader = "X-KemyPay-Signature"

// DefaultTolerance: deliveries older (or newer) than this are refused, to block replayed requests.
const DefaultTolerance = 300 * time.Second

// MaxBodyBytes is the largest body ConstructEventFromRequest reads.
const MaxBodyBytes = 1 << 20

// Error codes of the webhook errors.
const (
	CodeSecretMissing    = "WEBHOOK_SECRET_MISSING"
	CodeSignatureMissing = "WEBHOOK_SIGNATURE_MISSING"
	CodeSignatureInvalid = "WEBHOOK_SIGNATURE_INVALID"
	CodeTimestampOutside = "WEBHOOK_TIMESTAMP_OUTSIDE_TOLERANCE"
	CodePayloadInvalid   = "WEBHOOK_PAYLOAD_INVALID"
)

// SignatureVerificationError: the delivery cannot be trusted (no secret, missing or malformed header, wrong
// signature, too old or too new). Answer 400 and do nothing else.
type SignatureVerificationError struct {
	Code    string
	Message string
}

func (e *SignatureVerificationError) Error() string {
	return "kemypay webhook: " + e.Code + ": " + e.Message
}

// PayloadError: the delivery is correctly signed, but its body is not a KemyPay event (no id or type), or it could
// not be read.
type PayloadError struct {
	Code    string
	Message string
	cause   error
}

func (e *PayloadError) Error() string { return "kemypay webhook: " + e.Code + ": " + e.Message }

// Unwrap returns the low-level cause (a JSON error, a read error), if any.
func (e *PayloadError) Unwrap() error { return e.cause }

// Option changes how a delivery is verified.
type Option func(*options)

type options struct {
	tolerance time.Duration
	now       func() time.Time
}

// WithTolerance sets the maximum age of a delivery (default 5 minutes). 0 keeps the default.
func WithTolerance(d time.Duration) Option {
	return func(o *options) {
		if d > 0 {
			o.tolerance = d
		}
	}
}

// WithNow replaces the clock, for your tests only.
func WithNow(now func() time.Time) Option {
	return func(o *options) {
		if now != nil {
			o.now = now
		}
	}
}

// ConstructEvent verifies the signature and the age of a delivery, then returns the event.
//
// payload is the RAW body received (exact bytes, never a re-encoded JSON); header is the value of the
// X-KemyPay-Signature header; secret is the signing secret of your endpoint (whsec_…).
//
// Errors: *SignatureVerificationError (do not trust it) or *PayloadError (signed, but not a KemyPay event).
func ConstructEvent(payload []byte, header, secret string, opts ...Option) (*Event, error) {
	if err := VerifySignature(payload, header, secret, opts...); err != nil {
		return nil, err
	}
	var event Event
	if err := json.Unmarshal(payload, &event); err != nil {
		return nil, &PayloadError{Code: CodePayloadInvalid, Message: "The webhook body is not valid JSON.", cause: err}
	}
	if event.ID == "" || event.Type == "" {
		return nil, &PayloadError{Code: CodePayloadInvalid, Message: "The webhook body is not a KemyPay event (no \"id\" or \"type\")."}
	}
	event.Raw = append([]byte(nil), payload...)
	return &event, nil
}

// ConstructEventFromRequest reads the raw body of r (at most MaxBodyBytes) and its X-KemyPay-Signature header, then
// calls ConstructEvent. The body of r is consumed.
func ConstructEventFromRequest(r *http.Request, secret string, opts ...Option) (*Event, error) {
	if r == nil || r.Body == nil {
		return nil, &PayloadError{Code: CodePayloadInvalid, Message: "The request has no body."}
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxBodyBytes+1))
	if err != nil {
		return nil, &PayloadError{Code: CodePayloadInvalid, Message: "The webhook body could not be read.", cause: err}
	}
	if len(body) > MaxBodyBytes {
		return nil, &PayloadError{Code: CodePayloadInvalid, Message: "The webhook body is too large."}
	}
	return ConstructEvent(body, r.Header.Get(SignatureHeader), secret, opts...)
}

var (
	timestampPattern = regexp.MustCompile(`^[0-9]{1,12}$`)
	signaturePattern = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
)

// VerifySignature verifies the signature and the age of a delivery, without decoding it. Several v1 values are
// accepted (during a secret rotation, for example). The comparison runs in constant time.
func VerifySignature(payload []byte, header, secret string, opts ...Option) error {
	o := options{tolerance: DefaultTolerance, now: time.Now}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	if strings.TrimSpace(secret) == "" {
		return &SignatureVerificationError{Code: CodeSecretMissing, Message: "Pass the signing secret of your webhook endpoint (Developers → Webhooks)."}
	}
	timestamp, signatures := parseHeader(header)
	if timestamp < 0 || len(signatures) == 0 {
		return &SignatureVerificationError{Code: CodeSignatureMissing, Message: "Missing or malformed X-KemyPay-Signature header (expected \"t=<timestamp>,v1=<signature>\")."}
	}
	age := o.now().Unix() - timestamp
	if age < 0 {
		age = -age
	}
	if age > int64(o.tolerance/time.Second) {
		return &SignatureVerificationError{Code: CodeTimestampOutside, Message: fmt.Sprintf("Timestamp outside the tolerance of %d seconds: replayed or delayed delivery.", int64(o.tolerance/time.Second))}
	}
	expected, _ := hex.DecodeString(ComputeSignature(timestamp, payload, secret))
	for _, sig := range signatures {
		given, err := hex.DecodeString(sig)
		if err == nil && hmac.Equal(expected, given) {
			return nil
		}
	}
	return &SignatureVerificationError{Code: CodeSignatureInvalid, Message: "Signature mismatch: check the secret of the endpoint, and verify the raw body exactly as received."}
}

// ComputeSignature is the v1 signature KemyPay computes for this timestamp and raw body (hex).
func ComputeSignature(timestamp int64, payload []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	mac.Write([]byte("."))
	mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}

// GenerateTestHeader builds a signature header, for your own tests (never needed in production). A zero timestamp
// means now.
func GenerateTestHeader(payload []byte, secret string, timestamp int64) string {
	if timestamp == 0 {
		timestamp = time.Now().Unix()
	}
	return "t=" + strconv.FormatInt(timestamp, 10) + ",v1=" + ComputeSignature(timestamp, payload, secret)
}

// parseHeader reads "t=1766401200,v1=abc…". It returns a timestamp of -1 when there is none.
func parseHeader(header string) (int64, []string) {
	timestamp := int64(-1)
	var signatures []string
	for _, item := range strings.Split(header, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(item), "=")
		if !ok {
			continue
		}
		switch {
		case key == "t" && timestampPattern.MatchString(value):
			if t, err := strconv.ParseInt(value, 10, 64); err == nil {
				timestamp = t
			}
		case key == "v1" && signaturePattern.MatchString(value):
			signatures = append(signatures, strings.ToLower(value))
		}
	}
	return timestamp, signatures
}

// IsSignatureError reports whether err means "do not trust this delivery" (answer 400).
func IsSignatureError(err error) bool {
	var s *SignatureVerificationError
	var p *PayloadError
	return errors.As(err, &s) || errors.As(err, &p)
}
