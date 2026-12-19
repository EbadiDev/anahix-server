package public

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/google/uuid"
)

func TestRealGoogleOAuthVerifiesAndProvisions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tokeninfo" {
			http.NotFound(w, r)
			return
		}
		tok := r.URL.Query().Get("id_token")
		if tok == "wrong-aud" {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"sub": "sub-2", "email": "other@example.com", "email_verified": "true", "aud": "different-client",
			})
			return
		}
		if tok != "valid-token" {
			http.Error(w, "invalid", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"sub":            "google-sub-123",
			"email":          "google.user@example.com",
			"email_verified": "true",
			"name":           "Google User",
			"picture":        "https://example.com/p.png",
			"aud":            "test-google-client",
		})
	}))
	defer srv.Close()

	t.Setenv("GOOGLE_CLIENT_ID", "test-google-client")
	t.Setenv("GOOGLE_TOKENINFO_URL", srv.URL+"/tokeninfo")

	svcCtx := setupTestDB(t)
	l := NewCustomerAuthLogic(context.Background(), svcCtx)

	// Wrong audience rejected.
	if _, err := l.LoginWithGoogleIDToken("wrong-aud"); err == nil {
		t.Fatal("expected wrong aud to be rejected")
	}

	resp, err := l.LoginWithGoogleIDToken("valid-token")
	if err != nil {
		t.Fatalf("google login failed: %v", err)
	}
	if resp.Token == "" || !resp.IsNew {
		t.Fatalf("expected new account token, got %+v", resp)
	}
	var cust model.Customer
	if err := svcCtx.DB.Where("google_id = ?", "google-sub-123").First(&cust).Error; err != nil {
		t.Fatalf("customer not provisioned: %v", err)
	}
	if !cust.EmailVerified || cust.Email != "google.user@example.com" {
		t.Fatalf("unexpected customer: %+v", cust)
	}

	// Second login resumes the same account.
	resp2, err := l.LoginWithGoogleIDToken("valid-token")
	if err != nil || resp2.IsNew {
		t.Fatalf("expected resume existing google account, isNew=%v err=%v", resp2 != nil && resp2.IsNew, err)
	}

	// Existing password account with same email must not be auto-linked.
	victim := model.Customer{ID: uuid.New(), Phone: "09125550000", Email: "victim@example.com", IsActive: true}
	svcCtx.DB.Create(&victim)
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"sub": "attacker-sub", "email": "victim@example.com", "email_verified": true, "aud": "test-google-client",
		})
	}))
	defer srv2.Close()
	t.Setenv("GOOGLE_TOKENINFO_URL", srv2.URL)
	if _, err := l.LoginWithGoogleIDToken("anything"); err == nil {
		t.Fatal("existing email must not be auto-linked through OAuth")
	}
}

func TestRealGitHubOAuthExchangesCodeAndUsesVerifiedEmail(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/access_token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.FormValue("code") != "good-code" || r.FormValue("client_secret") != "secret" {
			http.Error(w, "bad code", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "gh-access-token"})
	})
	mux.HandleFunc("/user", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gh-access-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id": 424242, "login": "octocat", "name": "Octo Cat", "avatar_url": "https://example.com/a.png", "email": "",
		})
	})
	mux.HandleFunc("/user/emails", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]interface{}{
			{"email": "unverified@example.com", "primary": false, "verified": false},
			{"email": "octocat@example.com", "primary": true, "verified": true},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	t.Setenv("GITHUB_CLIENT_ID", "client")
	t.Setenv("GITHUB_CLIENT_SECRET", "secret")
	// OAuth token URL is a full endpoint; point it at the test server.
	t.Setenv("GITHUB_TOKEN_URL", srv.URL+"/access_token")
	u, _ := url.Parse(srv.URL)
	_ = u
	t.Setenv("GITHUB_API_URL", srv.URL)

	svcCtx := setupTestDB(t)
	l := NewCustomerAuthLogic(context.Background(), svcCtx)

	resp, err := l.LoginWithGitHubCode("good-code")
	if err != nil {
		t.Fatalf("github login failed: %v", err)
	}
	if resp.Token == "" || !resp.IsNew {
		t.Fatalf("unexpected response: %+v", resp)
	}
	var cust model.Customer
	if err := svcCtx.DB.Where("github_id = ?", "424242").First(&cust).Error; err != nil {
		t.Fatalf("github customer missing: %v", err)
	}
	if cust.Email != "octocat@example.com" || !cust.EmailVerified {
		t.Fatalf("expected verified primary email, got %+v", cust)
	}
	if _, err := l.LoginWithGitHubCode("bad-code"); err == nil {
		t.Fatal("bad code must fail")
	}
}
