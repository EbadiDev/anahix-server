package payment

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReadOnlyReport(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer stub" {
			t.Error("request")
		}
		switch r.URL.Path {
		case "/v3/report/id":
			fmt.Fprint(w, `{"code":"id","amount":123,"paymentStatus":25,"payerName":"private"}`)
		case "/v1/withdraw/id":
			fmt.Fprint(w, `{"amount":100,"isRepaid":false,"shaba":"private"}`)
		default:
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	c := NewClientWithConfig(PayPingConfig{Endpoint: server.URL})
	for _, kind := range []string{"withdraw", "payment"} {
		result, err := c.Lookup(context.Background(), "stub", kind, "id")
		b, _ := json.Marshal(result)
		if err != nil || strings.Contains(string(b), "private") {
			t.Fatal("projection")
		}
		if _, err = c.Lookup(context.Background(), "stub", kind, "../bad"); err == nil {
			t.Fatal("invalid input")
		}
	}
	if calls != 2 {
		t.Fatal("unexpected number of requests")
	}
}
func TestPendingVerifyRetry(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v3/pay/verify" {
			t.Error("wrong path")
		}
		if calls == 1 {
			w.WriteHeader(202)
			return
		}
		if calls == 2 {
			w.WriteHeader(502)
			return
		}
		fmt.Fprint(w, `{"amount":1}`)
	}))
	defer server.Close()
	c := NewClientWithConfig(PayPingConfig{Endpoint: server.URL})
	result, status, err := c.VerifyWithRetry(context.Background(), "stub", PayPingVerifyRequest{PaymentCode: "id", PaymentRefId: 1, Amount: 1})
	if err != nil || status != 200 || result.Amount != 1 || calls != 3 {
		t.Fatal("unexpected verification")
	}
}
