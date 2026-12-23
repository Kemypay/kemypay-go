package webhook

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	secret  = "whsec_fake_test_secret"
	payload = `{"id":"evt_1","type":"payment_session.completed"}`
	// Reference vector, computed outside Go: HMAC-SHA256("whsec_fake_test_secret", "1766401200." + payload).
	vector    = "de5051f03a2fc3e1ff3f902c266d04a9c22cf323a3dbb204231037f31e279dc5"
	timestamp = int64(1766401200)
)

func at(ts int64) Option { return WithNow(func() time.Time { return time.Unix(ts, 0) }) }

func TestComputeSignatureMatchesTheReference(t *testing.T) {
	if got := ComputeSignature(timestamp, []byte(payload), secret); got != vector {
		t.Fatalf("signature %s, want %s", got, vector)
	}
}

func TestConstructEventAcceptsAValidDelivery(t *testing.T) {
	header := "t=1766401200,v1=" + vector
	event, err := ConstructEvent([]byte(payload), header, secret, at(timestamp+299))
	if err != nil {
		t.Fatalf("ConstructEvent: %v", err)
	}
	if event.ID != "evt_1" || event.Type != PaymentSessionCompleted || string(event.Raw) != payload {
		t.Fatalf("event: %+v", event)
	}
	// Upper-case hex, spaces, an unknown scheme and several v1 values (secret rotation) are accepted.
	header = " t=1766401200 , v0=abc, v1=" + strings.Repeat("0", 64) + ", v1=" + strings.ToUpper(vector)
	if _, err := ConstructEvent([]byte(payload), header, secret, at(timestamp)); err != nil {
		t.Fatalf("rotation header: %v", err)
	}
}

func TestConstructEventRefusesBadDeliveries(t *testing.T) {
	good := "t=1766401200,v1=" + vector
	cases := []struct {
		name, body, header, secret, code string
		now                              int64
	}{
		{"no secret", payload, good, " ", CodeSecretMissing, timestamp},
		{"no header", payload, "", secret, CodeSignatureMissing, timestamp},
		{"no timestamp", payload, "v1=" + vector, secret, CodeSignatureMissing, timestamp},
		{"no v1", payload, "t=1766401200", secret, CodeSignatureMissing, timestamp},
		{"short v1", payload, "t=1766401200,v1=abc", secret, CodeSignatureMissing, timestamp},
		{"too old", payload, good, secret, CodeTimestampOutside, timestamp + 301},
		{"too new", payload, good, secret, CodeTimestampOutside, timestamp - 301},
		{"tampered body", strings.Replace(payload, "evt_1", "evt_2", 1), good, secret, CodeSignatureInvalid, timestamp},
		{"wrong secret", payload, good, "whsec_fake_other", CodeSignatureInvalid, timestamp},
		{"timestamp changed", payload, "t=1766401201,v1=" + vector, secret, CodeSignatureInvalid, timestamp},
	}
	for _, tc := range cases {
		_, err := ConstructEvent([]byte(tc.body), tc.header, tc.secret, at(tc.now))
		var sig *SignatureVerificationError
		if !errors.As(err, &sig) || sig.Code != tc.code {
			t.Fatalf("%s: want %s, got %v", tc.name, tc.code, err)
		}
		if !IsSignatureError(err) {
			t.Fatalf("%s: IsSignatureError", tc.name)
		}
		if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "whsec_fake_other") {
			t.Fatalf("%s: the secret leaked: %v", tc.name, err)
		}
	}
}

func TestToleranceOption(t *testing.T) {
	header := GenerateTestHeader([]byte(payload), secret, timestamp)
	if _, err := ConstructEvent([]byte(payload), header, secret, at(timestamp+600), WithTolerance(10*time.Minute)); err != nil {
		t.Fatalf("10 minutes tolerance: %v", err)
	}
	if _, err := ConstructEvent([]byte(payload), header, secret, at(timestamp+600)); err == nil {
		t.Fatal("default tolerance is 5 minutes")
	}
	if !strings.HasPrefix(GenerateTestHeader([]byte(payload), secret, 0), "t=") {
		t.Fatal("test header")
	}
}

func TestSignedButNotAnEvent(t *testing.T) {
	for _, body := range []string{`not json`, `{"type":"x"}`, `{"id":"evt_1"}`, `[]`} {
		header := GenerateTestHeader([]byte(body), secret, timestamp)
		_, err := ConstructEvent([]byte(body), header, secret, at(timestamp))
		var p *PayloadError
		if !errors.As(err, &p) || p.Code != CodePayloadInvalid {
			t.Fatalf("%s: want PayloadError, got %v", body, err)
		}
	}
}

func TestTypedEventData(t *testing.T) {
	body := `{"id":"evt_9","type":"payment_session.completed","created_at":"2026-12-22T10:06:00+00:00","mode":"test",` +
		`"data":{"id":"s1","object":"payment_session","status":"completed","amount":"9.00","currency":"USD","reference":"order-1",` +
		`"methods":["crypto","mobile_money"],"payment":{"method":"crypto","mobile_money_payment":null,"crypto_status":"paid"}}}`
	header := GenerateTestHeader([]byte(body), secret, timestamp)
	event, err := ConstructEvent([]byte(body), header, secret, at(timestamp))
	if err != nil {
		t.Fatal(err)
	}
	if event.IsLive() {
		t.Fatal("test event")
	}
	s, err := event.PaymentSession()
	if err != nil || s == nil || *s.Reference != "order-1" || !s.IsCompleted() || !s.Payment.IsFullyPaid() {
		t.Fatalf("session: %+v %v", s, err)
	}
	if c, err := event.Collection(); c != nil || err != nil {
		t.Fatal("not a collection event")
	}

	body = `{"id":"evt_10","type":"crypto.payment.paid","mode":"live","data":{"id":"p1","object":"crypto_payment","object_version":4,` +
		`"status":"paid","amount":"10.000000","transfer":{"txid":"t1","amount":"11.000000","network_fee":"1.000000","fee":"0.150000","net":"9.850000"}}}`
	event, err = ConstructEvent([]byte(body), GenerateTestHeader([]byte(body), secret, timestamp), secret, at(timestamp))
	if err != nil {
		t.Fatal(err)
	}
	p, err := event.CryptoPayment()
	if err != nil || p.ObjectVersion != 4 || p.Transfer == nil || p.Transfer.Net != "9.850000" || !p.IsFullyPaid() || !event.IsLive() {
		t.Fatalf("crypto data: %+v %v", p, err)
	}
	if s, _ := event.PaymentSession(); s != nil {
		t.Fatal("not a session event")
	}

	body = `{"id":"evt_11","type":"mobile_money.collection.failed","mode":"test","data":{"code":"MM-1","status":"failed","failure_code":"insufficient_balance"}}`
	event, _ = ConstructEvent([]byte(body), GenerateTestHeader([]byte(body), secret, timestamp), secret, at(timestamp))
	c, err := event.Collection()
	if err != nil || c.FailureCode == nil || *c.FailureCode != "insufficient_balance" {
		t.Fatalf("collection: %+v %v", c, err)
	}

	body = `{"id":"evt_12","type":"payment_session.expired","data":"oops"}`
	event, _ = ConstructEvent([]byte(body), GenerateTestHeader([]byte(body), secret, timestamp), secret, at(timestamp))
	if _, err := event.PaymentSession(); err == nil {
		t.Fatal("bad data must be an error")
	}
}

func TestConstructEventFromRequest(t *testing.T) {
	now := time.Now().Unix()
	req := httptest.NewRequest(http.MethodPost, "/webhooks/kemypay", strings.NewReader(payload))
	req.Header.Set(SignatureHeader, GenerateTestHeader([]byte(payload), secret, now))
	event, err := ConstructEventFromRequest(req, secret)
	if err != nil || event.ID != "evt_1" {
		t.Fatalf("%+v %v", event, err)
	}
	big := strings.Repeat("a", MaxBodyBytes+1)
	req = httptest.NewRequest(http.MethodPost, "/webhooks/kemypay", strings.NewReader(big))
	if _, err := ConstructEventFromRequest(req, secret); !IsSignatureError(err) {
		t.Fatalf("a body too large must be refused: %v", err)
	}
	if _, err := ConstructEventFromRequest(nil, secret); err == nil {
		t.Fatal("nil request")
	}
}
