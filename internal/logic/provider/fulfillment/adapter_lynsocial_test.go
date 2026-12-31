package fulfillment

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestBuyerCatalogAndOrder(t *testing.T) {
	purchases := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Buyer-Key") != "test-only" || r.URL.RawQuery != "" {
			t.Error("unexpected authentication")
		}
		switch r.URL.Path {
		case "/products":
			fmt.Fprint(w, `{"success":true,"products":[{"productId":"item","productType":"account","name":"Test","price":{"amount":3.5,"currency":"USD"},"availability":{"available":2}},{"productId":"special","name":"Manual","price":{"amount":5,"currency":"USD"},"availability":{"available":1},"purchaseRequirements":{"customerEmail":true}}]}`)
		case "/balance":
			fmt.Fprint(w, `{"success":true,"currency":"USD","balance":9}`)
		case "/purchase":
			purchases++
			if r.Method != "POST" || r.Header.Get("Idempotency-Key") != "test-order" {
				t.Error("missing idempotency")
			}
			fmt.Fprint(w, `{"success":true,"order":{"orderCode":"test-123"},"payment":{"amount":3.5,"currency":"USD"},"delivery":{"accounts":[{"user":"test","password":"dummy"}]}}`)
		default:
			t.Error("unexpected path")
		}
	}))
	defer srv.Close()
	m := NewManager()
	m.httpClient = srv.Client()
	cfg := ProviderConfig{APIKey: "test-only", BaseURL: srv.URL}
	items, err := m.GetCatalog(ProviderLynsocial, cfg, false)
	if err != nil || len(items) != 2 || items[0].PriceUSD != 3.5 || items[0].Stock != 2 {
		t.Fatalf("catalog: %v", err)
	}
	items[0].PriceToman = 3
	again, _ := m.GetCatalog(ProviderLynsocial, cfg, false)
	if again[0].PriceToman != 0 {
		t.Fatal("mutable cache leaked pricing")
	}
	if b, err := m.GetBalance(ProviderLynsocial, cfg); err != nil || b.BalanceUSD != 9 {
		t.Fatal("balance")
	}
	req := ProviderOrderRequest{ProductID: "special", Quantity: 1, IdempotencyKey: "test-order"}
	if _, err = m.CreateOrder(ProviderLynsocial, cfg, req); err == nil {
		t.Error("special order must require manual handling")
	}
	req.ProductID = "item"
	order, err := m.CreateOrder(ProviderLynsocial, cfg, req)
	if err != nil || order.OrderID != "test-123" || !strings.Contains(order.DeliveredPayload, "dummy") || purchases != 1 {
		t.Fatal("unexpected fulfillment")
	}
}

func TestAllRegisteredSources(t *testing.T) {
	m := NewManager()
	if len(m.ListAdapters()) != len(ProviderDefinitions()) {
		t.Fatal("missing provider")
	}
	for _, def := range ProviderDefinitions() {
		a, err := m.GetAdapter(def.Key)
		if err != nil || a.GetDefaultBaseURL() != def.DefaultURL {
			t.Errorf("configuration mismatch %s", def.Key)
		}
	}
	if aisuBSBaseURL(ProviderConfig{BaseURL: "https://aisubs.id/api/v1/"}) != "https://aisubs.id/api/botshop/v1" {
		t.Fatal("legacy API path")
	}
}

// Explicit opt-in only. GET catalog from the built-in TLS origin, never order.
func TestLiveSupplierCatalog(t *testing.T) {
	if os.Getenv("ANAHIX_TEST_CATALOG") != "1" {
		t.Skip("offline by default")
	}
	m := NewManager()
	m.httpClient.Timeout = 30 * time.Second
	for _, key := range []string{ProviderPixVerify, ProviderGeminiProSub, ProviderLynsocial, ProviderAISUBS, ProviderGeminiAiSub, ProviderJeroAccounts, ProviderLootPaglu, ProviderInsightX, ProviderStackVault} {
		secret := os.Getenv("ANAHIX_TEST_" + strings.ToUpper(key))
		if secret == "" {
			continue
		}
		t.Run(key, func(t *testing.T) {
			def, _ := ProviderDefinition(key)
			items, err := m.GetCatalog(key, ProviderConfig{APIKey: secret, BaseURL: def.DefaultURL}, true)
			if err != nil {
				t.Fatal("catalog unavailable or invalid")
			}
			t.Logf("%d products", len(items))
		})
	}
}

func TestNexoraReadOnly(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer test-only" {
			t.Error("unexpected request")
		}
		fmt.Fprint(w, `{"currency":"USDT","balance":"2.50","products":[{"sku":"T01","name":"Test","price":"1.20","stock":3}]}`)
	}))
	defer srv.Close()
	a := &NexoraAdapter{}
	cfg := ProviderConfig{BaseURL: srv.URL, APIKey: "Bearer test-only"}
	items, err := a.GetCatalog(srv.Client(), cfg)
	if err != nil || len(items) != 1 || items[0].PriceUSD != 1.2 {
		t.Fatal("catalog")
	}
	if bal, err := a.GetBalance(srv.Client(), cfg); err != nil || bal.BalanceUSD != 2.5 {
		t.Fatal("balance")
	}
	if _, err := a.CreateOrder(srv.Client(), cfg, ProviderOrderRequest{}); err == nil {
		t.Fatal("unexpected purchase")
	}
}
