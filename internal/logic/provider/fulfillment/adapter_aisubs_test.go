package fulfillment

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAISUBSAdapterCatalogBalanceAndOrder(t *testing.T) {
	var lastOrder map[string]interface{}
	mux := http.NewServeMux()
	mux.HandleFunc("/products", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "aisk_test" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"ok": true,
			"products": []map[string]interface{}{
				{
					"id": "gemini-pro-18m", "name": "Gemini Pro 18 Months", "delivery": "link",
					"warranty": "none", "stock": 2, "shop_stock": 15,
					"can_buy":    map[string]interface{}{"IDR": 2, "USD": 2},
					"price":      map[string]interface{}{"IDR": 12500, "USD": 0.7},
					"shop_price": map[string]interface{}{"IDR": 13500, "USD": 0.76},
					"tiers": []map[string]interface{}{
						{"min": 10, "price": map[string]interface{}{"IDR": 12000, "USD": 0.67}},
					},
				},
				{
					"id": "chatgpt-plus", "name": "ChatGPT Plus", "delivery": "account",
					"warranty": "7d", "stock": 0, "shop_stock": 5,
					"can_buy": map[string]interface{}{"IDR": 0, "USD": 0},
					"price":   map[string]interface{}{"IDR": 65000, "USD": 3.5},
				},
			},
		})
	})
	mux.HandleFunc("/balance", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"ok":          true,
			"balance":     map[string]interface{}{"IDR": 175000, "USD": 12.5},
			"daily_limit": map[string]interface{}{"IDR": 2000000, "USD": 120},
			"spent_today": map[string]interface{}{"IDR": 325000, "USD": 0},
			"tools": map[string]interface{}{
				"autoreg": map[string]interface{}{"IDR": 35000, "USD": 0},
			},
		})
	})
	mux.HandleFunc("/orders", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&lastOrder)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"ok": true, "replayed": false,
			"order": map[string]interface{}{
				"code": "API-7KQ2M9XH4TDA", "client_order_id": lastOrder["client_order_id"],
				"product": lastOrder["product"], "quantity": lastOrder["quantity"],
				"currency": lastOrder["currency"], "unit_price": 0.7, "total": 0.7,
				"status": "delivered",
				"items": []map[string]interface{}{
					{"type": "link", "link": "https://example.com/activate/abc"},
				},
			},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	t.Setenv("AISUBS_CURRENCY", "USD")
	adapter := &AISUBSAdapter{}
	cfg := ProviderConfig{Key: ProviderAISUBS, APIKey: "aisk_test", BaseURL: srv.URL}

	bal, err := adapter.GetBalance(srv.Client(), cfg)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	if bal.BalanceUSD < 22 || bal.BalanceUSD > 23 {
		t.Fatalf("unexpected balance USD: %v", bal.BalanceUSD)
	}

	items, err := adapter.GetCatalog(srv.Client(), cfg)
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 products, got %d", len(items))
	}
	gemini := items[0]
	if gemini.ID != "gemini-pro-18m" || gemini.PriceUSD != 0.7 || gemini.Stock != 2 || !gemini.InStock {
		t.Fatalf("unexpected gemini mapping: %+v", gemini)
	}
	if gemini.DeliveredPayloadType != "activation_link" || gemini.DeliveryKind != "link" || len(gemini.Tiers) != 1 {
		t.Fatalf("unexpected gemini metadata: %+v", gemini)
	}
	chatgpt := items[1]
	if chatgpt.InStock || chatgpt.DeliveredPayloadType != "credentials_pair" {
		t.Fatalf("unexpected chatgpt mapping: %+v", chatgpt)
	}

	longKey := strings.Repeat("x", 100)
	res, err := adapter.CreateOrder(srv.Client(), cfg, ProviderOrderRequest{
		ProductID: "gemini-pro-18m", Quantity: 1, IdempotencyKey: longKey,
	})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	if !res.Success || res.OrderID != "API-7KQ2M9XH4TDA" || res.DeliveredPayload != "https://example.com/activate/abc" {
		t.Fatalf("unexpected order result: %+v", res)
	}
	if res.PayloadType != "activation_link" {
		t.Fatalf("expected activation_link payload type, got %s", res.PayloadType)
	}
	clientID, _ := lastOrder["client_order_id"].(string)
	if len(clientID) == 0 || len(clientID) > 64 || !strings.HasPrefix(clientID, "anx-") {
		t.Fatalf("invalid client_order_id derived: %q", clientID)
	}
	if lastOrder["product"] != "gemini-pro-18m" || lastOrder["currency"] != "USD" {
		t.Fatalf("unexpected order payload: %+v", lastOrder)
	}
}

func TestAISUBSAdapterAccountAndErrorMapping(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/orders", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["product"] == "chatgpt-plus" {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"ok": true,
				"order": map[string]interface{}{
					"code": "API-ACC", "product": "chatgpt-plus", "quantity": 1, "currency": "USD",
					"unit_price": 3.5, "total": 3.5, "status": "delivered",
					"items": []map[string]interface{}{
						{"type": "account", "email": "a@b.com", "password": "secret", "two_factor": "JBSW",
							"mail_email": "m@b.com", "mail_url": "https://mail.example/read"},
					},
				},
			})
			return
		}
		w.WriteHeader(http.StatusPaymentRequired)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"ok": false,
			"error": map[string]interface{}{
				"code": "INSUFFICIENT_BALANCE", "message": "Need USD 3.5, have USD 0",
				"needed": 3.5, "balance": 0,
			},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	adapter := &AISUBSAdapter{}
	cfg := ProviderConfig{Key: ProviderAISUBS, APIKey: "aisk_test", BaseURL: srv.URL}

	res, err := adapter.CreateOrder(srv.Client(), cfg, ProviderOrderRequest{ProductID: "chatgpt-plus", Quantity: 1, IdempotencyKey: "k1"})
	if err != nil || !res.Success {
		t.Fatalf("account order failed: res=%+v err=%v", res, err)
	}
	if res.PayloadType != "credentials_pair" || !strings.Contains(res.DeliveredPayload, `"email":"a@b.com"`) {
		t.Fatalf("unexpected account payload: type=%s payload=%s", res.PayloadType, res.DeliveredPayload)
	}
	if res.Credentials["email"] != "a@b.com" || res.Credentials["two_factor"] != "JBSW" {
		t.Fatalf("unexpected credentials map: %+v", res.Credentials)
	}

	_, err = adapter.CreateOrder(srv.Client(), cfg, ProviderOrderRequest{ProductID: "no-balance", Quantity: 1, IdempotencyKey: "k2"})
	if err == nil || !strings.Contains(err.Error(), "موجودی حساب AISUBS کافی نیست") {
		t.Fatalf("expected insufficient balance error, got %v", err)
	}
}
