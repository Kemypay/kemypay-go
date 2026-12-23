// Package kemypay is the official Go library of the KemyPay API, for your server.
//
// Get paid in crypto by customers anywhere in the world, and by mobile money where that is how they pay.
//
//	client, err := kemypay.NewClient(os.Getenv("KEMYPAY_SECRET_KEY"))
//	if err != nil {
//		log.Fatal(err)
//	}
//	session, err := client.PaymentSessions.Create(ctx, &kemypay.PaymentSessionParams{
//		Amount:    "49.00", // always a string
//		Currency:  "USD",
//		Reference: "order-1042", // idempotent: a retry never creates a second payment
//	})
//	// Send the customer to session.URL, or give session.ClientSecret to kemypay.js in your page.
//
// Webhooks are verified with the webhook sub-package (webhook.ConstructEvent). In the browser, use kemypay.js with
// your publishable key; CheckPublishableKey refuses a secret key before it can reach a page.
//
// Documentation: https://docs.kemypay.com. Support: hi@kemypay.com.
package kemypay

import (
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Defaults of the client.
const (
	DefaultBaseURL       = "https://api.kemypay.com/v1"
	DefaultTimeout       = 30 * time.Second
	DefaultMaxRetries    = 2
	DefaultMaxRetryDelay = 8 * time.Second
	initialRetryDelay    = 500 * time.Millisecond
	maxAllowedRetries    = 10
)

// Client is the KemyPay API client, for your server. Create it once with your secret key and reuse it: it is safe
// for concurrent use.
type Client struct {
	// PaymentSessions: one payment, paid by crypto (worldwide) or mobile money, on your page or the hosted page.
	PaymentSessions *PaymentSessionService
	// CryptoAssets: the cryptos and networks your key can use right now.
	CryptoAssets *CryptoAssetService
	// CryptoPayments: a deposit address, the exact amount to send and a hosted page.
	CryptoPayments *CryptoPaymentService
	// MobileMoneyCollections: the customer approves a payment on their phone.
	MobileMoneyCollections *MobileMoneyCollectionService
	// MobileMoneyPaymentLinks: a page for a fixed amount to share, paid once, valid 24 hours.
	MobileMoneyPaymentLinks *MobileMoneyPaymentLinkService

	mode string
	req  *requestor
}

// Option configures a Client. See WithHTTPClient, WithTimeout, WithMaxRetries, WithMaxRetryDelay, WithBaseURL.
type Option func(*config) error

type config struct {
	baseURL       string
	httpClient    *http.Client
	timeout       time.Duration
	maxRetries    int
	maxRetryDelay time.Duration
}

// WithHTTPClient uses your own *http.Client (proxy, custom transport, tracing…). The SDK never changes it; the
// timeout of WithTimeout still applies to every attempt through the request context.
func WithHTTPClient(c *http.Client) Option {
	return func(cfg *config) error {
		if c == nil {
			return invalidArgument("WithHTTPClient: the client is nil.")
		}
		cfg.httpClient = c
		return nil
	}
}

// WithTimeout sets the longest time one HTTP attempt may take (default 30 s). Your context can cut it shorter.
func WithTimeout(d time.Duration) Option {
	return func(cfg *config) error {
		if d <= 0 {
			return invalidArgument("WithTimeout: the timeout must be more than 0.")
		}
		cfg.timeout = d
		return nil
	}
}

// WithMaxRetries sets how many times a read (GET) is retried after a network error, a timeout, a 5xx answer or a
// 429 (default 2, at most 10). Use 0 to turn retries off. A POST is never retried by the SDK.
func WithMaxRetries(n int) Option {
	return func(cfg *config) error {
		if n < 0 || n > maxAllowedRetries {
			return invalidArgument("WithMaxRetries: use a number between 0 and %d.", maxAllowedRetries)
		}
		cfg.maxRetries = n
		return nil
	}
}

// WithMaxRetryDelay caps the wait between two retries (default 8 s). A 429 asking to wait longer is not retried.
func WithMaxRetryDelay(d time.Duration) Option {
	return func(cfg *config) error {
		if d < 0 {
			return invalidArgument("WithMaxRetryDelay: the delay must be 0 or more.")
		}
		cfg.maxRetryDelay = d
		return nil
	}
}

// WithBaseURL changes the API base URL (default https://api.kemypay.com/v1, the same for test and live keys).
// It must use https://; http:// is accepted for localhost only, for your own tests.
func WithBaseURL(raw string) Option {
	return func(cfg *config) error {
		base, err := checkBaseURL(raw)
		if err != nil {
			return err
		}
		cfg.baseURL = base
		return nil
	}
}

// NewClient creates a client with your secret key (sk_test_… or sk_live_…). A publishable key (pk_…) is refused:
// it only works in the browser or an app, with kemypay.js.
func NewClient(secretKey string, opts ...Option) (*Client, error) {
	key := strings.TrimSpace(secretKey)
	mode, err := secretKeyMode(key)
	if err != nil {
		return nil, err
	}
	cfg := config{
		baseURL:       DefaultBaseURL,
		timeout:       DefaultTimeout,
		maxRetries:    DefaultMaxRetries,
		maxRetryDelay: DefaultMaxRetryDelay,
	}
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(&cfg); err != nil {
			return nil, err
		}
	}
	httpClient := cfg.httpClient
	if httpClient == nil {
		httpClient = &http.Client{
			// Never follow a redirect with the secret key: an API answer is never a redirect.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	first := initialRetryDelay
	if cfg.maxRetryDelay < first {
		first = cfg.maxRetryDelay
	}
	r := &requestor{
		apiKey:        key,
		baseURL:       cfg.baseURL,
		http:          httpClient,
		timeout:       cfg.timeout,
		maxRetries:    cfg.maxRetries,
		firstDelay:    first,
		maxRetryDelay: cfg.maxRetryDelay,
		sleep:         sleepContext,
	}
	return &Client{
		PaymentSessions:         &PaymentSessionService{r},
		CryptoAssets:            &CryptoAssetService{r},
		CryptoPayments:          &CryptoPaymentService{r},
		MobileMoneyCollections:  &MobileMoneyCollectionService{r},
		MobileMoneyPaymentLinks: &MobileMoneyPaymentLinkService{r},
		mode:                    mode,
		req:                     r,
	}, nil
}

// Mode is "test" for a sk_test_ key and "live" for a sk_live_ key.
func (c *Client) Mode() string { return c.mode }

// IsLive reports whether the client uses a live key.
func (c *Client) IsLive() bool { return c.mode == "live" }

// BaseURL is the API base URL in use.
func (c *Client) BaseURL() string { return c.req.baseURL }

func secretKeyMode(key string) (string, error) {
	switch {
	case key == "":
		return "", &AuthenticationError{&Error{Code: CodeInvalidAPIKey, Message: "Pass your secret key: kemypay.NewClient(\"sk_test_…\"). Find it in Developers → API keys of your KemyPay space."}}
	case strings.HasPrefix(key, "pk_"):
		return "", &AuthenticationError{&Error{Code: CodeInvalidAPIKey, Message: "This is a publishable key (pk_…): it only works in the browser or an app, with kemypay.js. Use your secret key (sk_test_… or sk_live_…) on your server."}}
	case strings.HasPrefix(key, "sk_test_") && len(key) > len("sk_test_"):
		return "test", nil
	case strings.HasPrefix(key, "sk_live_") && len(key) > len("sk_live_"):
		return "live", nil
	default:
		return "", &AuthenticationError{&Error{Code: CodeInvalidAPIKey, Message: "A secret key starts with sk_test_ or sk_live_. Find it in Developers → API keys of your KemyPay space."}}
	}
}

func checkBaseURL(raw string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "", invalidArgument("WithBaseURL: %q is not a valid URL.", base)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", invalidArgument("WithBaseURL: the URL must not carry credentials, a query or a fragment.")
	}
	host := strings.ToLower(u.Hostname())
	local := host == "localhost" || host == "::1"
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		local = true
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && !(scheme == "http" && local) {
		return "", invalidArgument("WithBaseURL: use https:// (http:// is accepted for localhost only).")
	}
	return base, nil
}

// CheckPublishableKey returns the trimmed publishable key (pk_test_… or pk_live_…), or an error if it is a secret
// key or not a KemyPay publishable key. Call it before you send a key to a web page or an app:
//
//	pk, err := kemypay.CheckPublishableKey(os.Getenv("KEMYPAY_PUBLISHABLE_KEY"))
//
// A secret key in a page would give anyone full access to your account.
func CheckPublishableKey(key string) (string, error) {
	key = strings.TrimSpace(key)
	if strings.HasPrefix(key, "sk_") {
		return "", invalidArgument("Never send your secret key (sk_…) to a browser or an app: anyone can read it there. Use your publishable key (pk_…), keep the secret key on your server, and revoke this secret key if it was ever published.")
	}
	if !(strings.HasPrefix(key, "pk_test_") && len(key) > len("pk_test_")) && !(strings.HasPrefix(key, "pk_live_") && len(key) > len("pk_live_")) {
		return "", invalidArgument("A publishable key starts with pk_test_ or pk_live_. Find it in Developers → API keys of your KemyPay space.")
	}
	return key, nil
}
