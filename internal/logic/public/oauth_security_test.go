package public

import (
	"context"
	"testing"

	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/google/uuid"
)

func TestOAuthSimulateDoesNotTakeOverExistingEmail(t *testing.T) {
	ctx := context.Background()
	svcCtx := setupTestDB(t)
	l := NewCustomerAuthLogic(ctx, svcCtx)

	// Seed an existing customer (e.g. victim or admin-linked account).
	victim := model.Customer{
		ID:       uuid.New(),
		Phone:    "09121234567",
		Email:    "victim@example.com",
		FullName: "Victim",
		IsActive: true,
	}
	if err := victim.SetPassword("VictimPass#1"); err != nil {
		t.Fatalf("set password: %v", err)
	}
	if err := svcCtx.DB.Create(&victim).Error; err != nil {
		t.Fatalf("seed victim: %v", err)
	}

	// Attacker supplies victim's email with a fresh social provider ID.
	_, err := l.OAuthSimulate(&types.OAuthSimulateRequest{
		Provider: "google",
		ID:       "attacker-google-id",
		Email:    "victim@example.com",
		Name:     "Attacker",
	})
	if err == nil {
		t.Fatal("expected OAuthSimulate to refuse an email already owned by another account")
	}

	var reloaded model.Customer
	if err := svcCtx.DB.First(&reloaded, "id = ?", victim.ID).Error; err != nil {
		t.Fatalf("reload victim: %v", err)
	}
	if reloaded.GoogleID != "" {
		t.Fatalf("victim must not be linked to attacker social ID, got %q", reloaded.GoogleID)
	}

	// Creating a genuinely new social account still works and is not pre-verified.
	created, err := l.OAuthSimulate(&types.OAuthSimulateRequest{
		Provider: "github",
		ID:       "new-github-id",
		Email:    "brand-new@example.com",
		Name:     "New User",
	})
	if err != nil {
		t.Fatalf("expected new social account to be created: %v", err)
	}
	if created.Customer.EmailVerified {
		t.Fatal("unverified social simulation must not mark email as verified")
	}

	// Re-using an existing provider ID through the unverified simulate endpoint
	// must not log into the account either (provider IDs are not secret).
	if _, err := l.OAuthSimulate(&types.OAuthSimulateRequest{
		Provider: "github",
		ID:       "new-github-id",
		Email:    "brand-new@example.com",
	}); err == nil {
		t.Fatal("simulate endpoint must not resume an existing social identity")
	}
}
