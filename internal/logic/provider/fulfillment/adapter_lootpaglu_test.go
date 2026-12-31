package fulfillment

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestPagluCatalogAndDelivery(t *testing.T) {
	a := &LootPagluAdapter{}
	cfg := ProviderConfig{APIKey: "fixture"}
	body := `{"status":"success","services":[{"service_id":"A","name":"Service","available_stock":3,"prices":{"upiPrice":50,"cryptoPrice":0.5}},{"service_id":"B","prices":{"upiPrice":110}}]}`
	c := &http.Client{Transport: resellerTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("X-API-Key") != "fixture" {
			t.Fatal("wrong header")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	if ps, e := a.GetCatalog(c, cfg); e != nil || len(ps) != 1 || ps[0].PriceUSD != 0.5 {
		t.Fatal(e)
	}
	req := ProviderOrderRequest{ProductID: "A", Quantity: 2}
	body = `{"status":"success","success":true,"order_id":"example","currency":"crypto","total_cost":1,"products":["one","two"]}`
	if o, e := a.CreateOrder(c, cfg, req); e != nil || o.DeliveredPayload != "one\ntwo" {
		t.Fatal(e)
	}
	body = `{"status":"error","error":"failed"}`
	if _, e := a.CreateOrder(c, cfg, req); e == nil {
		t.Fatal("false delivery")
	}
}
