// KemyPay checkout example: a tiny shop with net/http only (no framework, no database), using kemypay-go on the
// server and kemypay.js in the browser. Run it from this folder:
//
//	go run .
//
//	GET  /                   the payment page (public/), which uses kemypay.js with your PUBLISHABLE key
//	GET  /api/config         the publishable key and the product, for the page
//	POST /api/checkout       creates a payment session with your SECRET key (server side only).
//	                         Optional JSON body: {"currency": "USD" | "XAF", "methods": ["crypto"] | ["mobile_money"]}
//	GET  /api/orders/{ref}   order status, confirmed by the webhook and by the API (never by the browser)
//	POST /webhooks/kemypay   receives and verifies KemyPay webhooks
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	kemypay "github.com/Kemypay/kemypay-go"
	"github.com/Kemypay/kemypay-go/webhook"
)

//go:embed public
var publicFiles embed.FS

// What this demo shop sells. The amount is always a string, in the currency's unit.
// The PRICE IS SET HERE, ON THE SERVER: the browser only picks the currency, never the amount.
var product = map[string]string{"name": "Premium T-shirt", "amount": "9.00", "currency": "USD"}

// Both currencies offer crypto (worldwide) AND mobile money.
var prices = map[string]string{"USD": "9.00", "XAF": "5000"}

// order is one order of the shop. Use your real database in production.
type order struct {
	Reference string  `json:"order"`
	SessionID string  `json:"-"`
	Status    string  `json:"status"` // pending, paid, expired, cancelled
	PaidAt    *string `json:"paid_at"`
}

// shop holds the client and an in-memory "database" of orders and processed webhook events.
type shop struct {
	client         *kemypay.Client
	publishableKey string
	webhookSecret  string
	baseURL        string

	mu        sync.Mutex
	orders    map[string]*order
	processed map[string]bool // event ids already processed: a webhook can be delivered more than once
}

func main() {
	loadDotEnv(".env")
	port := envOr("PORT", "4242")

	secretKey := os.Getenv("KEMYPAY_SECRET_KEY")
	if !strings.HasPrefix(secretKey, "sk_test_") {
		log.Fatal("Set KEMYPAY_SECRET_KEY to your TEST secret key (sk_test_…) in .env. This example never uses live keys.")
	}
	options := []kemypay.Option{kemypay.WithTimeout(20 * time.Second)}
	if base := os.Getenv("KEMYPAY_API_BASE"); base != "" {
		options = append(options, kemypay.WithBaseURL(base))
	}
	client, err := kemypay.NewClient(secretKey, options...)
	if err != nil {
		log.Fatal(err)
	}
	// The publishable key is public by design: it only works from your allowed domains.
	// CheckPublishableKey refuses a secret key here, so it can never reach the browser by mistake.
	publishableKey, err := kemypay.CheckPublishableKey(os.Getenv("KEMYPAY_PUBLISHABLE_KEY"))
	if err != nil {
		log.Fatal(err)
	}
	s := &shop{
		client:         client,
		publishableKey: publishableKey,
		webhookSecret:  os.Getenv("KEMYPAY_WEBHOOK_SECRET"),
		baseURL:        strings.TrimRight(envOr("BASE_URL", "http://localhost:"+port), "/"),
		orders:         map[string]*order{},
		processed:      map[string]bool{},
	}
	if s.webhookSecret == "" {
		log.Print("KEMYPAY_WEBHOOK_SECRET is not set: webhooks will be refused until you add it.")
	}

	static, _ := fs.Sub(publicFiles, "public")
	mux := http.NewServeMux()
	mux.HandleFunc("/api/config", s.handleConfig)
	mux.HandleFunc("/api/checkout", s.handleCheckout)
	mux.HandleFunc("/api/orders/", s.handleOrder)
	mux.HandleFunc("/webhooks/kemypay", s.handleWebhook)
	mux.Handle("/", http.FileServer(http.FS(static)))

	server := &http.Server{Addr: "localhost:" + port, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Printf("KemyPay checkout example running on %s (test mode)", s.baseURL)
	log.Fatal(server.ListenAndServe())
}

// ── Checkout ──

func (s *shop) handleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{
		"publishableKey": s.publishableKey,
		"apiBase":        s.client.BaseURL(),
		"product":        product,
		"prices":         prices,
	})
}

type checkoutInput struct {
	Currency string   `json:"currency"`
	Methods  []string `json:"methods"`
}

// handleCheckout creates the payment session. Only the shopper's choices (currency, methods) come from the
// browser, never an amount.
func (s *shop) handleCheckout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var input checkoutInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&input); err != nil && !errors.Is(err, io.EOF) {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "The body must be JSON."})
		return
	}
	currency := input.Currency
	if currency == "" {
		currency = product["currency"]
	}
	amount, known := prices[currency]
	if !known {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "Unknown currency. Use USD or XAF."})
		return
	}
	if !validMethods(input.Methods) {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": `"methods" must be ["crypto"], ["mobile_money"] or ["crypto", "mobile_money"], or be left out.`})
		return
	}

	reference := "order-" + time.Now().UTC().Format("20060102150405") + "-" + randomHex(3)
	session, err := s.client.PaymentSessions.Create(r.Context(), &kemypay.PaymentSessionParams{
		Amount:      amount, // a string, from the server
		Currency:    currency,
		Description: product["name"],
		Reference:   reference,     // idempotent: a retry with the same body returns the same session
		Methods:     input.Methods, // empty = crypto AND mobile money (the default)
		ReturnURL:   s.baseURL + "/thanks.html?order=" + url.QueryEscape(reference),
		CancelURL:   s.baseURL + "/",
		Metadata:    kemypay.Metadata{"product": product["name"]},
	})
	if err != nil {
		sendAPIError(w, err)
		return
	}

	s.mu.Lock()
	s.orders[reference] = &order{Reference: reference, SessionID: session.ID, Status: "pending"}
	s.mu.Unlock()

	// Only the client_secret and the hosted page url go to the browser. Never the secret key.
	sendJSON(w, http.StatusOK, map[string]any{
		"order":         reference,
		"client_secret": session.ClientSecret,
		"url":           session.URL,
		"expires_at":    session.ExpiresAt,
	})
}

func validMethods(methods []string) bool {
	if methods == nil {
		return true
	}
	if len(methods) == 0 || len(methods) > 2 {
		return false
	}
	seen := map[string]bool{}
	for _, m := range methods {
		if (m != kemypay.MethodCrypto && m != kemypay.MethodMobileMoney) || seen[m] {
			return false
		}
		seen[m] = true
	}
	return true
}

// handleOrder answers the thank-you page. The webhook is the main signal; reading the session with the secret key
// is the safety net. The browser's word is never trusted.
func (s *shop) handleOrder(w http.ResponseWriter, r *http.Request) {
	reference, _ := url.PathUnescape(strings.TrimPrefix(r.URL.Path, "/api/orders/"))
	s.mu.Lock()
	o, found := s.orders[reference]
	var snapshot order
	if found {
		snapshot = *o
	}
	s.mu.Unlock()
	if !found {
		sendJSON(w, http.StatusNotFound, map[string]string{"error": "Unknown order"})
		return
	}
	if snapshot.Status == "pending" {
		session, err := s.client.PaymentSessions.Retrieve(r.Context(), snapshot.SessionID)
		if err != nil {
			sendAPIError(w, err)
			return
		}
		switch session.Status {
		case kemypay.SessionCompleted:
			s.fulfil(reference, "api")
		case kemypay.SessionExpired, kemypay.SessionCancelled:
			s.setStatus(reference, session.Status)
		}
	}
	s.mu.Lock()
	snapshot = *s.orders[reference]
	s.mu.Unlock()
	sendJSON(w, http.StatusOK, snapshot)
}

// fulfil marks an order paid, once: never ship twice.
func (s *shop) fulfil(reference, source string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.orders[reference]
	if o == nil || o.Status == "paid" {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	o.Status, o.PaidAt = "paid", &now
	log.Printf("Order %s paid (confirmed by %s). Ship it!", reference, source)
}

func (s *shop) setStatus(reference, status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if o := s.orders[reference]; o != nil && o.Status == "pending" {
		o.Status = status
	}
}

// ── Webhooks ──

func (s *shop) handleWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.webhookSecret == "" {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "Webhook secret not configured"})
		return
	}
	// One line: checks the signature on the RAW body and the age of the delivery (5 minutes), then decodes it.
	event, err := webhook.ConstructEventFromRequest(r, s.webhookSecret)
	if err != nil {
		log.Printf("Webhook refused: %v", err)
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid signature"})
		return
	}

	s.mu.Lock()
	duplicate := s.processed[event.ID]
	s.processed[event.ID] = true
	s.mu.Unlock()
	if !duplicate {
		s.processEvent(event)
	}
	sendJSON(w, http.StatusOK, map[string]bool{"received": true}) // answer 2xx fast, or KemyPay retries
}

func (s *shop) processEvent(event *webhook.Event) {
	session, err := event.PaymentSession()
	if err != nil || session == nil {
		return // this shop only listens to payment_session.* events
	}
	reference := ""
	if session.Reference != nil {
		reference = *session.Reference
	}
	log.Printf("Webhook %s (%s) for %s", event.Type, event.Mode, reference)

	switch event.Type {
	case webhook.PaymentSessionCompleted:
		// Crypto: paid / paid_over = the full amount arrived. wrong_amount (less than asked) and paid_late also
		// complete the session (the money is on your balance): decide yourself, here we only flag it.
		if session.Payment != nil && !session.Payment.IsFullyPaid() {
			log.Printf("Order %s: crypto payment %s. Check the amount received before shipping.", reference, *session.Payment.CryptoStatus)
		}
		s.fulfil(reference, "webhook")
	case webhook.PaymentSessionExpired, webhook.PaymentSessionCancelled:
		s.setStatus(reference, strings.TrimPrefix(event.Type, "payment_session."))
	case webhook.PaymentSessionPaymentFailed:
		// A mobile money attempt failed: the session stays open, the customer can try again.
	}
}

// ── Tiny plumbing ──

func sendJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// sendAPIError logs a KemyPay error (stable code, request id, never a key) and answers the page.
func sendAPIError(w http.ResponseWriter, err error) {
	var kerr *kemypay.Error
	if !errors.As(err, &kerr) {
		if errors.Is(err, context.Canceled) {
			return
		}
		sendJSON(w, http.StatusInternalServerError, map[string]string{"error": "Unexpected error"})
		return
	}
	log.Printf("KemyPay error %s (HTTP %d, request %s): %s", kerr.Code, kerr.HTTPStatus, kerr.RequestID, kerr.Message)
	status := http.StatusBadGateway
	if kerr.HTTPStatus >= 400 && kerr.HTTPStatus < 500 {
		status = http.StatusBadRequest
	}
	sendJSON(w, status, map[string]string{"error": kerr.Message, "code": kerr.Code})
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// loadDotEnv reads KEY=VALUE lines of the example's .env file into the environment (real environment variables win).
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if i := strings.Index(value, " #"); i >= 0 {
			value = value[:i]
		}
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		if _, set := os.LookupEnv(name); !set {
			_ = os.Setenv(name, value)
		}
	}
}
