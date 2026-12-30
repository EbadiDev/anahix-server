package fulfillment

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// https://api.renqis.online/api/reseller/docs
type GeminiProSubAdapter struct{}

func (*GeminiProSubAdapter) GetProviderKey() string    { return ProviderGeminiProSub }
func (*GeminiProSubAdapter) GetProviderNameFA() string { return "جمینای پرو ساب" }
func (*GeminiProSubAdapter) GetDefaultBaseURL() string {
	return "https://api.renqis.online/api/reseller/v1"
}

func (a *GeminiProSubAdapter) GetBalance(c *http.Client, cfg ProviderConfig) (*ProviderBalanceDTO, error) {
	var res struct {
		OK       bool
		Balance  json.Number
		Currency string
	}
	if err := resellerRequest(c, a, cfg, "/account/balance", nil, "", &res); err != nil {
		return nil, err
	}
	if !res.OK || res.Currency != "USD" {
		return nil, errResellerResponse
	}
	return resellerBalance(a, res.Balance)
}

func (a *GeminiProSubAdapter) GetCatalog(c *http.Client, cfg ProviderConfig) ([]ProviderProductDTO, error) {
	var res struct {
		OK       bool
		Products []struct {
			ProductID                   int64
			Name, Description, Currency string
			Price                       json.Number
			Stock                       int64
			InStock                     bool
		}
	}
	if err := resellerRequest(c, a, cfg, "/products", nil, "", &res); err != nil {
		return nil, err
	}
	if !res.OK || res.Products == nil {
		return nil, errResellerResponse
	}
	products := make([]ProviderProductDTO, 0, len(res.Products))
	for _, item := range res.Products {
		if item.Currency != "USD" {
			return nil, errResellerResponse
		}
		p, err := resellerProduct(a, item.ProductID, item.Name, item.Description, item.Price, item.Stock, item.Currency)
		if err != nil {
			return nil, err
		}
		p.InStock = p.InStock && item.InStock
		products = append(products, p)
	}
	return products, nil
}

func (a *GeminiProSubAdapter) CreateOrder(c *http.Client, cfg ProviderConfig, r ProviderOrderRequest) (*ProviderOrderResultDTO, error) {
	id, err := resellerID(r)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(r.IdempotencyKey) == "" {
		return nil, errors.New("شناسه یکتای سفارش الزامی است")
	}
	var res struct {
		OK    bool
		Order struct {
			OrderCode, Status, Value, Currency string
			ProductID                          int64
			Quantity                           int
			Total                              json.Number
		}
	}
	body := map[string]any{"productId": id, "quantity": r.Quantity}
	if err := resellerRequest(c, a, cfg, "/orders", body, r.IdempotencyKey, &res); err != nil {
		return nil, err
	}
	o := res.Order
	if !res.OK || o.Status != "completed" || o.ProductID != id || o.Quantity != r.Quantity || o.Currency != "USD" {
		return nil, errResellerResponse
	}
	return resellerDelivery(a, o.OrderCode, o.Quantity, o.Total, []string{o.Value})
}
