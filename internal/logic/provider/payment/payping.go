package payment

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	xproxy "golang.org/x/net/proxy"
)

const DefaultPayPingEndpoint = "https://api.payping.ir"

// PayPingConfig is the JSON stored in Payment.Config for the PayPing gateway.
type PayPingConfig struct {
	Token      string `json:"token"`
	Endpoint   string `json:"endpoint,omitempty"`
	Proxy      string `json:"proxy,omitempty"`
	Sandbox    bool   `json:"sandbox,omitempty"`
	Reversible bool   `json:"reversible,omitempty"`
	Blocked    bool   `json:"blocked,omitempty"`
}

func ParsePayPingConfig(raw string) PayPingConfig {
	var cfg PayPingConfig
	_ = json.Unmarshal([]byte(raw), &cfg)
	cfg.Token = strings.Trim(strings.TrimSpace(cfg.Token), "\"'")
	cfg.Endpoint = strings.Trim(strings.TrimSpace(cfg.Endpoint), "\"'")
	cfg.Proxy = strings.TrimSpace(cfg.Proxy)
	return cfg
}

type PayPingClient struct {
	httpClient *http.Client
	baseURL    string
}

// NewPayPingClient creates a default PayPing v3 client.
func NewPayPingClient() *PayPingClient {
	return NewClientWithConfig(PayPingConfig{})
}

// NewClientWithConfig builds a PayPing v3 client with optional custom endpoint
// and proxy (http/https/socks5). A proxy is useful when the backend is hosted
// outside Iran but must reach PayPing.
func NewClientWithConfig(cfg PayPingConfig) *PayPingClient {
	endpoint := strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	if endpoint == "" {
		endpoint = DefaultPayPingEndpoint
	}

	transport := &http.Transport{}
	if cfg.Proxy != "" {
		if parsed, err := url.Parse(cfg.Proxy); err == nil && parsed.Host != "" {
			switch strings.ToLower(parsed.Scheme) {
			case "http", "https":
				transport.Proxy = http.ProxyURL(parsed)
			case "socks5", "socks", "socks5h":
				var auth *xproxy.Auth
				if parsed.User != nil {
					pass, _ := parsed.User.Password()
					auth = &xproxy.Auth{User: parsed.User.Username(), Password: pass}
				}
				dialer, derr := xproxy.SOCKS5("tcp", parsed.Host, auth, &net.Dialer{Timeout: 10 * time.Second})
				if derr == nil {
					transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
						return dialer.Dial(network, address)
					}
				}
			}
		}
	}

	return &PayPingClient{
		httpClient: &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		baseURL:    endpoint,
	}
}

// PayPing v3 creation request/response
type PayPingCreateRequest struct {
	Amount        int64  `json:"amount"` // In Toman
	PayerIdentity string `json:"payerIdentity,omitempty"`
	PayerName     string `json:"payerName,omitempty"`
	Description   string `json:"description,omitempty"`
	ReturnUrl     string `json:"returnUrl,omitempty"`
	ClientRefId   string `json:"clientRefId,omitempty"`
	IsReversible  bool   `json:"isReversible"`
	IsBlocked     bool   `json:"IsBlocked,omitempty"`
}

type PayPingCreateResponse struct {
	PaymentCode   string `json:"paymentCode"`
	Url           string `json:"url"`
	Amount        int64  `json:"amount"`
	PayerWage     int64  `json:"payerWage"`
	BusinessWage  int64  `json:"businessWage"`
	GatewayAmount int64  `json:"gatewayAmount"`
	PayPingVAT    int64  `json:"paypingVat,omitempty"`
}

// PayPing v3 verify request/response
type PayPingVerifyRequest struct {
	PaymentRefId int64  `json:"paymentRefId"`
	PaymentCode  string `json:"paymentCode"`
	Amount       int64  `json:"amount"`
}

type PayPingVerifyResponse struct {
	Amount             int64           `json:"amount"`
	CardNumber         string          `json:"cardNumber,omitempty"`
	CardHashPan        string          `json:"cardHashPan,omitempty"`
	ClientRefId        string          `json:"clientRefId,omitempty"`
	PaymentRefId       int64           `json:"paymentRefId,omitempty"`
	Code               string          `json:"code,omitempty"`
	PayedDate          string          `json:"payedDate,omitempty"`
	PayerWage          int64           `json:"payerWage,omitempty"`
	BusinessWage       int64           `json:"businessWage,omitempty"`
	GatewayAmount      int64           `json:"gatewayAmount,omitempty"`
	PayPingVAT         int64           `json:"paypingVat,omitempty"`
	SharedPaymentItems json.RawMessage `json:"sharedPaymentItems,omitempty"`
}

// RequestPayment creates a PayPing v3 payment and returns (paymentCode, redirectURL, err).
func (c *PayPingClient) RequestPayment(ctx context.Context, token string, req PayPingCreateRequest) (code string, redirectURL string, err error) {
	token = strings.Trim(strings.TrimSpace(token), "\"'")
	if token == "" {
		return "", "", fmt.Errorf("درگاه پرداخت پی‌پینگ پیکربندی نشده است (توکن خالی است)")
	}

	reqBody, err := json.Marshal(req)
	if err != nil {
		return "", "", fmt.Errorf("خطا در سریال‌سازی درخواست پی‌پینگ: %w", err)
	}

	endpoint := strings.TrimRight(c.baseURL, "/") + "/v3/pay"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return "", "", fmt.Errorf("خطا در ساخت درخواست پی‌پینگ: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return "", "", fmt.Errorf("عدم ارتباط با درگاه پی‌پینگ: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return "", "", fmt.Errorf("پاسخ ناموفق پی‌پینگ (%d)", resp.StatusCode)
	}

	var resData PayPingCreateResponse
	if err := json.Unmarshal(bodyBytes, &resData); err != nil {
		return "", "", fmt.Errorf("خطا در پردازش پاسخ پی‌پینگ: %w", err)
	}
	if resData.PaymentCode == "" || resData.Url == "" {
		return "", "", fmt.Errorf("شناسه یا آدرس پرداخت از پی‌پینگ دریافت نشد")
	}
	return resData.PaymentCode, resData.Url, nil
}

// PayPing v3 reverse request/response (POST /v3/pay/reverse).
type PayPingReverseRequest struct {
	PaymentRefId int64  `json:"paymentRefId"`
	PaymentCode  string `json:"paymentCode"`
}

type PayPingReverseResponse struct {
	Amount             int64           `json:"amount,omitempty"`
	ClientRefId        string          `json:"clientRefId,omitempty"`
	PaymentRefId       int64           `json:"paymentRefId,omitempty"`
	Code               string          `json:"code,omitempty"`
	PayerWage          int64           `json:"payerWage,omitempty"`
	GatewayAmount      int64           `json:"gatewayAmount,omitempty"`
	ReversedDate       string          `json:"reversedDate,omitempty"`
	SharedPaymentItems json.RawMessage `json:"sharedPaymentItems,omitempty"`
}

// ReversePayment requests a refund/reversal to the payer's card.
// PayPing allows reversal only when isReversible=true was set on creation and
// within 30 minutes after successful verification.
func (c *PayPingClient) ReversePayment(ctx context.Context, token string, req PayPingReverseRequest) (*PayPingReverseResponse, error) {
	token = strings.Trim(strings.TrimSpace(token), "\"'")
	if token == "" {
		return nil, fmt.Errorf("درگاه پرداخت پی‌پینگ پیکربندی نشده است (توکن خالی است)")
	}
	if req.PaymentRefId <= 0 || strings.TrimSpace(req.PaymentCode) == "" {
		return nil, fmt.Errorf("اطلاعات بازگشت وجه پی‌پینگ کامل نیست")
	}
	reqBody, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("خطا در سریال‌سازی درخواست بازگشت وجه: %w", err)
	}
	endpoint := strings.TrimRight(c.baseURL, "/") + "/v3/pay/reverse"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return nil, fmt.Errorf("خطا در ساخت درخواست بازگشت وجه: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("عدم ارتباط با درگاه پی‌پینگ: %w", err)
	}
	defer resp.Body.Close()
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("بازگشت وجه پی‌پینگ انجام نشد (%d)", resp.StatusCode)
	}
	var out PayPingReverseResponse
	if err := json.Unmarshal(bodyBytes, &out); err != nil {
		return nil, fmt.Errorf("خطا در پردازش پاسخ بازگشت وجه پی‌پینگ: %w", err)
	}
	return &out, nil
}

// VerifyPayment requires an explicit successful verification response.
func (c *PayPingClient) VerifyPayment(ctx context.Context, token string, req PayPingVerifyRequest) (*PayPingVerifyResponse, int, error) {
	token = strings.Trim(strings.TrimSpace(token), "\"'")
	if token == "" {
		return nil, 0, fmt.Errorf("درگاه پرداخت پی‌پینگ پیکربندی نشده است (توکن خالی است)")
	}
	if req.PaymentRefId <= 0 {
		return nil, 0, fmt.Errorf("شناسه پیگیری تراکنش نامعتبر است")
	}
	if strings.TrimSpace(req.PaymentCode) == "" {
		return nil, 0, fmt.Errorf("کد پرداخت پی‌پینگ نامعتبر است")
	}

	reqBody, err := json.Marshal(req)
	if err != nil {
		return nil, 0, fmt.Errorf("خطا در سریال‌سازی درخواست تایید پی‌پینگ: %w", err)
	}

	endpoint := strings.TrimRight(c.baseURL, "/") + "/v3/pay/verify"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return nil, 0, fmt.Errorf("خطا در ساخت درخواست تایید پی‌پینگ: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, 0, fmt.Errorf("خطا در تماس با تاییدیه پی‌پینگ: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	status := resp.StatusCode
	if status == http.StatusConflict {
		// PayPing v3: HTTP 409 with metaData.code == 110 means the payment was
		// already verified and returns the verified transaction in metaData.message.
		var conflict struct {
			MetaData struct {
				Code    int             `json:"code"`
				Message json.RawMessage `json:"message"`
			} `json:"metaData"`
		}
		if json.Unmarshal(bodyBytes, &conflict) == nil && conflict.MetaData.Code == 110 && len(conflict.MetaData.Message) > 0 {
			var verifyRes PayPingVerifyResponse
			if err := json.Unmarshal(conflict.MetaData.Message, &verifyRes); err == nil && verifyRes.Amount > 0 {
				return &verifyRes, http.StatusOK, nil
			}
		}
	}
	if status != http.StatusOK {
		return nil, status, fmt.Errorf("تایید پرداخت توسط پی‌پینگ انجام نشد (%d)", status)
	}

	var verifyRes PayPingVerifyResponse
	if err := json.Unmarshal(bodyBytes, &verifyRes); err != nil {
		return nil, status, fmt.Errorf("خطا در پردازش پاسخ تایید پی‌پینگ: %w", err)
	}
	return &verifyRes, status, nil
}

// VerifyWithRetry repeats verification only, never the payment request.
func (c *PayPingClient) VerifyWithRetry(ctx context.Context, token string, req PayPingVerifyRequest) (*PayPingVerifyResponse, int, error) {
	for attempt := 0; ; attempt++ {
		result, status, err := c.VerifyPayment(ctx, token, req)
		if attempt >= 2 || (status != http.StatusAccepted && status != http.StatusBadGateway) {
			return result, status, err
		}
		select {
		case <-ctx.Done():
			return nil, status, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * time.Second):
		}
	}
}
