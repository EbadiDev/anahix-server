package smsir

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNormalizeMobile(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"09121234567", "09121234567"},
		{"+989121234567", "09121234567"},
		{"989121234567", "09121234567"},
		{"9121234567", "09121234567"},
		{" 0912-123-4567 ", "09121234567"},
	}

	for _, tt := range tests {
		got := NormalizeMobile(tt.input)
		if got != tt.expected {
			t.Errorf("NormalizeMobile(%q) = %q; want %q", tt.input, got, tt.expected)
		}
	}
}

func TestVerifyContract(t *testing.T) {
	ctx := context.Background()
	c := NewClient()
	if _, err := c.SendVerify(ctx, "", "09121234567", 123, "01234"); err != ErrEmptyAPIKey {
		t.Fatal(err)
	}
	if _, err := c.SendVerify(ctx, "test", "09oops", 123, "01234"); err != ErrInvalidMobile {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		status int
		body   string
		ok     bool
	}{
		{200, `{"status":1,"data":{"messageId":123}}`, true},
		{200, `{"status":1,"data":{}}`, false},
		{200, `{"status":0,"message":"secret"}`, false},
		{429, `{"status":1,"data":{"messageId":123}}`, false},
		{502, "invalid", false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var v VerifyRequest
			if r.Method != "POST" || r.URL.Path != "/v1/send/verify" || r.Header.Get("X-API-KEY") != "test" || json.NewDecoder(r.Body).Decode(&v) != nil || v.Mobile != "09121234567" || v.TemplateID != 123 || len(v.Parameters) != 1 || v.Parameters[0] != (VerifyParameter{"CODE", "01234"}) {
				t.Error("invalid SMS.ir request")
			}
			w.WriteHeader(tc.status)
			fmt.Fprint(w, tc.body)
		}))
		c.baseURL = srv.URL + "/v1"
		_, err := c.SendVerify(ctx, "test", "+۹۸۹۱۲۱۲۳۴۵۶۷", 123, "01234")
		srv.Close()
		if (err == nil) != tc.ok {
			t.Errorf("response %s: %v", tc.body, err)
		}
	}
}
