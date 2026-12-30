package fulfillment

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

type ZentivoAdapter struct{}

func (*ZentivoAdapter) GetProviderKey() string    { return ProviderZentivo }
func (*ZentivoAdapter) GetProviderNameFA() string { return "زنتیوو" }
func (*ZentivoAdapter) GetDefaultBaseURL() string {
	return "https://www.zentivoai.store/api/public/reseller/v1"
}

// The supplied reseller guide specifies request fields only. Accept direct
// results and data envelopes, rejecting errors and incomplete deliveries.
type zentivoData struct {
	Balance  json.Number
	Currency string
	Products []struct {
		ID                          int64
		ProductID                   int64 `json:"product_id"`
		Name, Description, Currency string
		Price                       json.Number
		Stock                       int64
	}
	Order *zentivoOrder
	zentivoOrder
}
type zentivoOrder struct {
	ID        json.RawMessage `json:"order_id"`
	ClientID  string          `json:"client_order_id"`
	ProductID int64           `json:"product_id"`
	Qty       int
	Status    string
	Total     json.Number
	Delivery  []string
	Items     []string
	Value     string
}

func (a *ZentivoAdapter) request(c *http.Client, cfg ProviderConfig, path string, body any) (*zentivoData, error) {
	var res struct {
		OK, Success *bool
		Data        *zentivoData
		zentivoData
	}
	if err := resellerRequest(c, a, cfg, path, body, "", &res); err != nil {
		return nil, err
	}
	if (res.OK != nil && !*res.OK) || (res.Success != nil && !*res.Success) {
		return nil, errResellerResponse
	}
	d := res.Data
	if d == nil {
		d = &res.zentivoData
	}
	if d.Currency != "" && d.Currency != "USD" {
		return nil, errResellerResponse
	}
	return d, nil
}
func (a *ZentivoAdapter) GetBalance(c *http.Client, cfg ProviderConfig) (*ProviderBalanceDTO, error) {
	d, err := a.request(c, cfg, "/balance", nil)
	if err != nil {
		return nil, err
	}
	return resellerBalance(a, d.Balance)
}
func (a *ZentivoAdapter) GetCatalog(c *http.Client, cfg ProviderConfig) ([]ProviderProductDTO, error) {
	d, err := a.request(c, cfg, "/products", nil)
	if err != nil {
		return nil, err
	}
	if d.Products == nil {
		return nil, errResellerResponse
	}
	products := make([]ProviderProductDTO, 0, len(d.Products))
	for _, item := range d.Products {
		if item.Currency != "" && item.Currency != "USD" {
			return nil, errResellerResponse
		}
		if item.ProductID == 0 {
			item.ProductID = item.ID
		}
		p, err := resellerProduct(a, item.ProductID, item.Name, item.Description, item.Price, item.Stock, "USD")
		if err != nil {
			return nil, err
		}
		products = append(products, p)
	}
	return products, nil
}

func (a *ZentivoAdapter) CreateOrder(c *http.Client, cfg ProviderConfig, r ProviderOrderRequest) (*ProviderOrderResultDTO, error) {
	id, err := resellerID(r)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(r.IdempotencyKey) == "" {
		return nil, errors.New("شناسه یکتای سفارش الزامی است")
	}
	body := map[string]any{"product_id": id, "qty": r.Quantity, "client_order_id": r.IdempotencyKey}
	d, err := a.request(c, cfg, "/order", body)
	if err != nil {
		return nil, err
	}
	order := d.Order
	if order == nil {
		order = &d.zentivoOrder
	}
	if (order.ProductID != 0 && order.ProductID != id) || (order.Qty != 0 && order.Qty != r.Quantity) || (order.ClientID != "" && order.ClientID != r.IdempotencyKey) {
		return nil, errResellerResponse
	}
	switch strings.ToLower(order.Status) {
	case "completed", "success", "delivered", "fulfilled":
	default:
		return nil, errResellerResponse
	}
	var orderID string
	if json.Unmarshal(order.ID, &orderID) != nil {
		var n int64
		if json.Unmarshal(order.ID, &n) != nil || n <= 0 {
			return nil, errResellerResponse
		}
		orderID = string(order.ID)
	}
	values := order.Delivery
	if len(values) == 0 {
		values = order.Items
	}
	if len(values) == 0 && order.Value != "" {
		values = []string{order.Value}
	}
	if len(values) != r.Quantity {
		return nil, errResellerResponse
	}
	return resellerDelivery(a, orderID, r.Quantity, order.Total, values)
}
