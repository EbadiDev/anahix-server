package fulfillment

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

type JeroAccountsAdapter struct{}

func (a *JeroAccountsAdapter) GetProviderKey() string {
	return ProviderJeroAccounts
}

func (a *JeroAccountsAdapter) GetProviderNameFA() string {
	return "Jero Accounts"
}

func (a *JeroAccountsAdapter) GetDefaultBaseURL() string {
	return "https://api.jeroaccounts.com/api/reseller"
}

func (a *JeroAccountsAdapter) GetBalance(client *http.Client, cfg ProviderConfig) (*ProviderBalanceDTO, error) {
	if cfg.APIKey == "" {
		return nil, errors.New("کلید API جرو اکانتس تنظیم نشده است")
	}
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = a.GetDefaultBaseURL()
	}

	req, err := http.NewRequest(http.MethodGet, baseURL+"?action=balance", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("خطا در اتصال به جرو اکانتس: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return nil, errors.New("کلید API جرو اکانتس نامعتبر است (401)")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, supplierStatusError(resp.StatusCode)
	}

	var data struct {
		Balance  *float64
		Currency string
	}
	if err := decodeJero(resp.Body, &data); err != nil {
		return nil, err
	}
	if data.Balance == nil || (data.Currency != "" && !buyerUSD(data.Currency)) {
		return nil, errResellerResponse
	}

	return &ProviderBalanceDTO{
		ProviderKey:    ProviderJeroAccounts,
		ProviderNameFA: a.GetProviderNameFA(),
		BalanceUSD:     *data.Balance,
		Status:         "active",
		Raw:            data,
	}, nil
}

func (a *JeroAccountsAdapter) GetCatalog(client *http.Client, cfg ProviderConfig) ([]ProviderProductDTO, error) {
	if cfg.APIKey == "" {
		return nil, errors.New("کلید API جرو اکانتس تنظیم نشده است")
	}
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = a.GetDefaultBaseURL()
	}

	req, err := http.NewRequest(http.MethodGet, baseURL+"?action=products", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("خطا در دریافت کاتالوگ جرو اکانتس: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, supplierStatusError(resp.StatusCode)
	}

	var data struct {
		Products []struct {
			ID                           int64
			Title, Description, Currency string
			Price                        *float64
			Stock                        *int64
		}
	}
	if err := decodeJero(resp.Body, &data); err != nil {
		return nil, err
	}
	if data.Products == nil {
		return nil, errResellerResponse
	}
	list := make([]ProviderProductDTO, 0, len(data.Products))
	for _, p := range data.Products {
		if p.ID <= 0 || p.Title == "" || p.Price == nil || *p.Price < 0 || (p.Currency != "" && !buyerUSD(p.Currency)) {
			return nil, errResellerResponse
		}
		var stockCount int64
		if p.Stock != nil && *p.Stock > 0 {
			stockCount = *p.Stock
		}
		requiredInput := "none"
		payloadType := "credentials_pair"
		titleLower := strings.ToLower(p.Title)

		if p.ID == 900001 || p.ID == 900003 || strings.Contains(titleLower, "elementor") || strings.Contains(titleLower, "rank math") {
			requiredInput = "wordpress_admin"
			payloadType = "direct_service"
		} else if p.ID == 900002 || strings.Contains(titleLower, "ui8") {
			requiredInput = "custom_links"
			payloadType = "files_or_downloads"
		} else if strings.Contains(titleLower, "key") || strings.Contains(titleLower, "license") {
			payloadType = "license_code"
		} else if strings.Contains(titleLower, "invite") || strings.Contains(titleLower, "link") {
			payloadType = "activation_link"
		}

		list = append(list, ProviderProductDTO{
			ID:        strconv.FormatInt(p.ID, 10),
			NumericID: p.ID,
			Name:      p.Title,
			PriceUSD:  *p.Price, Description: p.Description, Currency: "USD",
			Stock:                stockCount,
			InStock:              stockCount > 0,
			ProviderKey:          ProviderJeroAccounts,
			ProviderNameFA:       a.GetProviderNameFA(),
			RequiredInput:        requiredInput,
			DeliveredPayloadType: payloadType,
		})
	}

	return list, nil
}

func (a *JeroAccountsAdapter) CreateOrder(client *http.Client, cfg ProviderConfig, req ProviderOrderRequest) (*ProviderOrderResultDTO, error) {
	if cfg.APIKey == "" {
		return nil, errors.New("کلید API جرو اکانتس تنظیم نشده است")
	}
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = a.GetDefaultBaseURL()
	}

	prodID := req.NumericID
	if prodID <= 0 {
		if id, err := strconv.ParseInt(req.ProductID, 10, 64); err == nil {
			prodID = id
		}
	}

	qty := req.Quantity
	if qty <= 0 {
		qty = 1
	}

	externalID := req.IdempotencyKey
	if prodID <= 0 || qty > 100 || strings.TrimSpace(externalID) == "" {
		return nil, errors.New("شناسه یکتای سفارش لازم است")
	}

	payload := map[string]interface{}{
		"product_id":        prodID,
		"quantity":          qty,
		"external_order_id": externalID,
	}

	// WordPress Auto-Install product (Elementor Pro 900001, Rank Math 900003)
	if req.WordPressSite != "" {
		payload["site"] = req.WordPressSite
		payload["username"] = req.WordPressUser
		payload["password"] = req.WordPressPass
	}

	// UI8 Download product (900002)
	if len(req.CustomLinks) > 0 {
		payload["links"] = req.CustomLinks
		payload["quantity"] = len(req.CustomLinks)
	}

	rawPayload, _ := json.Marshal(payload)
	httpReq, err := http.NewRequest(http.MethodPost, baseURL+"?action=order", bytes.NewReader(rawPayload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+cfg.APIKey)

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("خطا در ایجاد سفارش جرو اکانتس: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}

	if resp.StatusCode == http.StatusUnauthorized {
		return nil, errors.New("کلید API جرو اکانتس نامعتبر است (401)")
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return nil, supplierStatusError(resp.StatusCode)
	}

	var data struct {
		Success *bool       `json:"success,omitempty"`
		OrderID interface{} `json:"order_id"`
		Items   []string    `json:"items"`
		Total   float64     `json:"total"`
		Balance float64     `json:"balance"`
		Status  string      `json:"status,omitempty"`
		Error   *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error,omitempty"`
	}
	if err := decodeJero(bytes.NewReader(body), &data); err != nil {
		return nil, err
	}
	if data.Error != nil || data.OrderID == nil || (data.Status != "" && data.Status != "completed") {
		return nil, errors.New("تحویل جرو تأیید نشده است. وضعیت سفارش را با شناسه مرجع بررسی کنید")
	}
	delivered := ""
	payloadType := "license_code"
	if len(data.Items) >= qty {
		delivered = strings.Join(data.Items, "\n")
		if strings.HasPrefix(delivered, "http") {
			payloadType = "activation_link"
		} else if strings.Contains(delivered, ":") {
			payloadType = "credentials_pair"
		}
	} else if req.WordPressSite != "" && data.Status == "completed" {
		delivered = fmt.Sprintf("نصب و لایسنس خودکار روی سایت %s با موفقیت انجام شد", req.WordPressSite)
		payloadType = "direct_service"
	}

	if strings.TrimSpace(delivered) == "" {
		return nil, errResellerResponse
	}
	return &ProviderOrderResultDTO{
		Success:          true,
		ProviderKey:      ProviderJeroAccounts,
		OrderID:          fmt.Sprintf("%v", data.OrderID),
		Codes:            data.Items,
		DeliveredPayload: delivered,
		PayloadType:      payloadType,
		TotalCostUSD:     data.Total,
		RawJSON:          string(body),
	}, nil
}

// Accept the current success/data envelope and older direct responses.
func decodeJero(r io.Reader, out any) error {
	raw, err := io.ReadAll(io.LimitReader(r, (4<<20)+1))
	if err != nil || len(raw) > 4<<20 {
		return errResellerResponse
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return errResellerResponse
	}
	if raw[0] == '{' {
		var env struct {
			Success *bool
			Data    json.RawMessage
		}
		if json.Unmarshal(raw, &env) != nil {
			return errResellerResponse
		}
		if env.Success != nil && !*env.Success {
			return errors.New("درخواست جرو رد شد. اعتبار کلید و مجوز فروشندگی را بررسی کنید")
		}
		if len(env.Data) > 0 {
			raw = env.Data
		}
	}
	if len(raw) > 0 && raw[0] == '[' {
		raw = append(append([]byte(`{"products":`), raw...), '}')
	}
	if json.Unmarshal(raw, out) != nil {
		return errResellerResponse
	}
	return nil
}
