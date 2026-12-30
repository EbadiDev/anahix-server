package fulfillment

import (
	"encoding/json"
	"errors"
	"net/http"
)

// PixVerifyAdapter covers the synchronous shop API only.
// https://pixverify.shop/apidocs
type PixVerifyAdapter struct{}

func (*PixVerifyAdapter) GetProviderKey() string    { return ProviderPixVerify }
func (*PixVerifyAdapter) GetProviderNameFA() string { return "پیکس‌وریفای" }
func (*PixVerifyAdapter) GetDefaultBaseURL() string { return "https://pixverify.shop/api/v1" }

func (a *PixVerifyAdapter) GetBalance(c *http.Client, cfg ProviderConfig) (*ProviderBalanceDTO, error) {
	var res struct {
		Success bool
		Profile struct {
			Usable json.Number `json:"api_usable_balance"`
			TopUp  json.Number `json:"topup_credit_balance"`
		}
	}
	if err := resellerRequest(c, a, cfg, "/profile", nil, "", &res); err != nil {
		return nil, err
	}
	if !res.Success {
		return nil, errResellerResponse
	}
	if res.Profile.Usable == "" {
		res.Profile.Usable = res.Profile.TopUp
	}
	credits, err := resellerAmount(res.Profile.Usable)
	if err != nil {
		return nil, err
	}
	return &ProviderBalanceDTO{
		ProviderKey: a.GetProviderKey(), ProviderNameFA: a.GetProviderNameFA(),
		Status: "active", RateLimitPerMin: 60,
		Raw: map[string]any{"api_usable_balance": credits, "currency": "CREDITS"},
	}, nil
}

func (a *PixVerifyAdapter) GetCatalog(c *http.Client, cfg ProviderConfig) ([]ProviderProductDTO, error) {
	var res struct {
		Success    bool
		Categories []struct {
			ID                       int64
			Name, Description, Emoji string
			Price                    json.Number `json:"price_per_unit"`
			Discounted               json.Number `json:"discounted_price"`
			Stock                    struct{ Available int64 }
		}
	}
	if err := resellerRequest(c, a, cfg, "/shop/categories", nil, "", &res); err != nil {
		return nil, err
	}
	if !res.Success || res.Categories == nil {
		return nil, errResellerResponse
	}
	products := make([]ProviderProductDTO, 0, len(res.Categories))
	for _, item := range res.Categories {
		price := item.Discounted
		if price == "" {
			price = item.Price
		}
		p, err := resellerProduct(a, item.ID, item.Name, item.Description, price, item.Stock.Available, "CREDITS")
		if err != nil {
			return nil, err
		}
		p.Emoji = item.Emoji
		p.DeliveredPayloadType = "credentials_pair"
		products = append(products, p)
	}
	return products, nil
}

func (a *PixVerifyAdapter) CreateOrder(c *http.Client, cfg ProviderConfig, r ProviderOrderRequest) (*ProviderOrderResultDTO, error) {
	// The provider charges credits. Never assume a 1:1 USD rate.
	return nil, errors.New("تا تعیین نرخ تبدیل اعتبار پیکس‌وریفای، خرید خودکار غیرفعال است")
}
