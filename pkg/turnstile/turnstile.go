package turnstile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Enabled reports whether a Turnstile secret is configured.
func Enabled() bool {
	return strings.TrimSpace(os.Getenv("TURNSTILE_SECRET")) != ""
}

// Verify checks a Cloudflare Turnstile token when TURNSTILE_SECRET is set.
// When no secret is configured it is a no-op (returns nil).
func Verify(ctx context.Context, token, remoteIP string) error {
	secret := strings.TrimSpace(os.Getenv("TURNSTILE_SECRET"))
	if secret == "" {
		return nil
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return errors.New("کپچا (Turnstile) تکمیل نشده است")
	}
	endpoint := strings.TrimSpace(os.Getenv("TURNSTILE_VERIFY_URL"))
	if endpoint == "" {
		endpoint = "https://challenges.cloudflare.com/turnstile/v0/siteverify"
	}
	form := url.Values{}
	form.Set("secret", secret)
	form.Set("response", token)
	if remoteIP != "" {
		form.Set("remoteip", remoteIP)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return errors.New("خطا در بررسی کپچا")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("ارتباط با سرویس کپچا برقرار نشد")
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var result struct {
		Success bool `json:"success"`
	}
	if err := json.Unmarshal(body, &result); err != nil || !result.Success {
		return fmt.Errorf("تایید کپچا ناموفق بود")
	}
	return nil
}
