package fulfillment

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const aisuBSDefaultBaseURL = "https://aisubs.id/api/botshop/v1"

// AISUBSAdapter implements the AISUBS Reseller API (aisubs.id/api/botshop/v1).
// Config lives in the database (bot_providers system settings): API key is
// encrypted at rest by the SystemSetting hook.
type AISUBSAdapter struct{}

func (a *AISUBSAdapter) GetProviderKey() string    { return ProviderAISUBS }
func (a *AISUBSAdapter) GetProviderNameFA() string { return "AISUBS Reseller" }
func (a *AISUBSAdapter) GetDefaultBaseURL() string { return aisuBSDefaultBaseURL }

type aisubsPrice struct {
	IDR float64 `json:"IDR"`
	USD float64 `json:"USD"`
}

type aisubsTier struct {
	Min   int         `json:"min"`
	Price aisubsPrice `json:"price"`
}

type aisubsProduct struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Delivery  string       `json:"delivery"`
	Warranty  string       `json:"warranty"`
	Stock     int64        `json:"stock"`
	ShopStock int64        `json:"shop_stock"`
	CanBuy    aisubsPrice  `json:"can_buy"`
	Price     aisubsPrice  `json:"price"`
	ShopPrice aisubsPrice  `json:"shop_price"`
	Tiers     []aisubsTier `json:"tiers"`
}

type aisubsItem struct {
	Type      string `json:"type"`
	Email     string `json:"email,omitempty"`
	Password  string `json:"password,omitempty"`
	TwoFactor string `json:"two_factor,omitempty"`
	MailEmail string `json:"mail_email,omitempty"`
	MailURL   string `json:"mail_url,omitempty"`
	Link      string `json:"link,omitempty"`
	Code      string `json:"code,omitempty"`
	URL       string `json:"url,omitempty"`
	OTPPage   string `json:"otp_page,omitempty"`
}

type aisubsAPIError struct {
	Code      string  `json:"code"`
	Message   string  `json:"message"`
	Needed    float64 `json:"needed,omitempty"`
	Balance   float64 `json:"balance,omitempty"`
	Available int64   `json:"available,omitempty"`
}

type aisubsOrder struct {
	Code          string       `json:"code"`
	ClientOrderID string       `json:"client_order_id"`
	Product       string       `json:"product"`
	ProductName   string       `json:"product_name"`
	Quantity      int          `json:"quantity"`
	Currency      string       `json:"currency"`
	UnitPrice     float64      `json:"unit_price"`
	Total         float64      `json:"total"`
	Status        string       `json:"status"`
	CreatedAt     string       `json:"created_at"`
	Items         []aisubsItem `json:"items"`
}

type aisubsEnvelope struct {
	OK         bool                   `json:"ok"`
	Replayed   bool                   `json:"replayed"`
	Error      *aisubsAPIError        `json:"error"`
	Products   []aisubsProduct        `json:"products"`
	Balance    aisubsPrice            `json:"balance"`
	DailyLimit *aisubsPrice           `json:"daily_limit"`
	SpentToday *aisubsPrice           `json:"spent_today"`
	Tools      map[string]aisubsPrice `json:"tools"`
	Order      *aisubsOrder           `json:"order"`
	Orders     []aisubsOrder          `json:"orders"`
}

func aisuBSBaseURL(cfg ProviderConfig) string {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" || base == "https://aisubs.id/api/v1" {
		base = aisuBSDefaultBaseURL
	}
	return base
}

func aisuBSCurrency(cfg ProviderConfig) string {
	cur := strings.ToUpper(strings.TrimSpace(cfg.Currency))
	if cur != "IDR" && cur != "USD" {
		cur = strings.ToUpper(strings.TrimSpace(os.Getenv("AISUBS_CURRENCY")))
	}
	if cur != "IDR" && cur != "USD" {
		cur = "USD"
	}
	return cur
}

func aisuBSIDRPerUSD() float64 {
	if raw := strings.TrimSpace(os.Getenv("AISUBS_IDR_PER_USD")); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v > 0 {
			return v
		}
	}
	return 17850
}

func aisuBSPriceUSD(price aisubsPrice, preferredCurrency string) (float64, string) {
	rate := aisuBSIDRPerUSD()
	if preferredCurrency == "IDR" && price.IDR > 0 {
		return price.IDR / rate, "IDR"
	}
	if price.USD > 0 {
		return price.USD, "USD"
	}
	if price.IDR > 0 {
		return price.IDR / rate, "IDR"
	}
	return 0, preferredCurrency
}

func aisuBSFormatError(apiErr *aisubsAPIError, status int) error {
	if apiErr == nil {
		if status == http.StatusTooManyRequests {
			return errors.New("محدودیت نرخ درخواست AISUBS (429)؛ کمی بعد تلاش کنید")
		}
		return fmt.Errorf("خطای درگاه تأمین‌کننده AISUBS (HTTP %d)", status)
	}
	switch strings.ToUpper(apiErr.Code) {
	case "INVALID_API_KEY", "RESELLER_DISABLED":
		return fmt.Errorf("کلید AISUBS نامعتبر یا غیرفعال است (%s)", apiErr.Code)
	case "RATE_LIMITED":
		return errors.New("محدودیت نرخ درخواست AISUBS (RATE_LIMITED)؛ کمی بعد تلاش کنید")
	case "INSUFFICIENT_BALANCE":
		return fmt.Errorf("موجودی حساب AISUBS کافی نیست (نیاز: %.2f، موجودی: %.2f)", apiErr.Needed, apiErr.Balance)
	case "OUT_OF_STOCK":
		return fmt.Errorf("موجودی محصول در AISUBS کافی نیست (موجودی قابل خرید: %d)", apiErr.Available)
	case "CLIENT_ORDER_ID_REUSED":
		return errors.New("شناسه سفارش تکراری برای محصول متفاوت در AISUBS")
	default:
		if apiErr.Message != "" {
			return fmt.Errorf("AISUBS: %s (%s)", apiErr.Message, apiErr.Code)
		}
		return fmt.Errorf("خطای AISUBS: %s", apiErr.Code)
	}
}

func aisuBSRequest(client *http.Client, cfg ProviderConfig, method, path string, payload interface{}, out *aisubsEnvelope) (int, []byte, error) {
	apiKey := strings.TrimSpace(cfg.APIKey)
	if apiKey == "" {
		return 0, nil, errors.New("کلید API آی‌سابس (AISUBS) تنظیم نشده است")
	}
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(raw)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, aisuBSBaseURL(cfg)+path, body)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-API-Key", apiKey)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("خطا در اتصال به AISUBS: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			if resp.StatusCode == http.StatusTooManyRequests {
				return resp.StatusCode, raw, errors.New("محدودیت نرخ درخواست AISUBS (429)")
			}
			return resp.StatusCode, raw, fmt.Errorf("پاسخ نامعتبر AISUBS (HTTP %d)", resp.StatusCode)
		}
	}
	if !out.OK || resp.StatusCode >= 400 {
		return resp.StatusCode, raw, aisuBSFormatError(out.Error, resp.StatusCode)
	}
	return resp.StatusCode, raw, nil
}

func (a *AISUBSAdapter) GetBalance(client *http.Client, cfg ProviderConfig) (*ProviderBalanceDTO, error) {
	var env aisubsEnvelope
	if _, _, err := aisuBSRequest(client, cfg, http.MethodGet, "/balance", nil, &env); err != nil {
		return nil, err
	}
	rate := aisuBSIDRPerUSD()
	balanceUSD := env.Balance.USD + env.Balance.IDR/rate
	return &ProviderBalanceDTO{
		ProviderKey:     ProviderAISUBS,
		ProviderNameFA:  a.GetProviderNameFA(),
		BalanceUSD:      balanceUSD,
		Status:          "connected",
		RateLimitPerMin: 60,
		Raw: map[string]interface{}{
			"balance":     env.Balance,
			"daily_limit": env.DailyLimit,
			"spent_today": env.SpentToday,
			"tools":       env.Tools,
		},
	}, nil
}

func (a *AISUBSAdapter) GetCatalog(client *http.Client, cfg ProviderConfig) ([]ProviderProductDTO, error) {
	preferred := aisuBSCurrency(cfg)
	var env aisubsEnvelope
	if _, _, err := aisuBSRequest(client, cfg, http.MethodGet, "/products", nil, &env); err != nil {
		return nil, err
	}
	items := make([]ProviderProductDTO, 0, len(env.Products))
	for _, p := range env.Products {
		costUSD, currency := aisuBSPriceUSD(p.Price, preferred)
		shopUSD, _ := aisuBSPriceUSD(p.ShopPrice, preferred)

		stock := p.Stock
		if currency == "USD" && p.CanBuy.USD >= 0 {
			if int64(p.CanBuy.USD) < stock {
				stock = int64(p.CanBuy.USD)
			}
		}
		if currency == "IDR" && p.CanBuy.IDR >= 0 {
			if int64(p.CanBuy.IDR) < stock {
				stock = int64(p.CanBuy.IDR)
			}
		}
		if stock < 0 {
			stock = 0
		}

		payloadType := "license_code"
		switch strings.ToLower(p.Delivery) {
		case "link":
			payloadType = "activation_link"
		case "account":
			payloadType = "credentials_pair"
		case "mailbox":
			payloadType = "mailbox"
		case "code":
			payloadType = "license_code"
		}

		tiers := make([]ProviderPriceTierDTO, 0, len(p.Tiers))
		for _, t := range p.Tiers {
			tierUSD, _ := aisuBSPriceUSD(t.Price, preferred)
			tiers = append(tiers, ProviderPriceTierDTO{
				Min:      t.Min,
				PriceUSD: tierUSD,
				PriceIDR: t.Price.IDR,
			})
		}

		items = append(items, ProviderProductDTO{
			ID:                   p.ID,
			Name:                 p.Name,
			PriceUSD:             costUSD,
			Stock:                stock,
			InStock:              stock > 0,
			Unlimited:            false,
			ProviderKey:          ProviderAISUBS,
			ProviderNameFA:       a.GetProviderNameFA(),
			RequiredInput:        "none",
			DeliveredPayloadType: payloadType,
			DeliveryKind:         p.Delivery,
			Warranty:             p.Warranty,
			ShopStock:            p.ShopStock,
			ShopPriceUSD:         shopUSD,
			Currency:             currency,
			CanBuyIDR:            int64(p.CanBuy.IDR),
			CanBuyUSD:            int64(p.CanBuy.USD),
			Tiers:                tiers,
		})
	}
	return items, nil
}

func aisuBSClientOrderID(key string) string {
	key = strings.TrimSpace(key)
	if key != "" && len(key) <= 64 {
		return key
	}
	if key == "" {
		buf := make([]byte, 12)
		if _, err := rand.Read(buf); err == nil {
			return "anx-" + hex.EncodeToString(buf)
		}
		return fmt.Sprintf("anx-%d", time.Now().UnixNano())
	}
	sum := sha256.Sum256([]byte(key))
	return "anx-" + hex.EncodeToString(sum[:16])
}

func renderAISUBSItem(item aisubsItem) (payload string, payloadType string, instructions string) {
	switch strings.ToLower(item.Type) {
	case "account":
		data := map[string]interface{}{
			"type":       "account",
			"email":      item.Email,
			"password":   item.Password,
			"two_factor": item.TwoFactor,
		}
		if item.MailEmail != "" {
			data["mail_email"] = item.MailEmail
		}
		if item.MailURL != "" {
			data["mail_url"] = item.MailURL
		}
		raw, _ := json.Marshal(data)
		instr := fmt.Sprintf("ایمیل: %s | رمز: %s", item.Email, item.Password)
		if item.TwoFactor != "" {
			instr += fmt.Sprintf(" | 2FA: %s", item.TwoFactor)
		}
		if item.MailURL != "" {
			instr += fmt.Sprintf(" | کد ایمیل: %s", item.MailURL)
		}
		return string(raw), "credentials_pair", instr
	case "link":
		return item.Link, "activation_link", ""
	case "code":
		return item.Code, "license_code", ""
	case "mailbox":
		raw, _ := json.Marshal(map[string]interface{}{
			"type":     "mailbox",
			"email":    item.Email,
			"url":      item.URL,
			"otp_page": item.OTPPage,
		})
		instr := fmt.Sprintf("ایمیل: %s | لینک دریافت کد: %s", item.Email, item.URL)
		return string(raw), "mailbox", instr
	default:
		raw, _ := json.Marshal(item)
		return string(raw), "direct_payload", ""
	}
}

func (a *AISUBSAdapter) CreateOrder(client *http.Client, cfg ProviderConfig, req ProviderOrderRequest) (*ProviderOrderResultDTO, error) {
	productID := strings.TrimSpace(req.ProductID)
	if productID == "" {
		productID = strconv.FormatInt(req.NumericID, 10)
	}
	if productID == "" || productID == "0" {
		return nil, errors.New("شناسه محصول AISUBS نامعتبر است")
	}
	qty := req.Quantity
	if qty <= 0 {
		qty = 1
	}
	currency := aisuBSCurrency(cfg)
	clientOrderID := aisuBSClientOrderID(req.IdempotencyKey)

	payload := map[string]interface{}{
		"product":         productID,
		"quantity":        qty,
		"currency":        currency,
		"client_order_id": clientOrderID,
	}
	var env aisubsEnvelope
	status, raw, err := aisuBSRequest(client, cfg, http.MethodPost, "/orders", payload, &env)
	if err != nil {
		return nil, err
	}
	if env.Order == nil {
		return nil, errors.New("پاسخ سفارش AISUBS فاقد اطلاعات سفارش است")
	}
	return buildAISUBSOrderResult(env.Order, status, string(raw)), nil
}

func buildAISUBSOrderResult(order *aisubsOrder, status int, raw string) *ProviderOrderResultDTO {
	if order == nil {
		return &ProviderOrderResultDTO{ProviderKey: ProviderAISUBS, Success: false, Error: "پاسخ سفارش AISUBS ناقص است"}
	}
	qty := order.Quantity
	if qty <= 0 {
		qty = 1
	}
	rate := aisuBSIDRPerUSD()
	unitUSD := order.UnitPrice
	if strings.EqualFold(order.Currency, "IDR") {
		unitUSD = order.UnitPrice / rate
	}
	totalUSD := unitUSD * float64(qty)

	baseResult := &ProviderOrderResultDTO{
		ProviderKey:  ProviderAISUBS,
		OrderID:      order.Code,
		UnitCostUSD:  unitUSD,
		TotalCostUSD: totalUSD,
		RawJSON:      raw,
	}

	orderStatus := strings.ToLower(strings.TrimSpace(order.Status))
	if status == http.StatusAccepted || orderStatus == "processing" {
		baseResult.Success = true
		baseResult.DeliveredPayload = ""
		baseResult.PayloadType = "pending"
		baseResult.Instructions = fmt.Sprintf("سفارش AISUBS %s در حال پردازش است؛ لطفاً چند لحظه بعد دوباره تلاش کنید.", order.Code)
		return baseResult
	}
	if orderStatus != "delivered" || len(order.Items) == 0 {
		baseResult.Success = false
		if orderStatus == "failed" || orderStatus == "refunded" {
			baseResult.Error = fmt.Sprintf("سفارش AISUBS %s ناموفق بود و مبلغ آن به حساب برگشت داده شد", order.Code)
		} else {
			baseResult.Error = "سفارش AISUBS در وضعیت " + order.Status + " است"
		}
		return baseResult
	}

	var payloads []string
	var codes []string
	var links []string
	credentials := map[string]string{}
	instructions := []string{}
	firstPayloadType := ""
	for _, item := range order.Items {
		p, pType, instr := renderAISUBSItem(item)
		if p == "" {
			continue
		}
		payloads = append(payloads, p)
		if firstPayloadType == "" {
			firstPayloadType = pType
		}
		if item.Code != "" {
			codes = append(codes, item.Code)
		}
		if item.Link != "" {
			links = append(links, item.Link)
		}
		if item.Type == "account" && len(credentials) == 0 {
			credentials["email"] = item.Email
			credentials["password"] = item.Password
			if item.TwoFactor != "" {
				credentials["two_factor"] = item.TwoFactor
			}
		}
		if instr != "" {
			instructions = append(instructions, instr)
		}
	}
	if len(payloads) == 0 {
		baseResult.Success = false
		baseResult.Error = "AISUBS هیچ آیتم قابل تحویلی برنگرداند"
		return baseResult
	}

	baseResult.Success = true
	baseResult.DeliveredPayload = strings.Join(payloads, "\n---\n")
	baseResult.PayloadType = firstPayloadType
	if len(order.Items) > 1 {
		baseResult.PayloadType = "multi_item"
	}
	baseResult.Codes = codes
	baseResult.Links = links
	if len(credentials) > 0 {
		baseResult.Credentials = credentials
	}
	baseResult.Instructions = strings.Join(instructions, "\n")
	return baseResult
}

// GetOrderStatus polls GET /orders/{code} for async processing reconciliation.
func (a *AISUBSAdapter) GetOrderStatus(client *http.Client, cfg ProviderConfig, externalOrderID string) (*ProviderOrderResultDTO, error) {
	code := strings.TrimSpace(externalOrderID)
	if code == "" {
		return nil, errors.New("کد سفارش AISUBS خالی است")
	}
	var env aisubsEnvelope
	status, raw, err := aisuBSRequest(client, cfg, http.MethodGet, "/orders/"+url.PathEscape(code), nil, &env)
	if err != nil {
		return nil, err
	}
	if env.Order == nil {
		return nil, errors.New("پاسخ سفارش AISUBS ناقص است")
	}
	return buildAISUBSOrderResult(env.Order, status, string(raw)), nil
}

type AISUBSAutoRegProxy struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

func (a *AISUBSAdapter) GetAutoRegProxies(client *http.Client, cfg ProviderConfig) ([]AISUBSAutoRegProxy, error) {
	var rawEnv struct {
		OK      bool                 `json:"ok"`
		Error   *aisubsAPIError      `json:"error"`
		Proxies []AISUBSAutoRegProxy `json:"proxies"`
	}
	var env aisubsEnvelope
	status, raw, err := aisuBSRequest(client, cfg, http.MethodGet, "/autoreg/proxies", nil, &env)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(raw, &rawEnv)
	if len(rawEnv.Proxies) == 0 && status != http.StatusOK {
		return nil, errors.New("دریافت لیست پروکسی‌های AISUBS ناموفق بود")
	}
	return rawEnv.Proxies, nil
}

func (a *AISUBSAdapter) postAISUBSTool(cfg ProviderConfig, path string, payload interface{}) (map[string]interface{}, error) {
	var env aisubsEnvelope
	_, raw, err := aisuBSRequest(http.DefaultClient, cfg, http.MethodPost, path, payload, &env)
	if err != nil {
		return nil, err
	}
	var out map[string]interface{}
	_ = json.Unmarshal(raw, &out)
	return out, nil
}

func (a *AISUBSAdapter) getAISUBSTool(cfg ProviderConfig, path string) (map[string]interface{}, error) {
	var env aisubsEnvelope
	_, raw, err := aisuBSRequest(http.DefaultClient, cfg, http.MethodGet, path, nil, &env)
	if err != nil {
		return nil, err
	}
	var out map[string]interface{}
	_ = json.Unmarshal(raw, &out)
	return out, nil
}

func (a *AISUBSAdapter) CreateAutoRegBatch(cfg ProviderConfig, accounts []string, proxy, currency, clientBatchID string) (map[string]interface{}, error) {
	if currency == "" {
		currency = aisuBSCurrency(cfg)
	}
	return a.postAISUBSTool(cfg, "/autoreg", map[string]interface{}{
		"accounts": accounts, "proxy": proxy, "currency": currency, "client_batch_id": clientBatchID,
	})
}

func (a *AISUBSAdapter) GetAutoRegBatch(cfg ProviderConfig, batchID string) (map[string]interface{}, error) {
	return a.getAISUBSTool(cfg, "/autoreg/"+url.PathEscape(batchID))
}

func (a *AISUBSAdapter) CreateCodexBatch(cfg ProviderConfig, accounts []string, currency, clientBatchID string) (map[string]interface{}, error) {
	if currency == "" {
		currency = aisuBSCurrency(cfg)
	}
	return a.postAISUBSTool(cfg, "/codex", map[string]interface{}{
		"accounts": accounts, "currency": currency, "client_batch_id": clientBatchID,
	})
}

func (a *AISUBSAdapter) GetCodexBatch(cfg ProviderConfig, batchID string) (map[string]interface{}, error) {
	return a.getAISUBSTool(cfg, "/codex/"+url.PathEscape(batchID))
}

func (a *AISUBSAdapter) MailboxOTP(cfg ProviderConfig, emails []string) (map[string]interface{}, error) {
	return a.postAISUBSTool(cfg, "/mailbox/otp", map[string]interface{}{"emails": emails})
}
