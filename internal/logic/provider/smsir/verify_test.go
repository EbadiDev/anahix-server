package smsir

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestVerifyEnvelope(t *testing.T) {
	for _, tc := range []struct {
		status, id int
		ok         bool
	}{{500, 1, false}, {200, 0, false}, {200, 1, true}} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/send/verify" || r.Header.Get("X-API-KEY") != "stub" {
				t.Error("invalid request")
			}
			w.WriteHeader(tc.status)
			fmt.Fprintf(w, `{"status":1,"data":{"messageId":%d}}`, tc.id)
		}))
		c := NewClient()
		c.baseURL = server.URL
		_, err := c.SendVerify(context.Background(), "stub", "09120000000", 1, "123456")
		server.Close()
		if (err == nil) != tc.ok {
			t.Errorf("status %d, id %d", tc.status, tc.id)
		}
	}
}
