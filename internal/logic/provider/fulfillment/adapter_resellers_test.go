package fulfillment

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type resellerTestTransport func(r *http.Request) (*http.Response, error)

func (f resellerTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestResellerAdapters(t *testing.T) {
	cases := []struct {
		a                                   FulfillmentAdapter
		balancePath, catalogPath, orderPath string
		balance, catalog, order             string
	}{
		{&PixVerifyAdapter{}, "/profile", "/shop/categories", "",
			`{"success":true,"profile":{"credit_balance":200,"api_usable_balance":10}}`,
			`{"success":true,"categories":[{"id":9,"name":"test","price_per_unit":2,"discounted_price":1.5,"stock":{"available":3}}]}`, ""},
		{&GeminiProSubAdapter{}, "/account/balance", "/products", "/orders",
			`{"ok":true,"currency":"USD","balance":"10.00"}`,
			`{"ok":true,"products":[{"productId":9,"name":"test","price":"1.50","currency":"USD","stock":3,"inStock":true}]}`,
			`{"ok":true,"order":{"orderCode":"R","status":"completed","productId":9,"quantity":1,"total":"1.50","currency":"USD","value":"example"}}`},
		{&ZentivoAdapter{}, "/balance", "/products", "/order",
			`{"balance":10}`,
			`{"success":true,"data":{"products":[{"product_id":9,"name":"test","price":"1.50","stock":3}]}}`,
			`{"success":true,"data":{"order":{"order_id":42,"status":"completed","total":1.50,"delivery":["example"]}}}`},
	}
	for _, tc := range cases {
		t.Run(tc.a.GetProviderKey(), func(t *testing.T) {
			a := tc.a
			isPix := a.GetProviderKey() == ProviderPixVerify
			called := 0
			c := &http.Client{Transport: resellerTestTransport(func(req *http.Request) (*http.Response, error) {
				called++
				if a.GetProviderKey() == ProviderZentivo {
					if req.Header.Get("Authorization") != "Bearer fixture" || req.Header.Get("X-API-Key") != "" {
						t.Error("missing bearer")
					}
				} else if req.Header.Get("X-API-Key") != "fixture" {
					t.Error("missing API header")
				}
				var response string
				switch req.URL.String() {
				case a.GetDefaultBaseURL() + tc.balancePath:
					response = tc.balance
				case a.GetDefaultBaseURL() + tc.catalogPath:
					response = tc.catalog
				case a.GetDefaultBaseURL() + tc.orderPath:
					if isPix {
						t.Fatal("purchase without conversion")
					}
					var body map[string]any
					if req.Method != "POST" || json.NewDecoder(req.Body).Decode(&body) != nil {
						t.Fatal("expected POST")
					}
					if a.GetProviderKey() == ProviderZentivo {
						if body["product_id"] != float64(9) || body["qty"] != float64(1) || body["client_order_id"] != "same" {
							t.Fatal("wrong Zentivo request")
						}
					} else if body["productId"] != float64(9) || body["quantity"] != float64(1) || req.Header.Get("X-Idempotency-Key") != "same" {
						t.Fatal("wrong Gemini request")
					}
					response = tc.order
				default:
					t.Fatal("unexpected URL")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
			})}
			cfg := ProviderConfig{APIKey: "fixture"}
			b, err := a.GetBalance(c, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if isPix {
				if b.BalanceUSD != 0 || b.Raw.(map[string]any)["api_usable_balance"] != float64(10) {
					t.Fatal("incorrect credit balance")
				}
			} else if b.BalanceUSD != 10 {
				t.Fatal("wrong balance")
			}
			items, err := a.GetCatalog(c, cfg)
			if err != nil || len(items) != 1 || items[0].ID != "9" || items[0].Stock != 3 || !items[0].InStock {
				t.Fatalf("catalog: %v", err)
			}
			if isPix {
				if items[0].PriceUSD != 0 || items[0].PriceCredits != 1.5 {
					t.Fatal("credits treated as USD")
				}
			} else if items[0].PriceUSD != 1.5 {
				t.Fatal("wrong price")
			}
			r := ProviderOrderRequest{ProductID: "9", Quantity: 1}
			if _, err = a.CreateOrder(c, cfg, r); err == nil || called != 2 {
				t.Fatal("order without stable ID")
			}
			r.IdempotencyKey = "same"
			order, err := a.CreateOrder(c, cfg, r)
			if isPix {
				if err == nil || called != 2 {
					t.Fatal("unexpected charge")
				}
			} else if err != nil || !order.Success || order.DeliveredPayload != "example" || order.TotalCostUSD != 1.5 || called != 3 {
				t.Fatalf("order: %v", err)
			}
		})
	}
}

func TestResellerRejectsIncompleteAndRedactsErrors(t *testing.T) {
	for _, status := range []int{200, 401, 503} {
		c := &http.Client{Transport: resellerTestTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{"ok":true,"order":{"status":"pending","value":"private"}}`))}, nil
		})}
		for _, a := range []FulfillmentAdapter{&GeminiProSubAdapter{}, &ZentivoAdapter{}} {
			_, err := a.CreateOrder(c, ProviderConfig{APIKey: "fixture"}, ProviderOrderRequest{ProductID: "9", Quantity: 1, IdempotencyKey: "same"})
			if err == nil || strings.Contains(err.Error(), "private") {
				t.Fatal("incomplete delivery or response disclosure")
			}
		}
	}
}
