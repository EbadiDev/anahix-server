package fulfillment

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// The reseller supplies the complete Authorization value after approval.
// Do not guess a prefix or submit paid orders without the purchase contract.
type NexoraAdapter struct{}

func (*NexoraAdapter) GetProviderKey() string    { return ProviderNexora }
func (*NexoraAdapter) GetProviderNameFA() string { return "Nexora Digital" }
func (*NexoraAdapter) GetDefaultBaseURL() string {
	def, _ := ProviderDefinition(ProviderNexora)
	return def.DefaultURL
}

type nexoraReply struct {
	Balance  json.Number
	Currency string
	Products []struct {
		SKU, Name, Description, Currency string
		Stock                            int64
		Price                            json.Number
	}
}

func (a *NexoraAdapter) read(c *http.Client, cfg ProviderConfig, path string) (nexoraReply, error) {
	var res nexoraReply
	if strings.TrimSpace(cfg.APIKey) == "" {
		return res, errors.New("پس از فعال‌سازی فروشندگی، مقدار کامل Authorization را وارد کنید")
	}
	err := resellerRequest(c, a, cfg, path, nil, "", &res)
	return res, err
}
func (a *NexoraAdapter) GetBalance(c *http.Client, cfg ProviderConfig) (*ProviderBalanceDTO, error) {
	res, err := a.read(c, cfg, "/balance")
	if err != nil {
		return nil, err
	}
	if !buyerUSD(res.Currency) {
		return nil, errResellerResponse
	}
	return resellerBalance(a, res.Balance)
}
func (a *NexoraAdapter) GetCatalog(c *http.Client, cfg ProviderConfig) ([]ProviderProductDTO, error) {
	res, err := a.read(c, cfg, "/products")
	if err != nil {
		return nil, err
	}
	if res.Products == nil {
		return nil, errResellerResponse
	}
	out := make([]ProviderProductDTO, 0, len(res.Products))
	for _, p := range res.Products {
		currency := p.Currency
		if currency == "" {
			currency = res.Currency
		}
		price, err := resellerAmount(p.Price)
		if err != nil || price <= 0 || p.SKU == "" || p.Name == "" || !buyerUSD(currency) {
			return nil, errResellerResponse
		}
		out = append(out, ProviderProductDTO{ID: p.SKU, Name: p.Name, Description: p.Description, Stock: p.Stock, InStock: p.Stock > 0, PriceUSD: price, Currency: currency, ProviderKey: a.GetProviderKey(), ProviderNameFA: a.GetProviderNameFA(), RequiredInput: "manual_operator"})
	}
	return out, nil
}
func (*NexoraAdapter) CreateOrder(*http.Client, ProviderConfig, ProviderOrderRequest) (*ProviderOrderResultDTO, error) {
	return nil, errors.New("خرید خودکار تا تأیید قرارداد سفارش Nexora غیرفعال است")
}
