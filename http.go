package kemypay

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"strconv"
	"time"
)

const (
	userAgent    = "KemyPay-SDK/go/" + Version
	clientHeader = "kemypay-go/" + Version
	// maxBodyBytes caps what the SDK reads from one answer.
	maxBodyBytes = 10 << 20
)

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

type requestIDKey struct{}

// WithRequestID returns a context that sends your own request id (8 to 64 letters, digits, - or _) in X-Request-ID,
// to follow one call end to end in your logs and in the API logs of your KemyPay space. Without it, the SDK sends a
// new random id for every attempt.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// requestor sends API calls: authentication, headers, JSON, the KemyPay envelope, typed errors and retries.
//
// Retries happen only for reads (GET), after a network error, a timeout, a 5xx answer or a 429, with a growing wait
// (0.5 s, 1 s, 2 s… capped by the max retry delay; a 429 waits details.retry_after or the Retry-After header). A POST
// is never retried: send it again yourself with the same reference / order_id, KemyPay returns the same object.
type requestor struct {
	apiKey        string
	baseURL       string
	http          *http.Client
	timeout       time.Duration
	maxRetries    int
	firstDelay    time.Duration
	maxRetryDelay time.Duration
	sleep         func(ctx context.Context, d time.Duration) error
}

type envelope struct {
	Success    *bool           `json:"success"`
	Data       json.RawMessage `json:"data"`
	Pagination json.RawMessage `json:"pagination"`
	Error      *struct {
		Code    string          `json:"code"`
		Message string          `json:"message"`
		Details json.RawMessage `json:"details"`
	} `json:"error"`
	Meta *struct {
		RequestID string `json:"request_id"`
		Mode      string `json:"mode"`
	} `json:"meta"`
}

type apiResponse struct {
	data       json.RawMessage
	pagination json.RawMessage
	info       ResponseInfo
}

func (r *requestor) do(ctx context.Context, method, path string, query url.Values, body any) (*apiResponse, error) {
	if ctx == nil {
		return nil, invalidArgument("The context is nil: pass context.Background() or the context of your request.")
	}
	fixedID, _ := ctx.Value(requestIDKey{}).(string)
	if fixedID != "" && !requestIDPattern.MatchString(fixedID) {
		return nil, invalidArgument("The request id must be 8 to 64 letters, digits, \"-\" or \"_\".")
	}
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, invalidArgument("The parameters could not be encoded as JSON: %v", err)
		}
	}
	for attempt := 0; ; attempt++ {
		requestID := fixedID
		if requestID == "" {
			requestID = newRequestID()
		}
		resp, err := r.send(ctx, method, path, query, payload, requestID)
		if err == nil {
			return resp, nil
		}
		delay, retry := r.retryDelay(method, err, attempt)
		if !retry {
			return nil, err
		}
		if sleepErr := r.sleep(ctx, delay); sleepErr != nil {
			return nil, abortedError(sleepErr, requestID)
		}
	}
}

// retryDelay says whether a failed attempt may be sent again, and after how long.
func (r *requestor) retryDelay(method string, err error, attempt int) (time.Duration, bool) {
	if method != http.MethodGet || attempt >= r.maxRetries {
		return 0, false
	}
	backoff := r.firstDelay << attempt
	if backoff > r.maxRetryDelay || backoff <= 0 {
		backoff = r.maxRetryDelay
	}
	var rl *RateLimitError
	if errors.As(err, &rl) {
		if s := rl.RetryAfter(); s >= 0 {
			wait := time.Duration(s) * time.Second
			return wait, wait <= r.maxRetryDelay
		}
		return backoff, true
	}
	var ce *ConnectionError
	if errors.As(err, &ce) {
		return backoff, ce.Code != CodeAborted
	}
	var ae *APIError
	if errors.As(err, &ae) && ae.HTTPStatus >= 500 {
		return backoff, true
	}
	return 0, false
}

func (r *requestor) send(ctx context.Context, method, path string, query url.Values, payload []byte, requestID string) (*apiResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, abortedError(err, requestID)
	}
	target := r.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	attemptCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	var reader io.Reader
	if payload != nil {
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(attemptCtx, method, target, reader)
	if err != nil {
		return nil, invalidArgument("The request could not be built: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+r.apiKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent+" "+runtime.Version())
	req.Header.Set("X-KemyPay-Client", clientHeader)
	req.Header.Set("X-Request-ID", requestID)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	res, err := r.http.Do(req)
	if err != nil {
		return nil, r.connectionError(ctx, attemptCtx, method, err, requestID)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBodyBytes))
	if err != nil {
		return nil, r.connectionError(ctx, attemptCtx, method, err, requestID)
	}

	var env envelope
	parsed := len(raw) > 0 && json.Unmarshal(raw, &env) == nil
	id := requestID
	if h := res.Header.Get("X-Request-ID"); h != "" {
		id = h
	}
	mode := ""
	if parsed && env.Meta != nil {
		if env.Meta.RequestID != "" {
			id = env.Meta.RequestID
		}
		mode = env.Meta.Mode
	}

	if res.StatusCode >= 200 && res.StatusCode < 300 && parsed && (env.Success == nil || *env.Success) && len(env.Data) > 0 {
		return &apiResponse{
			data:       env.Data,
			pagination: env.Pagination,
			info:       ResponseInfo{HTTPStatus: res.StatusCode, RequestID: id, Mode: mode},
		}, nil
	}

	base := &Error{HTTPStatus: res.StatusCode, RequestID: id}
	if parsed && env.Error != nil && env.Error.Code != "" {
		base.Code = env.Error.Code
		base.Message = redact(env.Error.Message)
		if base.Message == "" {
			base.Message = "The request was refused."
		}
		base.Details = decodeDetails(env.Error.Details)
	} else {
		base.Code = CodeAPIError
		base.Message = fmt.Sprintf("Unexpected answer from KemyPay (HTTP %d).", res.StatusCode)
	}
	if res.StatusCode == 429 && base.RetryAfter() < 0 {
		if s, convErr := strconv.Atoi(res.Header.Get("Retry-After")); convErr == nil && s >= 0 {
			if base.Details == nil {
				base.Details = map[string]any{}
			}
			base.Details["retry_after"] = float64(s)
		}
	}
	return nil, errorFromResponse(base)
}

func (r *requestor) connectionError(parent, attempt context.Context, method string, cause error, requestID string) error {
	if parent.Err() != nil {
		return abortedError(parent.Err(), requestID)
	}
	hint := "Check the connection and try again."
	if method != http.MethodGet {
		hint = "The call may or may not have reached KemyPay: send it again with the same reference (or order_id) to get the same object, never a second one."
	}
	clean := errors.New(redact(cause.Error()))
	if errors.Is(attempt.Err(), context.DeadlineExceeded) || isTimeout(cause) {
		return &ConnectionError{&Error{Code: CodeTimeout, Message: fmt.Sprintf("No answer from KemyPay within %s. %s", r.timeout, hint), RequestID: requestID, cause: clean}}
	}
	return &ConnectionError{&Error{Code: CodeNetworkError, Message: "Could not reach KemyPay. " + hint + " (" + clean.Error() + ")", RequestID: requestID, cause: clean}}
}

func isTimeout(err error) bool {
	var t interface{ Timeout() bool }
	return errors.As(err, &t) && t.Timeout()
}

func abortedError(cause error, requestID string) error {
	return &ConnectionError{&Error{Code: CodeAborted, Message: "The request was cancelled by its context.", RequestID: requestID, cause: cause}}
}

func decodeDetails(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	for k, v := range m {
		if s, ok := v.(string); ok {
			m[k] = redact(s)
		}
	}
	return m
}

// newRequestID returns a random request id "req_<24 hex>", so every error carries an id, even without an answer.
func newRequestID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "req_" + strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return "req_" + hex.EncodeToString(b)
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// decode reads the data of an answer into out.
func decode(resp *apiResponse, out any) error {
	if err := json.Unmarshal(resp.data, out); err != nil {
		return &APIError{&Error{Code: CodeAPIError, Message: "The answer of KemyPay could not be read: " + err.Error(), HTTPStatus: resp.info.HTTPStatus, RequestID: resp.info.RequestID}}
	}
	return nil
}
