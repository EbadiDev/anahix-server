package fulfillment

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// The current reseller endpoint supports TLS.
type GeminiAiSubAdapter struct{}

func (*GeminiAiSubAdapter) GetProviderKey() string    { return ProviderGeminiAiSub }
func (*GeminiAiSubAdapter) GetProviderNameFA() string { return "جمینای ای‌آی ساب" }
func (*GeminiAiSubAdapter) GetDefaultBaseURL() string { return "https://api-geminiai-shop.cv/api/v1" }

type subData struct {
	Success, OK        *bool
	Error              json.RawMessage
	Data, Quote, Order *subData
	Currency           string
	Available          json.Number
	AvailableBalance   json.Number `json:"available_balance"`
	Total              *int
	Offset             int
	Products           []struct {
		ID                          json.Number
		ProductID                   json.Number `json:"product_id"`
		Name, Description, Currency string
		Price                       json.Number
		UnitPrice                   json.Number `json:"unit_price"`
		Stock                       int64
	}
	ProductID    json.Number     `json:"product_id"`
	UnitPrice    json.Number     `json:"unit_price"`
	PriceVersion string          `json:"price_version"`
	OrderID      json.RawMessage `json:"order_id"`
	Reference    string          `json:"client_order_reference"`
	Quantity     int
	Status       string
	Delivery     json.RawMessage
}

func subCurrency(currency string) bool {
	return currency == "" || currency == "USD" || currency == "USDT"
}

func (d *subData) valid() bool {
	return (d.Success == nil || *d.Success) && (d.OK == nil || *d.OK) && (len(d.Error) == 0 || string(d.Error) == "null") && subCurrency(d.Currency)
}

func (a *GeminiAiSubAdapter) request(c *http.Client, cfg ProviderConfig, path string, body any) (*subData, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || !strings.HasSuffix(u.Path, "/api/v1") {
		return nil, errors.New("نشانی معتبر HTTPS با پسوند /api/v1 برای جمینای ای‌آی ساب الزامی است")
	}
	var response subData
	if err := resellerRequest(c, a, cfg, path, body, "", &response); err != nil {
		return nil, err
	}
	if !response.valid() {
		return nil, errResellerResponse
	}
	d := &response
	if d.Data != nil {
		d = d.Data
	}
	if !d.valid() {
		return nil, errResellerResponse
	}
	return d, nil
}

func (a *GeminiAiSubAdapter) GetBalance(c *http.Client, cfg ProviderConfig) (*ProviderBalanceDTO, error) {
	d, err := a.request(c, cfg, "/balance", nil)
	if err != nil {
		return nil, err
	}
	if d.AvailableBalance != "" {
		d.Available = d.AvailableBalance
	}
	return resellerBalance(a, d.Available)
}

func (a *GeminiAiSubAdapter) GetCatalog(c *http.Client, cfg ProviderConfig) ([]ProviderProductDTO, error) {
	d, err := a.request(c, cfg, "/products?limit=50", nil)
	if err != nil {
		return nil, err
	}
	if d.Products == nil {
		return nil, errResellerResponse
	}
	if d.Total != nil {
		total := *d.Total
		if total < len(d.Products) || total > 10000 || d.Offset != 0 {
			return nil, errResellerResponse
		}
		for len(d.Products) < total {
			offset := len(d.Products)
			next, err := a.request(c, cfg, "/products?limit=50&offset="+strconv.Itoa(offset), nil)
			if err != nil {
				return nil, err
			}
			if next.Offset != offset || len(next.Products) == 0 || offset+len(next.Products) > total {
				return nil, errResellerResponse
			}
			d.Products = append(d.Products, next.Products...)
		}
	}
	seen := map[int64]bool{}
	products := make([]ProviderProductDTO, 0, len(d.Products))
	for _, item := range d.Products {
		if !subCurrency(item.Currency) {
			return nil, errResellerResponse
		}
		if item.ProductID == "" {
			item.ProductID = item.ID
		}
		id, err := item.ProductID.Int64()
		if err != nil {
			return nil, errResellerResponse
		}
		if seen[id] {
			return nil, errResellerResponse
		}
		seen[id] = true
		if item.UnitPrice == "" {
			item.UnitPrice = item.Price
		}
		p, err := resellerProduct(a, id, item.Name, item.Description, item.UnitPrice, item.Stock, "USD")
		if err != nil {
			return nil, err
		}
		products = append(products, p)
	}
	return products, nil
}

func (a *GeminiAiSubAdapter) CreateOrder(c *http.Client, cfg ProviderConfig, r ProviderOrderRequest) (*ProviderOrderResultDTO, error) {
	n, err := resellerID(r)
	if err != nil {
		return nil, err
	}
	ref := strings.TrimSpace(r.IdempotencyKey)
	if ref == "" {
		return nil, errors.New("شناسه یکتای سفارش الزامی است")
	}
	id := strconv.FormatInt(n, 10)
	body := map[string]any{"product_id": id, "quantity": r.Quantity}
	q, err := a.request(c, cfg, "/quotes", body)
	if err != nil {
		return nil, err
	}
	if q.Quote != nil {
		q = q.Quote
	}
	unit, err := resellerAmount(q.UnitPrice)
	if err != nil || unit <= 0 || strings.TrimSpace(q.PriceVersion) == "" || (q.ProductID != "" && q.ProductID.String() != id) || !q.valid() || (q.Quantity != 0 && q.Quantity != r.Quantity) {
		return nil, errResellerResponse
	}
	// Send the exact decimal string and version from this quote.
	body["expected_unit_price"] = q.UnitPrice.String()
	body["price_version"] = q.PriceVersion
	body["client_order_reference"] = ref
	o, err := a.request(c, cfg, "/orders", body)
	if err != nil {
		return nil, err
	}
	if o.Order != nil {
		o = o.Order
	}
	if (o.Reference != "" && o.Reference != ref) || (o.ProductID != "" && o.ProductID.String() != id) || (o.Quantity != 0 && o.Quantity != r.Quantity) || !o.valid() {
		return nil, errResellerResponse
	}
	switch strings.ToLower(o.Status) {
	case "completed", "delivered", "fulfilled":
	default:
		return nil, errors.New("تحویل سفارش تأیید نشده است. وضعیت را با شناسه مرجع بررسی کنید")
	}
	var orderID string
	if json.Unmarshal(o.OrderID, &orderID) != nil {
		var numericID int64
		if json.Unmarshal(o.OrderID, &numericID) != nil || numericID <= 0 {
			return nil, errResellerResponse
		}
		orderID = string(o.OrderID)
	}
	var values []string
	if json.Unmarshal(o.Delivery, &values) != nil {
		var value string
		if json.Unmarshal(o.Delivery, &value) != nil {
			return nil, errResellerResponse
		}
		values = []string{value}
	}
	if len(values) != r.Quantity {
		return nil, errResellerResponse
	}
	total := json.Number(strconv.FormatFloat(unit*float64(r.Quantity), 'f', -1, 64))
	return resellerDelivery(a, orderID, r.Quantity, total, values)
}
