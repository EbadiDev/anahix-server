package fulfillment

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestGeminiAiSubHTTPS(t *testing.T) {
	a := &GeminiAiSubAdapter{}
	if a.GetDefaultBaseURL() != "https://api-geminiai-shop.cv/api/v1" {
		t.Fatal("unexpected reseller endpoint")
	}
	c := &http.Client{Transport: resellerTestTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("request sent to invalid URL")
		return nil, nil
	})}
	for _, base := range []string{"", "http://provider.test/api/v1", "https://provider.test", "https://provider.test/api/v1?data", "https://user@provider.test/api/v1", "https:///api/v1"} {
		if _, err := a.GetBalance(c, ProviderConfig{BaseURL: base, APIKey: "fixture"}); err == nil {
			t.Errorf("accepted %q", base)
		}
	}
}

func TestGeminiAiSubQuote(t *testing.T) {
	a := &GeminiAiSubAdapter{}
	cfg := ProviderConfig{BaseURL: "https://provider.test/api/v1/", APIKey: "fixture"}
	calls := 0
	valid := false
	c := &http.Client{Transport: resellerTestTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Scheme != "https" || r.Header.Get("Authorization") != "Bearer fixture" || r.Header.Get("X-API-Key") != "" {
			t.Fatal("invalid transport")
		}
		var data string
		switch r.URL.RequestURI() {
		case "/api/v1/balance":
			data = `{"available":"4.25","reserved":9}`
		case "/api/v1/products?limit=50":
			data = `{"data":{"products":[{"id":"124","name":"Example","price":"7.15","stock":8}]}}`
		case "/api/v1/quotes", "/api/v1/orders":
			var b map[string]any
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&b) != nil || b["product_id"] != "124" || b["quantity"] != float64(1) {
				t.Fatal("bad body")
			}
			if r.URL.Path == "/api/v1/quotes" {
				data = `{"unit_price":7.15}`
				if valid {
					data = `{"quote":{"unit_price":"7.150","price_version":"v2"}}`
				}
			} else {
				if !valid || b["expected_unit_price"] != "7.150" || b["price_version"] != "v2" || b["client_order_reference"] != "stable" {
					t.Fatal("invalid quote or reference")
				}
				data = `{"order":{"status":"completed","order_id":"order-1","delivery":["example"]}}`
			}
		default:
			t.Fatal("unexpected request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}
	balance, err := a.GetBalance(c, cfg)
	if err != nil || balance.BalanceUSD != 4.25 {
		t.Fatal("balance")
	}
	products, err := a.GetCatalog(c, cfg)
	if err != nil || len(products) != 1 || products[0].PriceUSD != 7.15 {
		t.Fatal("catalog")
	}
	req := ProviderOrderRequest{ProductID: "124", Quantity: 1, IdempotencyKey: "stable"}
	if _, err := a.CreateOrder(c, cfg, req); err == nil || calls != 3 {
		t.Fatal("missing price version accepted")
	}
	valid = true
	result, err := a.CreateOrder(c, cfg, req)
	if err != nil || !result.Success || result.TotalCostUSD != 7.15 || result.DeliveredPayload != "example" || calls != 5 {
		t.Fatalf("order: %v", err)
	}
}

func TestGeminiAiSubPages(t *testing.T) {
	a := &GeminiAiSubAdapter{}
	cfg := ProviderConfig{APIKey: "test", BaseURL: a.GetDefaultBaseURL()}
	c := &http.Client{Transport: resellerTestTransport(func(r *http.Request) (*http.Response, error) {
		var data string
		switch r.URL.RequestURI() {
		case "/api/v1/balance":
			data = `{"available_balance":"3.25","currency":"USD"}`
		case "/api/v1/products?limit=50":
			data = `{"total":2,"offset":0,"products":[{"product_id":"1","name":"one","unit_price":"1.25","stock":1}]}`
		case "/api/v1/products?limit=50&offset=1":
			data = `{"total":2,"offset":1,"products":[{"product_id":"2","name":"two","unit_price":"3","stock":0}]}`
		default:
			t.Fatal("unexpected request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}
	if b, err := a.GetBalance(c, cfg); err != nil || b.BalanceUSD != 3.25 {
		t.Fatal(err)
	}
	if items, err := a.GetCatalog(c, cfg); err != nil || len(items) != 2 || items[1].ID != "2" {
		t.Fatal(err)
	}
}
