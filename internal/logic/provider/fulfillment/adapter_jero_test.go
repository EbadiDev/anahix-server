package fulfillment

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestJeroEnvelope(t *testing.T) {
	a := &JeroAccountsAdapter{}
	cfg := ProviderConfig{APIKey: "fixture"}
	body := `{"success":true,"data":{"balance":5.25,"currency":"USD"}}`
	c := &http.Client{Transport: resellerTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Fatal("wrong header")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	if b, e := a.GetBalance(c, cfg); e != nil || b.BalanceUSD != 5.25 {
		t.Fatal(e)
	}
	body = `{"success":true,"data":{"products":[{"id":11,"title":"Demo","stock":null,"price":2.2,"currency":"USD"},{"id":12,"title":"Test","stock":3,"price":4}]}}`
	if ps, e := a.GetCatalog(c, cfg); e != nil || len(ps) != 2 || ps[0].Stock != 0 || ps[1].Stock != 3 {
		t.Fatal(e)
	}
	body = `{"success":false,"error":{"code":"unauthorized"}}`
	if _, e := a.GetCatalog(c, cfg); e == nil {
		t.Fatal("API failure accepted")
	}
	req := ProviderOrderRequest{NumericID: 11, IdempotencyKey: "example-order", Quantity: 1}
	body = `{"success":true,"data":{"order_id":"A","status":"processing"}}`
	if _, e := a.CreateOrder(c, cfg, req); e == nil {
		t.Fatal("pending order delivered")
	}
	body = `{"success":true,"data":{"order_id":"A","items":["sample"],"total":1}}`
	if o, e := a.CreateOrder(c, cfg, req); e != nil || o.DeliveredPayload != "sample" {
		t.Fatal(e)
	}
}
