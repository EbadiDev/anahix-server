package upload

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestSignedTicketURLVerification(t *testing.T) {
	secret := "test-secret"
	signed := SignTicketURL("/uploads/tickets/abc.png", secret, time.Hour)
	if !strings.HasPrefix(signed, "/uploads/tickets/abc.png?exp=") {
		t.Fatalf("expected signed url, got %q", signed)
	}
	u, _ := url.Parse("http://x" + signed)
	if !VerifyTicketRequest(u.Path, secret, u.Query()) {
		t.Fatal("valid signed ticket URL should verify")
	}
	q := u.Query()
	q.Set("exp", "1")
	if VerifyTicketRequest(u.Path, secret, q) {
		t.Fatal("expired/tampered ticket URL must not verify")
	}
	if NormalizeTicketURL(signed) != "/uploads/tickets/abc.png" {
		t.Fatalf("normalize failed: %q", NormalizeTicketURL(signed))
	}
	if VerifyTicketRequest("/uploads/tickets/../secret", secret, url.Values{}) {
		t.Fatal("path traversal must be rejected")
	}
}
