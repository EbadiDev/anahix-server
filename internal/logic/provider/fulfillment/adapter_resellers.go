package fulfillment

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

var errResellerResponse = errors.New("پاسخ تأمین‌کننده معتبر نیست")

// Never follow a reseller redirect with credentials, or surface response bodies
// in operator errors. A purchase is sent exactly once.
func resellerRequest(client *http.Client, a FulfillmentAdapter, cfg ProviderConfig, path string, body any, key string, out any) error {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = a.GetDefaultBaseURL()
	}
	root, err := url.Parse(base)
	if err != nil || root.Scheme != "https" || root.Host == "" || root.User != nil || root.RawQuery != "" || root.Fragment != "" || strings.TrimSpace(cfg.APIKey) == "" {
		return errors.New("نشانی یا کلید تأمین‌کننده تنظیم نشده است")
	}
	method := http.MethodGet
	var buf bytes.Buffer
	if body != nil {
		method = http.MethodPost
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return err
		}
	}
	request, err := http.NewRequest(method, base+path, &buf)
	if err != nil {
		return errors.New("نشانی تأمین‌کننده نامعتبر است")
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if a.GetProviderKey() == ProviderLynsocial {
		request.Header.Set("X-Buyer-Key", strings.TrimSpace(cfg.APIKey))
	} else if a.GetProviderKey() == ProviderNexora {
		request.Header.Set("Authorization", strings.TrimSpace(cfg.APIKey))
	} else if a.GetProviderKey() == ProviderZentivo || a.GetProviderKey() == ProviderGeminiAiSub {
		request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(cfg.APIKey))
	} else {
		request.Header.Set("X-API-Key", strings.TrimSpace(cfg.APIKey))
	}
	if key != "" {
		if a.GetProviderKey() == ProviderLynsocial {
			request.Header.Set("Idempotency-Key", key)
		} else {
			request.Header.Set("X-Idempotency-Key", key)
		}
	}
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := c.Do(request)
	if err != nil {
		return errors.New("ارتباط با تأمین‌کننده برقرار نشد")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return supplierStatusError(response.StatusCode)
	}
	const limit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || len(data) > limit || json.Unmarshal(data, out) != nil {
		return errResellerResponse
	}
	return nil
}

func resellerID(r ProviderOrderRequest) (int64, error) {
	id := r.NumericID
	if r.ProductID != "" {
		parsed, err := strconv.ParseInt(strings.TrimSpace(r.ProductID), 10, 64)
		if err != nil || (id > 0 && id != parsed) {
			return 0, errors.New("شناسه محصول نامعتبر است")
		}
		id = parsed
	}
	if id <= 0 || r.Quantity <= 0 {
		return 0, errors.New("شناسه یا تعداد محصول نامعتبر است")
	}
	return id, nil
}

func resellerAmount(amount json.Number) (float64, error) {
	n, err := amount.Float64()
	if err != nil || math.IsInf(n, 0) || math.IsNaN(n) || n < 0 {
		return 0, errResellerResponse
	}
	return n, nil
}

func resellerBalance(a FulfillmentAdapter, amount json.Number) (*ProviderBalanceDTO, error) {
	n, err := resellerAmount(amount)
	if err != nil {
		return nil, err
	}
	return &ProviderBalanceDTO{ProviderKey: a.GetProviderKey(), ProviderNameFA: a.GetProviderNameFA(), BalanceUSD: n, Status: "active"}, nil
}

func resellerProduct(a FulfillmentAdapter, id int64, name, description string, price json.Number, stock int64, currency string) (ProviderProductDTO, error) {
	amount, err := resellerAmount(price)
	if err != nil || amount == 0 || id <= 0 || strings.TrimSpace(name) == "" || stock < 0 {
		return ProviderProductDTO{}, errResellerResponse
	}
	product := ProviderProductDTO{
		ProviderKey: a.GetProviderKey(), ProviderNameFA: a.GetProviderNameFA(),
		ID: strconv.FormatInt(id, 10), NumericID: id, Name: name, Description: description,
		Stock: stock, InStock: stock > 0, Currency: currency,
		RequiredInput: "none", DeliveredPayloadType: "license_code",
	}
	switch currency {
	case "USD":
		product.PriceUSD = amount
	case "CREDITS":
		product.PriceCredits = amount
	default:
		return ProviderProductDTO{}, errResellerResponse
	}
	return product, nil
}

func resellerDelivery(a FulfillmentAdapter, id string, qty int, total json.Number, values []string) (*ProviderOrderResultDTO, error) {
	if strings.TrimSpace(id) == "" || len(values) == 0 || qty < 1 {
		return nil, errResellerResponse
	}
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return nil, errResellerResponse
		}
	}
	amount, err := resellerAmount(total)
	if err != nil {
		return nil, err
	}
	result := &ProviderOrderResultDTO{Success: true, ProviderKey: a.GetProviderKey(), OrderID: id, DeliveredPayload: strings.Join(values, "\n"), PayloadType: "license_code", TotalCostUSD: amount, UnitCostUSD: amount / float64(qty)}
	if strings.HasPrefix(values[0], "https://") {
		result.PayloadType = "activation_link"
		result.Links = values
	} else {
		result.Codes = values
	}
	return result, nil
}

func supplierStatusError(status int) error {
	switch status {
	case http.StatusUnauthorized:
		return errors.New("کلید API رد شد (401). کلید کامل و فعال همین ربات را ذخیره کنید")
	case http.StatusForbidden:
		return errors.New("دسترسی فروشندگی یا مجوز این درخواست تأیید نشده است (403)")
	case http.StatusNotFound:
		return errors.New("مسیر سرویس یافت نشد (404). نشانی پایه را بررسی کنید")
	case http.StatusTooManyRequests:
		return errors.New("درخواست بیش از حد مجاز است (429). کمی بعد تلاش کنید")
	default:
		return fmt.Errorf("خطای تأمین‌کننده (HTTP %d)", status)
	}
}
