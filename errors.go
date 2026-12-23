package kemypay

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Error codes raised by the SDK itself, before or around a request. Their HTTPStatus is 0.
const (
	// CodeInvalidArgument: a parameter was refused before anything was sent (empty id, amount not a decimal string…).
	CodeInvalidArgument = "INVALID_ARGUMENT"
	// CodeInvalidAPIKey: the key given to NewClient is not a KemyPay secret key.
	CodeInvalidAPIKey = "INVALID_API_KEY"
	// CodeNetworkError: KemyPay could not be reached.
	CodeNetworkError = "NETWORK_ERROR"
	// CodeTimeout: no answer in time (see WithTimeout).
	CodeTimeout = "TIMEOUT"
	// CodeAborted: the context of the call was cancelled or reached its deadline.
	CodeAborted = "ABORTED"
	// CodeAPIError: an answer that is not a KemyPay envelope (a proxy page, an empty 5xx…).
	CodeAPIError = "API_ERROR"
)

// Error is the base of every error returned by the SDK. Match on Code (stable), never on Message (may change).
//
// Every typed error (AuthenticationError, PermissionError, NotFoundError, ConflictError, InvalidRequestError,
// RateLimitError, APIError, ConnectionError) wraps an *Error, so one errors.As call reads any of them:
//
//	var kerr *kemypay.Error
//	if errors.As(err, &kerr) {
//		log.Printf("KemyPay %s (HTTP %d, request %s): %s", kerr.Code, kerr.HTTPStatus, kerr.RequestID, kerr.Message)
//	}
//
// It never contains your secret key or your webhook secret: any key-like text is masked.
type Error struct {
	// Code is stable, for example VALIDATION_ERROR, PAYMENT_SESSION_CLOSED, RATE_LIMIT_EXCEEDED, NETWORK_ERROR.
	Code string `json:"code"`
	// Message is readable, in English. It may change: never match on it.
	Message string `json:"message"`
	// HTTPStatus of the answer; 0 when no answer was received or the error was raised by the SDK.
	HTTPStatus int `json:"http_status"`
	// RequestID of the call (meta.request_id, also in the X-Request-ID header). Quote it when you write to
	// hi@kemypay.com.
	RequestID string `json:"request_id,omitempty"`
	// Details sent by the API: the invalid fields of a VALIDATION_ERROR, retry_after, status, reason…
	Details map[string]any `json:"details,omitempty"`

	cause error
}

// Error implements the error interface.
func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString("kemypay: ")
	b.WriteString(e.Code)
	b.WriteString(": ")
	b.WriteString(e.Message)
	if e.HTTPStatus != 0 {
		b.WriteString(" (HTTP ")
		b.WriteString(strconv.Itoa(e.HTTPStatus))
		if e.RequestID != "" {
			b.WriteString(", request ")
			b.WriteString(e.RequestID)
		}
		b.WriteString(")")
	} else if e.RequestID != "" {
		b.WriteString(" (request ")
		b.WriteString(e.RequestID)
		b.WriteString(")")
	}
	return b.String()
}

// Unwrap returns the low-level cause (a network error, context.Canceled…), if any.
func (e *Error) Unwrap() error { return e.cause }

// RetryAfter is the number of seconds to wait before retrying (details.retry_after), or -1 when the API did not say.
func (e *Error) RetryAfter() int {
	switch v := e.Details["retry_after"].(type) {
	case float64:
		if v >= 0 {
			return int(v)
		}
	case json.Number:
		if n, err := v.Int64(); err == nil && n >= 0 {
			return int(n)
		}
	case string:
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	case int:
		if v >= 0 {
			return v
		}
	}
	return -1
}

// FieldErrors returns the field errors of a VALIDATION_ERROR (field name → message), ready to show next to your own
// form fields. Empty for any other code.
func (e *Error) FieldErrors() map[string]string {
	out := map[string]string{}
	if e.Code != "VALIDATION_ERROR" {
		return out
	}
	for k, v := range e.Details {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

// AuthenticationError (401): missing, unknown or revoked key, or the wrong kind of key. Also returned by NewClient
// for a key that is not a secret key.
type AuthenticationError struct{ *baseError }

// PermissionError (403): the key may not do this (IP not allowed, business not verified, crypto not enabled, service
// not active…).
type PermissionError struct{ *baseError }

// NotFoundError (404, RESOURCE_NOT_FOUND): check the id and the mode of the key (test or live).
type NotFoundError struct{ *baseError }

// ConflictError (409): IDEMPOTENCY_CONFLICT (a reference reused with a different body), PAYMENT_SESSION_CLOSED…
type ConflictError struct{ *baseError }

// InvalidRequestError (400, 422, or raised by the SDK with INVALID_ARGUMENT): a field is missing or invalid
// (see FieldErrors).
type InvalidRequestError struct{ *baseError }

// RateLimitError (429, RATE_LIMIT_EXCEEDED): too many calls. Wait RetryAfter() seconds.
type RateLimitError struct{ *baseError }

// APIError (5xx, or an answer that is not a KemyPay envelope). Safe to retry a read, or a creation with the same
// reference / order_id.
type APIError struct{ *baseError }

// ConnectionError: no answer at all. Code is NETWORK_ERROR, TIMEOUT or ABORTED (context cancelled). After a POST,
// the call may or may not have reached KemyPay: send it again with the same reference (or order_id) to get the same
// object, never a second one.
type ConnectionError struct{ *baseError }

// baseError lets every typed error embed *Error under a name that does not hide its Error method: the fields
// (Code, Message, HTTPStatus, RequestID, Details) and the methods (RetryAfter, FieldErrors) are promoted.
type baseError = Error

// Unwrap methods let errors.As find the *Error inside any typed error.

func (e *AuthenticationError) Unwrap() error { return e.baseError }
func (e *PermissionError) Unwrap() error     { return e.baseError }
func (e *NotFoundError) Unwrap() error       { return e.baseError }
func (e *ConflictError) Unwrap() error       { return e.baseError }
func (e *InvalidRequestError) Unwrap() error { return e.baseError }
func (e *RateLimitError) Unwrap() error      { return e.baseError }
func (e *APIError) Unwrap() error            { return e.baseError }
func (e *ConnectionError) Unwrap() error     { return e.baseError }

// errorFromResponse builds the typed error matching an API answer.
func errorFromResponse(base *Error) error {
	switch {
	case base.Code == "RATE_LIMIT_EXCEEDED" || base.HTTPStatus == 429:
		return &RateLimitError{base}
	case base.HTTPStatus == 401:
		return &AuthenticationError{base}
	case base.HTTPStatus == 403:
		return &PermissionError{base}
	case base.HTTPStatus == 404:
		return &NotFoundError{base}
	case base.HTTPStatus == 409 || base.Code == "IDEMPOTENCY_CONFLICT":
		return &ConflictError{base}
	case base.HTTPStatus == 400 || base.HTTPStatus == 422:
		return &InvalidRequestError{base}
	default:
		return &APIError{base}
	}
}

func invalidArgument(format string, args ...any) error {
	return &InvalidRequestError{&Error{Code: CodeInvalidArgument, Message: redact(fmt.Sprintf(format, args...))}}
}

// keyPattern finds anything that looks like a KemyPay key, a client secret or a webhook secret.
var keyPattern = regexp.MustCompile(`(?:sk|pk)_(?:test|live)_[A-Za-z0-9_\-]+|whsec_[A-Za-z0-9_\-]+|_secret_[A-Za-z0-9_\-]{8,}`)

// redact masks keys and secrets in a text, just in case an API answer or a proxy echoes the request.
func redact(text string) string {
	return keyPattern.ReplaceAllStringFunc(text, func(match string) string {
		switch {
		case strings.HasPrefix(match, "sk_"):
			return "sk_***"
		case strings.HasPrefix(match, "pk_"):
			return "pk_***"
		case strings.HasPrefix(match, "whsec_"):
			return "whsec_***"
		default:
			return "_secret_***"
		}
	})
}
