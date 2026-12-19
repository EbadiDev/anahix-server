package public

import (
	"context"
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

type oauthProfile struct {
	Provider      string
	ProviderID    string
	Email         string
	Name          string
	Avatar        string
	EmailVerified bool
}

func oauthHTTPClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func readLimitedBody(resp *http.Response, limit int64) ([]byte, error) {
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

func parseJSONBool(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err == nil {
		return b
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.EqualFold(strings.TrimSpace(s), "true")
	}
	return false
}

// verifyGoogleIDToken verifies a Google ID token through Google's tokeninfo
// endpoint and validates the audience against GOOGLE_CLIENT_ID.
func verifyGoogleIDToken(ctx context.Context, idToken string) (*oauthProfile, error) {
	idToken = strings.TrimSpace(idToken)
	if idToken == "" {
		return nil, errors.New("توکن ورود گوگل ارسال نشده است")
	}
	clientID := strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_ID"))
	if clientID == "" {
		return nil, errors.New("ورود با گوگل پیکربندی نشده است")
	}

	base := envOr("GOOGLE_TOKENINFO_URL", "https://oauth2.googleapis.com/tokeninfo")
	endpoint := base + "?id_token=" + url.QueryEscape(idToken)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New("خطا در ساخت درخواست تایید گوگل")
	}
	resp, err := oauthHTTPClient().Do(req)
	if err != nil {
		return nil, errors.New("خطا در ارتباط با سرویس احراز هویت گوگل")
	}
	defer resp.Body.Close()
	body, err := readLimitedBody(resp, 1<<20)
	if err != nil || resp.StatusCode != http.StatusOK {
		return nil, errors.New("توکن ورود گوگل معتبر نیست")
	}

	var info struct {
		Sub           string          `json:"sub"`
		Email         string          `json:"email"`
		EmailVerified json.RawMessage `json:"email_verified"`
		Name          string          `json:"name"`
		Picture       string          `json:"picture"`
		Aud           string          `json:"aud"`
	}
	if err := json.Unmarshal(body, &info); err != nil {
		return nil, errors.New("پاسخ سرویس گوگل نامعتبر است")
	}
	if info.Aud != clientID || strings.TrimSpace(info.Sub) == "" || strings.TrimSpace(info.Email) == "" {
		return nil, errors.New("توکن ورود گوگل متعلق به این سامانه نیست")
	}
	verified := parseJSONBool(info.EmailVerified)
	if !verified {
		return nil, errors.New("ایمیل حساب گوگل تایید نشده است")
	}

	return &oauthProfile{
		Provider:      "google",
		ProviderID:    strings.TrimSpace(info.Sub),
		Email:         strings.ToLower(strings.TrimSpace(info.Email)),
		Name:          strings.TrimSpace(info.Name),
		Avatar:        strings.TrimSpace(info.Picture),
		EmailVerified: true,
	}, nil
}

// verifyGitHubCode exchanges an OAuth code server-side and fetches the verified
// GitHub profile (including a verified primary email).
func verifyGitHubCode(ctx context.Context, code string) (*oauthProfile, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, errors.New("کد ورود گیت‌هاب ارسال نشده است")
	}
	clientID := strings.TrimSpace(os.Getenv("GITHUB_CLIENT_ID"))
	clientSecret := strings.TrimSpace(os.Getenv("GITHUB_CLIENT_SECRET"))
	if clientID == "" || clientSecret == "" {
		return nil, errors.New("ورود با گیت‌هاب پیکربندی نشده است")
	}

	tokenURL := envOr("GITHUB_TOKEN_URL", "https://github.com/login/oauth/access_token")
	form := url.Values{}
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	form.Set("code", code)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, errors.New("خطا در ساخت درخواست گیت‌هاب")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := oauthHTTPClient().Do(req)
	if err != nil {
		return nil, errors.New("خطا در ارتباط با سرویس گیت‌هاب")
	}
	defer resp.Body.Close()
	body, err := readLimitedBody(resp, 1<<20)
	if err != nil || resp.StatusCode != http.StatusOK {
		return nil, errors.New("تبدیل کد ورود گیت‌هاب ناموفق بود")
	}
	var tokenResp struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.Unmarshal(body, &tokenResp); err != nil || tokenResp.AccessToken == "" {
		return nil, errors.New("توکن دسترسی گیت‌هاب دریافت نشد")
	}

	apiBase := strings.TrimRight(envOr("GITHUB_API_URL", "https://api.github.com"), "/")
	getJSON := func(path string, out interface{}) (int, error) {
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+path, nil)
		if err != nil {
			return 0, err
		}
		r.Header.Set("Authorization", "Bearer "+tokenResp.AccessToken)
		r.Header.Set("Accept", "application/vnd.github+json")
		r.Header.Set("User-Agent", "anahix-server")
		resp, err := oauthHTTPClient().Do(r)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		raw, rerr := readLimitedBody(resp, 1<<20)
		if rerr != nil {
			return resp.StatusCode, rerr
		}
		if resp.StatusCode != http.StatusOK {
			return resp.StatusCode, fmt.Errorf("github api status %d", resp.StatusCode)
		}
		return resp.StatusCode, json.Unmarshal(raw, out)
	}

	var user struct {
		ID        int64  `json:"id"`
		Login     string `json:"login"`
		Name      string `json:"name"`
		AvatarURL string `json:"avatar_url"`
		Email     string `json:"email"`
	}
	if _, err := getJSON("/user", &user); err != nil || user.ID == 0 {
		return nil, errors.New("دریافت اطلاعات حساب گیت‌هاب ناموفق بود")
	}

	email := strings.ToLower(strings.TrimSpace(user.Email))
	emailVerified := false
	if email != "" {
		// Verify email ownership through the emails endpoint.
		var emails []struct {
			Email    string `json:"email"`
			Primary  bool   `json:"primary"`
			Verified bool   `json:"verified"`
		}
		if _, err := getJSON("/user/emails", &emails); err == nil {
			for _, e := range emails {
				if strings.EqualFold(e.Email, email) && e.Verified {
					emailVerified = true
					break
				}
			}
		}
	}
	if email == "" || !emailVerified {
		var emails []struct {
			Email    string `json:"email"`
			Primary  bool   `json:"primary"`
			Verified bool   `json:"verified"`
		}
		if _, err := getJSON("/user/emails", &emails); err != nil {
			return nil, errors.New("دریافت ایمیل تاییدشده گیت‌هاب ناموفق بود")
		}
		chosen := ""
		for _, e := range emails {
			if !e.Verified {
				continue
			}
			if chosen == "" || e.Primary {
				chosen = strings.ToLower(strings.TrimSpace(e.Email))
				if e.Primary {
					break
				}
			}
		}
		if chosen == "" {
			return nil, errors.New("حساب گیت‌هاب ایمیل تاییدشده ندارد")
		}
		email = chosen
		emailVerified = true
	}
	if !emailVerified || email == "" {
		return nil, errors.New("ایمیل حساب گیت‌هاب تایید نشده است")
	}

	name := strings.TrimSpace(user.Name)
	if name == "" {
		name = user.Login
	}
	return &oauthProfile{
		Provider:      "github",
		ProviderID:    strconv.FormatInt(user.ID, 10),
		Email:         email,
		Name:          name,
		Avatar:        user.AvatarURL,
		EmailVerified: true,
	}, nil
}
