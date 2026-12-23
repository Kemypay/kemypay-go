package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	kemypay "github.com/Kemypay/kemypay-go"
	"github.com/Kemypay/kemypay-go/webhook"
)

const webhookSecret = "whsec_fake_example"

func newTestShop(t *testing.T) (*shop, *int32) {
	t.Helper()
	var creates int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/v1/payment-sessions" {
			atomic.AddInt32(&creates, 1)
			var in map[string]any
			_ = json.Unmarshal(body, &in)
			if in["amount"] != "9.00" && in["amount"] != "5000" {
				t.Errorf("the amount must come from the server price list: %v", in["amount"])
			}
			w.WriteHeader(201)
			_, _ = io.WriteString(w, `{"success":true,"data":{"id":"s1","status":"open","amount":"9.00","currency":"USD","client_secret":"s1_secret_fake","url":"https://kemypay.com/pay/session/s1","expires_at":"2026-12-23T10:20:00+00:00"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"success":true,"data":{"id":"s1","status":"open"}}`)
	}))
	t.Cleanup(api.Close)
	client, err := kemypay.NewClient("sk_test_fake_example", kemypay.WithBaseURL(api.URL+"/v1"))
	if err != nil {
		t.Fatal(err)
	}
	return &shop{client: client, publishableKey: "pk_test_fake_example", webhookSecret: webhookSecret, baseURL: "http://localhost:4242",
		orders: map[string]*order{}, processed: map[string]bool{}}, &creates
}

func TestCheckoutThenWebhookFulfilsOnce(t *testing.T) {
	s, creates := newTestShop(t)

	rec := httptest.NewRecorder()
	s.handleCheckout(rec, httptest.NewRequest(http.MethodPost, "/api/checkout", strings.NewReader(`{"currency":"USD","methods":["crypto"]}`)))
	if rec.Code != 200 || *creates != 1 {
		t.Fatalf("checkout: %d %s", rec.Code, rec.Body)
	}
	var out map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out["client_secret"] != "s1_secret_fake" || strings.Contains(rec.Body.String(), "sk_test") {
		t.Fatalf("only the client secret goes to the page: %s", rec.Body)
	}
	reference := out["order"]

	body := `{"id":"evt_1","type":"payment_session.completed","mode":"test","data":{"id":"s1","status":"completed","reference":"` + reference +
		`","payment":{"method":"crypto","crypto_status":"paid"}}}`
	for i := 0; i < 2; i++ { // the same delivery twice: processed once
		req := httptest.NewRequest(http.MethodPost, "/webhooks/kemypay", strings.NewReader(body))
		req.Header.Set(webhook.SignatureHeader, webhook.GenerateTestHeader([]byte(body), webhookSecret, time.Now().Unix()))
		rec = httptest.NewRecorder()
		s.handleWebhook(rec, req)
		if rec.Code != 200 {
			t.Fatalf("webhook: %d %s", rec.Code, rec.Body)
		}
	}
	if s.orders[reference].Status != "paid" || len(s.processed) != 1 {
		t.Fatalf("order: %+v", s.orders[reference])
	}

	rec = httptest.NewRecorder()
	s.handleOrder(rec, httptest.NewRequest(http.MethodGet, "/api/orders/"+reference, nil))
	if !strings.Contains(rec.Body.String(), `"status":"paid"`) {
		t.Fatalf("order status: %s", rec.Body)
	}
}

func TestCheckoutRefusesBadInput(t *testing.T) {
	s, creates := newTestShop(t)
	for _, body := range []string{`{"currency":"BTC"}`, `{"methods":["card"]}`, `{"methods":["crypto","crypto"]}`, `{"methods":[]}`, `nope`} {
		rec := httptest.NewRecorder()
		s.handleCheckout(rec, httptest.NewRequest(http.MethodPost, "/api/checkout", strings.NewReader(body)))
		if rec.Code != 400 {
			t.Fatalf("%s: want 400, got %d", body, rec.Code)
		}
	}
	if *creates != 0 {
		t.Fatal("nothing may be created for bad input")
	}
}

func TestWebhookWithABadSignatureIsRefused(t *testing.T) {
	s, _ := newTestShop(t)
	req := httptest.NewRequest(http.MethodPost, "/webhooks/kemypay", strings.NewReader(`{"id":"evt_1","type":"payment_session.completed"}`))
	req.Header.Set(webhook.SignatureHeader, "t=1,v1="+strings.Repeat("0", 64))
	rec := httptest.NewRecorder()
	s.handleWebhook(rec, req)
	if rec.Code != 400 || len(s.processed) != 0 {
		t.Fatalf("want 400, got %d", rec.Code)
	}
}

func TestConfigNeverSendsTheSecretKey(t *testing.T) {
	s, _ := newTestShop(t)
	rec := httptest.NewRecorder()
	s.handleConfig(rec, httptest.NewRequest(http.MethodGet, "/api/config", nil))
	if !strings.Contains(rec.Body.String(), "pk_test_fake_example") || strings.Contains(rec.Body.String(), "sk_test") {
		t.Fatalf("config: %s", rec.Body)
	}
}
