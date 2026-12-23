package kemypay

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testKey = "sk_test_fake_0123456789abcdef"
	liveKey = "sk_live_fake_0123456789abcdef"
)

// recorded is one request seen by the fake API.
type recorded struct {
	Method  string
	Path    string
	Query   string
	Header  http.Header
	Body    string
	Attempt int
}

// fakeAPI is a local stand-in for the KemyPay API: each handler answers one attempt.
type fakeAPI struct {
	t        *testing.T
	mu       sync.Mutex
	requests []recorded
	handler  func(w http.ResponseWriter, r *http.Request, attempt int)
	server   *httptest.Server
}

func newFakeAPI(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, attempt int)) *fakeAPI {
	t.Helper()
	f := &fakeAPI{t: t, handler: handler}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		attempt := len(f.requests)
		f.requests = append(f.requests, recorded{Method: r.Method, Path: r.URL.EscapedPath(), Query: r.URL.RawQuery, Header: r.Header.Clone(), Body: string(body), Attempt: attempt})
		f.mu.Unlock()
		f.handler(w, r, attempt)
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeAPI) calls() []recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recorded(nil), f.requests...)
}

func (f *fakeAPI) client(t *testing.T, opts ...Option) *Client {
	t.Helper()
	c, err := NewClient(testKey, append([]Option{WithBaseURL(f.server.URL + "/v1")}, opts...)...)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	c.req.sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() } // no real waiting in tests
	return c
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func ok(data any) map[string]any {
	return map[string]any{"success": true, "data": data, "meta": map[string]any{"request_id": "req_fake_ok", "mode": "test"}}
}

func apiErr(code, message string, details map[string]any) map[string]any {
	e := map[string]any{"code": code, "message": message}
	if details != nil {
		e["details"] = details
	}
	return map[string]any{"success": false, "error": e, "meta": map[string]any{"request_id": "req_fake_err"}}
}

var sessionJSON = map[string]any{
	"id": "6f1c0c3e-8f0a-4a57-9a0e-1f4c3b2a9d10", "object": "payment_session", "status": "open",
	"amount": "49.00", "currency": "USD", "description": "Order 1042", "methods": []string{"crypto", "mobile_money"},
	"service_code": nil, "reference": "order-1042", "customer_email": nil, "metadata": map[string]string{"cart": "42"},
	"return_url": "https://shop.example/thanks", "cancel_url": nil,
	"client_secret": "6f1c0c3e-8f0a-4a57-9a0e-1f4c3b2a9d10_secret_fake", "url": "https://kemypay.com/pay/session/6f1c0c3e",
	"payment": nil, "mode": "test", "created_at": "2026-12-22T10:05:00+00:00", "expires_at": "2026-12-22T10:20:00+00:00",
	"completed_at": nil, "cancelled_at": nil, "expired_at": nil,
}

func TestNewClientKeys(t *testing.T) {
	cases := map[string]string{
		"":                          CodeInvalidAPIKey,
		"pk_test_fake_abc":          CodeInvalidAPIKey,
		"pk_live_fake_abc":          CodeInvalidAPIKey,
		"sk_test_":                  CodeInvalidAPIKey,
		"whatever":                  CodeInvalidAPIKey,
		"  sk_other_fake_abc  ":     CodeInvalidAPIKey,
		"sk_test_fake_with_spaces ": "",
	}
	for key, want := range cases {
		c, err := NewClient(key)
		if want == "" {
			if err != nil || c.Mode() != "test" {
				t.Fatalf("NewClient(%q) = %v, mode %v", key, err, c)
			}
			continue
		}
		var auth *AuthenticationError
		if !errors.As(err, &auth) || auth.Code != want {
			t.Fatalf("NewClient(%q): want AuthenticationError %s, got %v", key, want, err)
		}
		if len(key) > 9 && strings.Contains(err.Error(), strings.TrimSpace(key)) {
			t.Fatalf("the key appears in the error: %v", err)
		}
	}
	c, err := NewClient(liveKey)
	if err != nil || !c.IsLive() || c.Mode() != "live" || c.BaseURL() != DefaultBaseURL {
		t.Fatalf("live client: %v %v", c, err)
	}
	if _, err := NewClient("pk_test_fake_abc"); !strings.Contains(err.Error(), "publishable key") {
		t.Fatalf("a publishable key must be explained: %v", err)
	}
}

func TestOptionsAreChecked(t *testing.T) {
	bad := []Option{
		WithBaseURL("http://api.example.com/v1"),
		WithBaseURL("not a url"),
		WithBaseURL("https://user:pass@api.example/v1"),
		WithTimeout(0),
		WithMaxRetries(-1),
		WithMaxRetries(11),
		WithMaxRetryDelay(-time.Second),
		WithHTTPClient(nil),
	}
	for i, opt := range bad {
		var inv *InvalidRequestError
		if _, err := NewClient(testKey, opt); !errors.As(err, &inv) || inv.Code != CodeInvalidArgument {
			t.Fatalf("option %d: want INVALID_ARGUMENT, got %v", i, err)
		}
	}
	for _, base := range []string{"http://localhost:4242/v1/", "http://127.0.0.1:9/v1", "http://[::1]:9/v1", "https://api.kemypay.com/v1"} {
		c, err := NewClient(testKey, WithBaseURL(base))
		if err != nil {
			t.Fatalf("%s refused: %v", base, err)
		}
		if strings.HasSuffix(c.BaseURL(), "/") {
			t.Fatalf("trailing slash kept: %s", c.BaseURL())
		}
	}
}

func TestCreateSessionSendsHeadersAndBody(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request, _ int) { writeJSON(w, 201, ok(sessionJSON)) })
	c := api.client(t)
	session, err := c.PaymentSessions.Create(context.Background(), &PaymentSessionParams{
		Amount: "49.00", Currency: "USD", Reference: "order-1042", Methods: []string{MethodCrypto, MethodMobileMoney},
		ReturnURL: "https://shop.example/thanks", Metadata: Metadata{"cart": "42"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if session.ID != "6f1c0c3e-8f0a-4a57-9a0e-1f4c3b2a9d10" || session.Amount != "49.00" || session.ClientSecret == "" || session.Payment != nil {
		t.Fatalf("decoded session: %+v", session)
	}
	if session.Reference == nil || *session.Reference != "order-1042" || session.Metadata["cart"] != "42" || session.CancelURL != nil {
		t.Fatalf("nullable fields: %+v", session)
	}
	if session.Response.HTTPStatus != 201 || session.Response.RequestID != "req_fake_ok" || session.Response.Mode != "test" {
		t.Fatalf("response info: %+v", session.Response)
	}
	req := api.calls()[0]
	if req.Method != "POST" || req.Path != "/v1/payment-sessions" {
		t.Fatalf("route: %s %s", req.Method, req.Path)
	}
	if req.Header.Get("Authorization") != "Bearer "+testKey {
		t.Fatalf("authorization header")
	}
	if !strings.HasPrefix(req.Header.Get("User-Agent"), "KemyPay-SDK/go/"+Version) {
		t.Fatalf("user agent: %s", req.Header.Get("User-Agent"))
	}
	if req.Header.Get("X-KemyPay-Client") != "kemypay-go/"+Version {
		t.Fatalf("client header: %s", req.Header.Get("X-KemyPay-Client"))
	}
	if !regexp.MustCompile(`^req_[0-9a-f]{24}$`).MatchString(req.Header.Get("X-Request-ID")) {
		t.Fatalf("request id: %s", req.Header.Get("X-Request-ID"))
	}
	if req.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("content type")
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(req.Body), &body); err != nil {
		t.Fatal(err)
	}
	if body["amount"] != "49.00" || body["currency"] != "USD" || body["reference"] != "order-1042" {
		t.Fatalf("body: %s", req.Body)
	}
	if _, has := body["service"]; has {
		t.Fatalf("empty optional fields must be left out: %s", req.Body)
	}
}

func TestAmountsMustBeDecimalStrings(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request, _ int) { writeJSON(w, 201, ok(sessionJSON)) })
	c := api.client(t)
	ctx := context.Background()
	for _, amount := range []string{"", "49,00", "1e3", "-5", "+5", " 5", "5.", ".5", "NaN", "0x10"} {
		_, err := c.PaymentSessions.Create(ctx, &PaymentSessionParams{Amount: amount, Currency: "USD"})
		var inv *InvalidRequestError
		if !errors.As(err, &inv) || inv.Code != CodeInvalidArgument || inv.HTTPStatus != 0 {
			t.Fatalf("amount %q: want INVALID_ARGUMENT, got %v", amount, err)
		}
	}
	if _, err := c.CryptoPayments.Create(ctx, &CryptoPaymentParams{Amount: "10", Currency: "USDT", Network: "TRON", OrderID: "o-1", UnderpaidTolerancePercent: "1,5"}); err == nil {
		t.Fatal("a tolerance with a comma must be refused")
	}
	if _, err := c.MobileMoneyCollections.Create(ctx, &CollectionParams{Service: "svc", Amount: "1.5e2", Currency: "XAF", PhoneNumber: "237670000789", Reference: "r"}); err == nil {
		t.Fatal("an exponent must be refused")
	}
	if _, err := c.PaymentSessions.Create(ctx, nil); err == nil {
		t.Fatal("nil params must be refused")
	}
	if _, err := c.PaymentSessions.Create(ctx, &PaymentSessionParams{Amount: "1", Currency: "USD", Methods: []string{"card"}}); err == nil {
		t.Fatal("an unknown method must be refused")
	}
	if n := len(api.calls()); n != 0 {
		t.Fatalf("nothing may be sent for an invalid amount, got %d calls", n)
	}
	for _, amount := range []string{"49", "49.00", "0.000001", "5000"} {
		if _, err := c.PaymentSessions.Create(ctx, &PaymentSessionParams{Amount: amount, Currency: "USD"}); err != nil {
			t.Fatalf("amount %q refused: %v", amount, err)
		}
	}
}

func TestRequiredFieldsAndIDs(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request, _ int) { writeJSON(w, 200, ok(sessionJSON)) })
	c := api.client(t)
	ctx := context.Background()
	if _, err := c.PaymentSessions.Create(ctx, &PaymentSessionParams{Amount: "1"}); err == nil || !strings.Contains(err.Error(), "currency") {
		t.Fatalf("currency required: %v", err)
	}
	if _, err := c.CryptoPayments.Create(ctx, &CryptoPaymentParams{Amount: "1", Currency: "USDT", Network: "TRON"}); err == nil || !strings.Contains(err.Error(), "order_id") {
		t.Fatalf("order_id required: %v", err)
	}
	if _, err := c.MobileMoneyPaymentLinks.Create(ctx, &PaymentLinkParams{Service: "s", Amount: "1", Currency: "XAF"}); err == nil || !strings.Contains(err.Error(), "description") {
		t.Fatalf("description required: %v", err)
	}
	if _, err := c.PaymentSessions.Retrieve(ctx, "  "); err == nil {
		t.Fatal("an empty id must be refused")
	}
	if _, err := c.PaymentSessions.Retrieve(ctx, "a/../b?x"); err != nil {
		t.Fatal(err)
	}
	if got := api.calls()[0].Path; got != "/v1/payment-sessions/a%2F..%2Fb%3Fx" {
		t.Fatalf("the id must be escaped in the path: %s", got)
	}
	if _, err := c.PaymentSessions.Retrieve(nil, "x"); err == nil { //nolint:staticcheck // a nil context is refused
		t.Fatal("a nil context must be refused")
	}
}

func TestErrorsAreTyped(t *testing.T) {
	cases := []struct {
		status int
		body   any
		check  func(error) bool
		code   string
	}{
		{401, apiErr("AUTHENTICATION_FAILED", "Invalid key", nil), func(e error) bool { var x *AuthenticationError; return errors.As(e, &x) }, "AUTHENTICATION_FAILED"},
		{403, apiErr("IP_NOT_ALLOWED", "IP not allowed", nil), func(e error) bool { var x *PermissionError; return errors.As(e, &x) }, "IP_NOT_ALLOWED"},
		{404, apiErr("RESOURCE_NOT_FOUND", "Not found", nil), func(e error) bool { var x *NotFoundError; return errors.As(e, &x) }, "RESOURCE_NOT_FOUND"},
		{409, apiErr("IDEMPOTENCY_CONFLICT", "Reference reused", nil), func(e error) bool { var x *ConflictError; return errors.As(e, &x) }, "IDEMPOTENCY_CONFLICT"},
		{409, apiErr("PAYMENT_SESSION_CLOSED", "Closed", map[string]any{"reason": "money_received"}), func(e error) bool { var x *ConflictError; return errors.As(e, &x) }, "PAYMENT_SESSION_CLOSED"},
		{422, apiErr("VALIDATION_ERROR", "Invalid", map[string]any{"amount": "Too small"}), func(e error) bool { var x *InvalidRequestError; return errors.As(e, &x) }, "VALIDATION_ERROR"},
		{429, apiErr("RATE_LIMIT_EXCEEDED", "Slow down", map[string]any{"retry_after": 30}), func(e error) bool { var x *RateLimitError; return errors.As(e, &x) }, "RATE_LIMIT_EXCEEDED"},
		{500, apiErr("INTERNAL_ERROR", "Oops", nil), func(e error) bool { var x *APIError; return errors.As(e, &x) }, "INTERNAL_ERROR"},
		{502, "<html>Bad gateway</html>", func(e error) bool { var x *APIError; return errors.As(e, &x) }, CodeAPIError},
		{200, map[string]any{"success": false, "error": map[string]any{"code": "OPERATION_FAILED", "message": "No"}}, func(e error) bool { var x *APIError; return errors.As(e, &x) }, "OPERATION_FAILED"},
	}
	for _, tc := range cases {
		api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request, _ int) {
			if s, isString := tc.body.(string); isString {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, s)
				return
			}
			writeJSON(w, tc.status, tc.body)
		})
		_, err := api.client(t, WithMaxRetries(0)).PaymentSessions.Create(context.Background(), &PaymentSessionParams{Amount: "1.00", Currency: "USD"})
		if err == nil || !tc.check(err) {
			t.Fatalf("HTTP %d: wrong error type %T: %v", tc.status, err, err)
		}
		var kerr *Error
		if !errors.As(err, &kerr) || kerr.Code != tc.code || kerr.HTTPStatus != tc.status || kerr.RequestID == "" {
			t.Fatalf("HTTP %d: base error %+v", tc.status, kerr)
		}
		switch tc.code {
		case "VALIDATION_ERROR":
			if kerr.FieldErrors()["amount"] != "Too small" {
				t.Fatalf("field errors: %v", kerr.FieldErrors())
			}
		case "RATE_LIMIT_EXCEEDED":
			if kerr.RetryAfter() != 30 {
				t.Fatalf("retry after: %d", kerr.RetryAfter())
			}
		case "PAYMENT_SESSION_CLOSED":
			if kerr.Details["reason"] != "money_received" || len(kerr.FieldErrors()) != 0 {
				t.Fatalf("details: %v", kerr.Details)
			}
		}
		if !strings.Contains(err.Error(), tc.code) {
			t.Fatalf("Error() must contain the code: %s", err.Error())
		}
	}
}

func TestSecretsNeverAppearInErrors(t *testing.T) {
	echo := "Bad key " + testKey + " and pk_live_fake_zzz and whsec_fake_abc and cs 6f1c_secret_abcdefghijkl"
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeJSON(w, 401, apiErr("AUTHENTICATION_FAILED", echo, map[string]any{"key": testKey}))
	})
	_, err := api.client(t).PaymentSessions.Retrieve(context.Background(), "x")
	var kerr *Error
	if !errors.As(err, &kerr) {
		t.Fatal(err)
	}
	dump, _ := json.Marshal(kerr)
	for _, text := range []string{err.Error(), kerr.Message, string(dump)} {
		for _, secret := range []string{testKey, "pk_live_fake_zzz", "whsec_fake_abc", "_secret_abcdefghijkl"} {
			if strings.Contains(text, secret) {
				t.Fatalf("secret %q leaked in %q", secret, text)
			}
		}
	}
	if !strings.Contains(kerr.Message, "sk_***") {
		t.Fatalf("the key must be masked: %s", kerr.Message)
	}
}

func TestReadsAreRetriedWithANewRequestID(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request, attempt int) {
		if attempt < 2 {
			writeJSON(w, 503, apiErr("INTERNAL_ERROR", "busy", nil))
			return
		}
		writeJSON(w, 200, ok(sessionJSON))
	})
	c := api.client(t)
	var waits []time.Duration
	c.req.sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	if _, err := c.PaymentSessions.Retrieve(context.Background(), "abc"); err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	calls := api.calls()
	if len(calls) != 3 {
		t.Fatalf("want 3 attempts, got %d", len(calls))
	}
	if calls[0].Header.Get("X-Request-ID") == calls[1].Header.Get("X-Request-ID") {
		t.Fatal("each attempt needs a new X-Request-ID")
	}
	if len(waits) != 2 || waits[0] != 500*time.Millisecond || waits[1] != time.Second {
		t.Fatalf("growing waits: %v", waits)
	}
}

func TestRetryLimitsAndCases(t *testing.T) {
	type scenario struct {
		name   string
		status int
		body   map[string]any
		post   bool
		want   int
		opts   []Option
	}
	scenarios := []scenario{
		{"POST is never retried", 503, apiErr("INTERNAL_ERROR", "busy", nil), true, 1, nil},
		{"POST 429 is never retried", 429, apiErr("RATE_LIMIT_EXCEEDED", "slow", map[string]any{"retry_after": 1}), true, 1, nil},
		{"404 is not retried", 404, apiErr("RESOURCE_NOT_FOUND", "no", nil), false, 1, nil},
		{"GET 5xx: 1 + max retries", 500, apiErr("INTERNAL_ERROR", "busy", nil), false, 3, nil},
		{"retries turned off", 500, apiErr("INTERNAL_ERROR", "busy", nil), false, 1, []Option{WithMaxRetries(0)}},
		{"429 within the max delay", 429, apiErr("RATE_LIMIT_EXCEEDED", "slow", map[string]any{"retry_after": 2}), false, 3, nil},
		{"429 asking too long a wait", 429, apiErr("RATE_LIMIT_EXCEEDED", "slow", map[string]any{"retry_after": 60}), false, 1, nil},
	}
	for _, sc := range scenarios {
		api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request, _ int) { writeJSON(w, sc.status, sc.body) })
		c := api.client(t, sc.opts...)
		var err error
		if sc.post {
			_, err = c.PaymentSessions.Cancel(context.Background(), "abc")
		} else {
			_, err = c.PaymentSessions.Retrieve(context.Background(), "abc")
		}
		if err == nil {
			t.Fatalf("%s: want an error", sc.name)
		}
		if got := len(api.calls()); got != sc.want {
			t.Fatalf("%s: want %d attempts, got %d", sc.name, sc.want, got)
		}
	}
}

func TestRetryAfterHeaderIsUsed(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request, attempt int) {
		if attempt == 0 {
			w.Header().Set("Retry-After", "3")
			writeJSON(w, 429, apiErr("RATE_LIMIT_EXCEEDED", "slow", nil))
			return
		}
		writeJSON(w, 200, ok([]any{}))
	})
	c := api.client(t)
	var waits []time.Duration
	c.req.sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	if _, err := c.CryptoAssets.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(waits) != 1 || waits[0] != 3*time.Second {
		t.Fatalf("waits: %v", waits)
	}
}

func TestTimeoutAndCancel(t *testing.T) {
	release := make(chan struct{})
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
		writeJSON(w, 200, ok(sessionJSON))
	})
	t.Cleanup(func() { close(release) })

	c := api.client(t, WithTimeout(50*time.Millisecond), WithMaxRetries(0))
	_, err := c.PaymentSessions.Create(context.Background(), &PaymentSessionParams{Amount: "1.00", Currency: "USD", Reference: "r-1"})
	var conn *ConnectionError
	if !errors.As(err, &conn) || conn.Code != CodeTimeout || conn.RequestID == "" {
		t.Fatalf("want TIMEOUT, got %v", err)
	}
	if !strings.Contains(conn.Message, "same reference") {
		t.Fatalf("a POST timeout must explain how to retry safely: %s", conn.Message)
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(30 * time.Millisecond); cancel() }()
	_, err = api.client(t).PaymentSessions.Retrieve(ctx, "abc")
	if !errors.As(err, &conn) || conn.Code != CodeAborted || !errors.Is(err, context.Canceled) {
		t.Fatalf("want ABORTED wrapping context.Canceled, got %v", err)
	}

	done, stop := context.WithCancel(context.Background())
	stop()
	if _, err := api.client(t).CryptoAssets.List(done); !errors.Is(err, context.Canceled) {
		t.Fatalf("an already cancelled context: %v", err)
	}
}

func TestNetworkErrorIsRetriedForReadsOnly(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request, _ int) {})
	url := api.server.URL
	api.server.Close()
	c, _ := NewClient(testKey, WithBaseURL(url+"/v1"))
	attempts := 0
	c.req.sleep = func(context.Context, time.Duration) error { attempts++; return nil }
	_, err := c.PaymentSessions.Retrieve(context.Background(), "abc")
	var conn *ConnectionError
	if !errors.As(err, &conn) || conn.Code != CodeNetworkError || attempts != 2 {
		t.Fatalf("want NETWORK_ERROR after 2 retries, got %v (%d)", err, attempts)
	}
	attempts = 0
	_, err = c.CryptoPayments.Create(context.Background(), &CryptoPaymentParams{Amount: "10", Currency: "USDT", Network: "TRON", OrderID: "o-1"})
	if !errors.As(err, &conn) || attempts != 0 || !strings.Contains(conn.Message, "order_id") {
		t.Fatalf("a POST is never retried: %v (%d)", err, attempts)
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	target := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request, _ int) { writeJSON(w, 200, ok(sessionJSON)) })
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		http.Redirect(w, r, target.server.URL+"/steal", http.StatusFound)
	})
	_, err := api.client(t, WithMaxRetries(0)).PaymentSessions.Retrieve(context.Background(), "abc")
	var apiError *APIError
	if !errors.As(err, &apiError) || apiError.Code != CodeAPIError {
		t.Fatalf("want API_ERROR, got %v", err)
	}
	if len(target.calls()) != 0 {
		t.Fatal("the redirect was followed with the secret key")
	}
}

func TestOwnRequestIDAndCustomHTTPClient(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request, attempt int) {
		if attempt == 0 {
			writeJSON(w, 500, apiErr("INTERNAL_ERROR", "busy", nil))
			return
		}
		w.Header().Set("X-Request-ID", "req_from_header")
		writeJSON(w, 200, map[string]any{"success": true, "data": sessionJSON})
	})
	used := false
	hc := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		used = true
		return http.DefaultTransport.RoundTrip(r)
	})}
	c := api.client(t, WithHTTPClient(hc))
	s, err := c.PaymentSessions.Retrieve(WithRequestID(context.Background(), "order-1042-check"), "abc")
	if err != nil {
		t.Fatal(err)
	}
	if !used {
		t.Fatal("the custom HTTP client was not used")
	}
	for _, call := range api.calls() {
		if call.Header.Get("X-Request-ID") != "order-1042-check" {
			t.Fatalf("own request id not sent: %s", call.Header.Get("X-Request-ID"))
		}
	}
	if s.Response.RequestID != "req_from_header" {
		t.Fatalf("request id from the header: %s", s.Response.RequestID)
	}
	if _, err := c.PaymentSessions.Retrieve(WithRequestID(context.Background(), "bad id!"), "abc"); err == nil {
		t.Fatal("an invalid request id must be refused")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestListsAndPagination(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		switch {
		case r.URL.Path == "/v1/payment-sessions":
			writeJSON(w, 200, map[string]any{"success": true, "data": []any{sessionJSON}, "pagination": map[string]any{"page": 2, "limit": 1, "total": 3, "pages": 3}})
		case r.URL.Path == "/v1/crypto/payments" && r.URL.Query().Get("cursor") == "":
			writeJSON(w, 200, map[string]any{"success": true, "data": []any{map[string]any{"id": "p1", "status": "paid"}, map[string]any{"id": "p2", "status": "paid"}}, "pagination": map[string]any{"next_cursor": "c2"}})
		case r.URL.Path == "/v1/crypto/payments":
			writeJSON(w, 200, map[string]any{"success": true, "data": []any{map[string]any{"id": "p3", "status": "paid_over"}}, "pagination": map[string]any{"next_cursor": nil}})
		case r.URL.Path == "/v1/mobile-money/collections", r.URL.Path == "/v1/mobile-money/payment-links":
			writeJSON(w, 200, map[string]any{"success": true, "data": []any{}, "pagination": map[string]any{"page": 1, "limit": 20, "total": 0, "pages": 0}})
		default:
			writeJSON(w, 404, apiErr("RESOURCE_NOT_FOUND", "no", nil))
		}
	})
	c := api.client(t)
	ctx := context.Background()
	page, err := c.PaymentSessions.List(ctx, &PaymentSessionListParams{Status: SessionOpen, Page: 2, Limit: 1})
	if err != nil || len(page.Data) != 1 || page.Pagination.Total != 3 || !page.HasMore() {
		t.Fatalf("sessions page: %+v %v", page, err)
	}
	if q := api.calls()[0].Query; q != "limit=1&page=2&status=open" {
		t.Fatalf("query: %s", q)
	}
	it := c.CryptoPayments.Iter(ctx, &CryptoPaymentListParams{Status: CryptoPaid, Limit: 2})
	var ids []string
	for it.Next() {
		ids = append(ids, it.Current().ID)
	}
	if it.Err() != nil || strings.Join(ids, ",") != "p1,p2,p3" {
		t.Fatalf("iterator: %v %v", ids, it.Err())
	}
	if q := api.calls()[2].Query; q != "cursor=c2&limit=2&status=paid" {
		t.Fatalf("cursor query: %s", q)
	}
	if mm, err := c.MobileMoneyCollections.List(ctx, nil); err != nil || mm.HasMore() {
		t.Fatalf("collections: %v", err)
	}
	if links, err := c.MobileMoneyPaymentLinks.List(ctx, &PaymentLinkListParams{Service: "shop", Status: LinkActive}); err != nil || len(links.Data) != 0 {
		t.Fatalf("links: %v", err)
	}
}

func TestEveryRoute(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		p := r.URL.Path
		switch {
		case p == "/v1/crypto/assets":
			writeJSON(w, 200, ok([]any{map[string]any{"currency": "USDT", "network": "TRON", "name": "Tether USD", "decimals": 6, "available": true, "testnet": "nile"}}))
		case strings.HasPrefix(p, "/v1/crypto/payments/") && r.Method == "GET":
			writeJSON(w, 200, ok(map[string]any{"id": "p1", "status": "paid", "amount": "10.000000", "memo": "", "transfers": []any{map[string]any{"txid": "t1", "amount": "11.000000", "block": 88716366, "status": "confirmed", "counted": true}}, "history": []any{map[string]any{"from": nil, "to": "created"}, map[string]any{"from": "created", "to": "paid"}}}))
		case strings.HasPrefix(p, "/v1/crypto/payments"):
			writeJSON(w, 201, ok(map[string]any{"id": "p1", "status": "created", "address": "TXYZfake", "amount_to_pay": "11.000000", "checkout_url": "https://kemypay.com/pay/crypto/p1"}))
		case strings.HasPrefix(p, "/v1/mobile-money/collections"):
			writeJSON(w, 201, ok(map[string]any{"code": "MM-1", "status": "processing", "value": "5000", "amount": "5000", "net_amount": "4800"}))
		case strings.HasPrefix(p, "/v1/mobile-money/payment-links"):
			writeJSON(w, 201, ok(map[string]any{"code": "PL-1", "url": "https://kemypay.com/l/PL-1", "status": "active", "notify_customer": true, "payment": nil}))
		case strings.HasSuffix(p, "/cancel"):
			s := map[string]any{}
			for k, v := range sessionJSON {
				s[k] = v
			}
			s["status"] = "cancelled"
			writeJSON(w, 200, ok(s))
		default:
			writeJSON(w, 404, apiErr("RESOURCE_NOT_FOUND", "no", nil))
		}
	})
	c := api.client(t)
	ctx := context.Background()

	assets, err := c.CryptoAssets.List(ctx)
	if err != nil || len(assets) != 1 || assets[0].Decimals != 6 || assets[0].Testnet == nil || *assets[0].Testnet != "nile" {
		t.Fatalf("assets: %+v %v", assets, err)
	}
	cp, err := c.CryptoPayments.Create(ctx, &CryptoPaymentParams{Amount: "10", Currency: "USDT", Network: "TRON", OrderID: "o-1", ExpiresInMinutes: 30, UnderpaidTolerancePercent: "1.5"})
	if err != nil || cp.Address != "TXYZfake" || cp.AmountToPay != "11.000000" || cp.Response.HTTPStatus != 201 {
		t.Fatalf("crypto create: %+v %v", cp, err)
	}
	detail, err := c.CryptoPayments.Retrieve(ctx, "p1")
	if err != nil || !detail.IsFullyPaid() || len(detail.Transfers) != 1 || detail.Transfers[0].Block != 88716366 || len(detail.History) != 2 || detail.History[0].From != nil {
		t.Fatalf("crypto retrieve: %+v %v", detail, err)
	}
	if _, err := c.CryptoPayments.Cancel(ctx, "p1"); err != nil {
		t.Fatal(err)
	}
	coll, err := c.MobileMoneyCollections.Create(ctx, &CollectionParams{Service: "shop", Amount: "5000", Currency: "XAF", PhoneNumber: "237670000789", Reference: "order-7", FeeBearer: FeeBearerCustomer})
	if err != nil || coll.Code != "MM-1" || coll.NetAmount != "4800" {
		t.Fatalf("collection: %+v %v", coll, err)
	}
	if _, err := c.MobileMoneyCollections.Retrieve(ctx, "MM-1"); err != nil {
		t.Fatal(err)
	}
	link, err := c.MobileMoneyPaymentLinks.Create(ctx, &PaymentLinkParams{Service: "shop", Amount: "5000", Currency: "XAF", Description: "Order 7", NotifyCustomer: Bool(true)})
	if err != nil || link.URL == "" || !link.NotifyCustomer {
		t.Fatalf("link: %+v %v", link, err)
	}
	if _, err := c.MobileMoneyPaymentLinks.Retrieve(ctx, "PL-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.MobileMoneyPaymentLinks.Disable(ctx, "PL-1"); err != nil {
		t.Fatal(err)
	}
	s, err := c.PaymentSessions.Cancel(ctx, "6f1c")
	if err != nil || s.Status != SessionCancelled || s.IsCompleted() || s.IsLive() {
		t.Fatalf("session cancel: %+v %v", s, err)
	}

	want := []string{
		"GET /v1/crypto/assets", "POST /v1/crypto/payments", "GET /v1/crypto/payments/p1", "POST /v1/crypto/payments/p1/cancel",
		"POST /v1/mobile-money/collections", "GET /v1/mobile-money/collections/MM-1", "POST /v1/mobile-money/payment-links",
		"GET /v1/mobile-money/payment-links/PL-1", "POST /v1/mobile-money/payment-links/PL-1/disable", "POST /v1/payment-sessions/6f1c/cancel",
	}
	calls := api.calls()
	for i, w := range want {
		if got := calls[i].Method + " " + calls[i].Path; got != w {
			t.Fatalf("call %d: want %s, got %s", i, w, got)
		}
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(calls[1].Body), &body)
	if body["expires_in_minutes"] != float64(30) || body["underpaid_tolerance_percent"] != "1.5" || body["order_id"] != "o-1" {
		t.Fatalf("crypto body: %s", calls[1].Body)
	}
	_ = json.Unmarshal([]byte(calls[6].Body), &body)
	if body["notify_customer"] != true {
		t.Fatalf("link body: %s", calls[6].Body)
	}
	if calls[3].Body != "" || calls[3].Header.Get("Content-Type") != "" {
		t.Fatalf("a cancel sends no body: %q", calls[3].Body)
	}
}

func TestPaymentHelpers(t *testing.T) {
	paid, wrong := CryptoPaid, CryptoWrongAmount
	if !(&PaymentSessionPayment{Method: MethodCrypto, CryptoStatus: &paid}).IsFullyPaid() {
		t.Fatal("paid")
	}
	if (&PaymentSessionPayment{Method: MethodCrypto, CryptoStatus: &wrong}).IsFullyPaid() {
		t.Fatal("wrong_amount is not fully paid")
	}
	if !(&PaymentSessionPayment{Method: MethodMobileMoney}).IsFullyPaid() {
		t.Fatal("mobile money")
	}
	var none *PaymentSessionPayment
	if none.IsFullyPaid() {
		t.Fatal("nil payment")
	}
}

func TestCheckPublishableKey(t *testing.T) {
	if k, err := CheckPublishableKey("  pk_test_fake_abc "); err != nil || k != "pk_test_fake_abc" {
		t.Fatalf("%q %v", k, err)
	}
	if _, err := CheckPublishableKey("pk_live_fake_abc"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{testKey, liveKey, "", "pk_test_", "pk_other_abc"} {
		_, err := CheckPublishableKey(bad)
		var inv *InvalidRequestError
		if !errors.As(err, &inv) {
			t.Fatalf("%q must be refused: %v", bad, err)
		}
		if len(bad) > 9 && strings.Contains(err.Error(), bad) {
			t.Fatalf("the key leaked in %v", err)
		}
	}
}

func TestConcurrentUse(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request, _ int) { writeJSON(w, 200, ok(sessionJSON)) })
	c := api.client(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.PaymentSessions.Retrieve(context.Background(), "abc"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
}
