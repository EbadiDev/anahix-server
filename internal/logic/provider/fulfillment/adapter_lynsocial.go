package fulfillment

import (
	"errors"
	"net/http"
	"strings"
)

type LynsocialAdapter struct{}

func (*LynsocialAdapter) GetProviderKey() string    { return ProviderLynsocial }
func (*LynsocialAdapter) GetProviderNameFA() string { return "Lynsocial Global" }
func (*LynsocialAdapter) GetDefaultBaseURL() string {
	def, _ := ProviderDefinition(ProviderLynsocial)
	return def.DefaultURL
}

func buyerUSD(currency string) bool { return currency == "USD" || currency == "USDT" }

func (a *LynsocialAdapter) GetBalance(c *http.Client, cfg ProviderConfig) (*ProviderBalanceDTO, error) {
	var res struct {
		Success  bool
		Currency string
		Balance  *float64
	}
	if err := resellerRequest(c, a, cfg, "/balance", nil, "", &res); err != nil {
		return nil, err
	}
	if !res.Success || res.Balance == nil {
		return nil, errResellerResponse
	}
	if !buyerUSD(res.Currency) {
		return nil, errors.New("کیف پول دلاری لازم است")
	}
	return &ProviderBalanceDTO{ProviderKey: a.GetProviderKey(), ProviderNameFA: a.GetProviderNameFA(), BalanceUSD: *res.Balance, Status: "active"}, nil
}

func (a *LynsocialAdapter) GetCatalog(c *http.Client, cfg ProviderConfig) ([]ProviderProductDTO, error) {
	var res struct {
		Success  bool
		Products []struct {
			ProductID, Name, Description, ProductType string
			Price                                     struct {
				Amount   float64
				Currency string
			}
			Availability         struct{ Available int64 }
			PurchaseRequirements struct {
				CustomerEmail, CustomerAccounts, SlotMonths bool
				QuantityFixed                               int
			}
		}
	}
	if err := resellerRequest(c, a, cfg, "/products", nil, "", &res); err != nil {
		return nil, err
	}
	if !res.Success || res.Products == nil {
		return nil, errResellerResponse
	}
	items := make([]ProviderProductDTO, 0, len(res.Products))
	for _, p := range res.Products {
		if p.ProductID == "" || p.Name == "" || p.Price.Amount < 0 {
			return nil, errResellerResponse
		}
		if !buyerUSD(p.Price.Currency) {
			return nil, errors.New("قیمت کاتالوگ دلاری نیست")
		}
		item := ProviderProductDTO{ID: p.ProductID, Name: p.Name, Description: p.Description, DeliveryKind: p.ProductType, ProviderKey: a.GetProviderKey(), ProviderNameFA: a.GetProviderNameFA(), Currency: p.Price.Currency, PriceUSD: p.Price.Amount, Stock: p.Availability.Available, InStock: p.Availability.Available > 0, DeliveredPayloadType: "account"}
		r := p.PurchaseRequirements
		if r.CustomerEmail || r.CustomerAccounts || r.SlotMonths || r.QuantityFixed > 0 {
			item.RequiredInput = "manual_operator"
		}
		items = append(items, item)
	}
	return items, nil
}

func (a *LynsocialAdapter) CreateOrder(c *http.Client, cfg ProviderConfig, r ProviderOrderRequest) (*ProviderOrderResultDTO, error) {
	if r.ProductID == "" || r.Quantity < 1 || len(r.IdempotencyKey) < 8 || len(r.IdempotencyKey) > 128 {
		return nil, errors.New("اطلاعات سفارش ناقص است")
	}
	items, err := a.GetCatalog(c, cfg)
	if err != nil {
		return nil, err
	}
	allowed := false
	for _, p := range items {
		if p.ID == r.ProductID && p.RequiredInput == "" && p.DeliveryKind == "account" && p.Stock >= int64(r.Quantity) && p.PriceUSD > 0 {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, errors.New("برای این محصول بررسی اپراتور لازم است")
	}
	body := map[string]any{"key": strings.TrimSpace(cfg.APIKey), "product_id": r.ProductID, "quantity": r.Quantity}
	var res struct {
		Success bool
		Order   struct{ OrderCode string }
		Payment struct {
			Amount   float64
			Currency string
		}
		Delivery struct {
			Accounts   []struct{ User, Password, VerifyEmail, ExpiryText, OtherInfo string }
			UsageGuide string
		}
	}
	if err := resellerRequest(c, a, cfg, "/purchase", body, r.IdempotencyKey, &res); err != nil {
		return nil, err
	}
	if !res.Success || res.Order.OrderCode == "" || !buyerUSD(res.Payment.Currency) || len(res.Delivery.Accounts) < r.Quantity {
		return nil, errors.New("پیش از تلاش دوباره وضعیت سفارش را در پنل تأمین‌کننده بررسی کنید")
	}
	var rows []string
	for _, acc := range res.Delivery.Accounts {
		if acc.User == "" || acc.Password == "" {
			return nil, errResellerResponse
		}
		rows = append(rows, strings.TrimSpace(strings.Join([]string{acc.User, acc.Password, acc.VerifyEmail, acc.ExpiryText, acc.OtherInfo}, "\n")))
	}
	return &ProviderOrderResultDTO{Success: true, ProviderKey: a.GetProviderKey(), OrderID: res.Order.OrderCode, PayloadType: "account", DeliveredPayload: strings.Join(rows, "\n\n"), Instructions: res.Delivery.UsageGuide, TotalCostUSD: res.Payment.Amount, UnitCostUSD: res.Payment.Amount / float64(r.Quantity)}, nil
}
