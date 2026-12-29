package payment

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPayPingV3RejectsMissingToken(t *testing.T) {
	c := NewPayPingClient()

	if _, _, err := c.RequestPayment(context.Background(), "", PayPingCreateRequest{Amount: 1000}); err == nil {
		t.Fatal("RequestPayment must fail when token is empty")
	}
	if _, _, err := c.VerifyPayment(context.Background(), "", PayPingVerifyRequest{Amount: 1000, PaymentRefId: 1, PaymentCode: "PC"}); err == nil {
		t.Fatal("VerifyPayment must fail when token is empty")
	}
	if _, _, err := c.VerifyPayment(context.Background(), "tok", PayPingVerifyRequest{Amount: 1000}); err == nil {
		t.Fatal("VerifyPayment must require paymentRefId and paymentCode")
	}
}

func TestPayPingV3CreateAndVerifyEndpoints(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/v3/pay", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer real-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"paymentCode":"PC-1","url":"https://payping.ir/pay/PC-1","amount":95000}`))
	})
	mux.HandleFunc("/v3/pay/verify", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"amount":95000,"cardNumber":"6037****1234","paymentRefId":777,"code":"PC-1"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewClientWithConfig(PayPingConfig{Endpoint: srv.URL})
	code, url, err := c.RequestPayment(context.Background(), "real-token", PayPingCreateRequest{Amount: 95000, ClientRefId: "ORD-1"})
	if err != nil || code != "PC-1" || url == "" {
		t.Fatalf("RequestPayment failed: code=%q url=%q err=%v", code, url, err)
	}
	verifyRes, status, err := c.VerifyPayment(context.Background(), "real-token", PayPingVerifyRequest{
		PaymentRefId: 777, PaymentCode: "PC-1", Amount: 95000,
	})
	if err != nil || status != 200 || verifyRes == nil || verifyRes.CardNumber != "6037****1234" {
		t.Fatalf("VerifyPayment failed: res=%+v status=%d err=%v", verifyRes, status, err)
	}
}

func TestPayPingV3SimulatedRefIsNotBypassed(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid"}`))
	}))
	defer srv.Close()

	c := NewClientWithConfig(PayPingConfig{Endpoint: srv.URL})
	if _, _, err := c.VerifyPayment(context.Background(), "real-token", PayPingVerifyRequest{
		Amount: 95000, PaymentRefId: 999, PaymentCode: "SIMULATED_REF_1",
	}); err == nil {
		t.Fatal("SIMULATED refid must be sent to the gateway and rejected, not mocked as success")
	}
	if hits != 1 {
		t.Fatalf("expected gateway to be called once, got %d", hits)
	}
}

func TestPayPingV3VerifyAlreadyVerified409Code110(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"status":409,"title":"ConflictException","metaData":{"code":110,"message":{"Amount":95000,"CardNumber":"6037****1234","CardHashPan":"hash","ClientRefId":"ORD-1","PaymentRefId":777,"Code":"PC-1","PayedDate":"2026-12-29 10:00:00Z","GatewayAmount":95000}}}`))
	}))
	defer srv.Close()
	c := NewClientWithConfig(PayPingConfig{Endpoint: srv.URL})
	res, status, err := c.VerifyPayment(context.Background(), "real-token", PayPingVerifyRequest{
		Amount: 95000, PaymentRefId: 777, PaymentCode: "PC-1",
	})
	if err != nil || status != http.StatusOK || res == nil {
		t.Fatalf("expected already-verified 409/110 as success: res=%+v status=%d err=%v", res, status, err)
	}
	if res.Amount != 95000 || res.PaymentRefId != 777 || res.ClientRefId != "ORD-1" || res.Code != "PC-1" || res.CardNumber != "6037****1234" {
		t.Fatalf("unexpected mapped verify response: %+v", res)
	}
}

func TestPayPingV3ReversePayment(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/v3/pay/reverse", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer real-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"amount":95000,"clientRefId":"ORD-1","paymentRefId":777,"code":"PC-1","gatewayAmount":95000,"reversedDate":"2026-12-29 10:05:00Z"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewClientWithConfig(PayPingConfig{Endpoint: srv.URL})
	res, err := c.ReversePayment(context.Background(), "real-token", PayPingReverseRequest{PaymentRefId: 777, PaymentCode: "PC-1"})
	if err != nil || res == nil || res.Code != "PC-1" || res.GatewayAmount != 95000 || res.ReversedDate == "" {
		t.Fatalf("ReversePayment failed: res=%+v err=%v", res, err)
	}
}
