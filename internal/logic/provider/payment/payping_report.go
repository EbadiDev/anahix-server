package payment

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
)

type Report struct {
	Amount        *int64 `json:"amount"`
	PaymentStatus *int   `json:"paymentStatus,omitempty"`
	IsRepaid      *bool  `json:"isRepaid,omitempty"`
}

var reportCode = regexp.MustCompile("^[A-Za-z0-9_-]{1,100}$")
var errLookup = errors.New("استعلام انجام نشد. کد و دسترسی درگاه را بررسی کنید.")

func (c *PayPingClient) Lookup(ctx context.Context, token, kind, code string) (*Report, error) {
	path := map[string]string{"payment": "/v3/report/", "withdraw": "/v1/withdraw/"}[kind]
	if path == "" || !reportCode.MatchString(code) || strings.TrimSpace(token) == "" {
		return nil, errLookup
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path+code, nil)
	if err != nil {
		return nil, errLookup
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := c.httpClient.Do(req)
	if err != nil {
		return nil, errLookup
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errLookup
	}
	var data struct {
		Report
		Code string `json:"code"`
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil || json.Unmarshal(b, &data) != nil || data.Amount == nil || *data.Amount < 0 {
		return nil, errLookup
	}
	if kind == "payment" {
		if data.Code != code || data.PaymentStatus == nil {
			return nil, errLookup
		}
		data.IsRepaid = nil
	} else {
		if data.IsRepaid == nil {
			return nil, errLookup
		}
		data.PaymentStatus = nil
	}
	return &data.Report, nil
}
