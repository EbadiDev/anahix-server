package logic_test

import (
	"strings"
	"testing"

	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/pkg/secretstore"
	"github.com/google/uuid"
	"gorm.io/gorm/clause"
)

func TestSecretSettingsAndPaymentConfigEncryptedAtRest(t *testing.T) {
	svcCtx := setupSecurityContext(t)
	db := svcCtx.DB

	// --- SystemSetting secret value ---
	setting := model.SystemSetting{
		Category: "sms",
		Key:      "smsir_api_key",
		Value:    "super-secret-sms-key-123",
		Type:     "string",
	}
	if err := db.Create(&setting).Error; err != nil {
		t.Fatalf("create secret setting: %v", err)
	}

	var rawValue string
	if err := db.Raw("SELECT value FROM system WHERE id = ?", setting.ID).Scan(&rawValue).Error; err != nil {
		t.Fatalf("raw select: %v", err)
	}
	if rawValue == "super-secret-sms-key-123" || !strings.HasPrefix(rawValue, "enc:v1:") {
		t.Fatalf("expected encrypted value at rest, got %q", rawValue)
	}

	var loaded model.SystemSetting
	if err := db.First(&loaded, "id = ?", setting.ID).Error; err != nil {
		t.Fatalf("load setting: %v", err)
	}
	if loaded.Value != "super-secret-sms-key-123" {
		t.Fatalf("expected transparent decrypt, got %q", loaded.Value)
	}

	// OnConflict upsert must also store encrypted value.
	upserted := model.SystemSetting{
		Category: "sms",
		Key:      "smsir_api_key",
		Value:    "rotated-secret-key-456",
		Type:     "string",
	}
	if err := db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
	}).Create(&upserted).Error; err != nil {
		t.Fatalf("upsert secret setting: %v", err)
	}
	if err := db.Raw("SELECT value FROM system WHERE `key` = ?", "smsir_api_key").Scan(&rawValue).Error; err != nil {
		t.Fatalf("raw select upserted: %v", err)
	}
	if rawValue == "rotated-secret-key-456" || !strings.HasPrefix(rawValue, "enc:v1:") {
		t.Fatalf("expected upserted value encrypted at rest, got %q", rawValue)
	}
	loaded = model.SystemSetting{}
	db.First(&loaded, "`key` = ?", "smsir_api_key")
	if loaded.Value != "rotated-secret-key-456" {
		t.Fatalf("expected upserted transparent decrypt, got %q", loaded.Value)
	}

	// Non-secret settings remain plaintext.
	plain := model.SystemSetting{Category: "site", Key: "site_title", Value: "Anahix", Type: "string"}
	if err := db.Create(&plain).Error; err != nil {
		t.Fatalf("create plain setting: %v", err)
	}
	if err := db.Raw("SELECT value FROM system WHERE id = ?", plain.ID).Scan(&rawValue).Error; err != nil {
		t.Fatalf("raw select plain: %v", err)
	}
	if rawValue != "Anahix" {
		t.Fatalf("non-secret setting should remain plaintext, got %q", rawValue)
	}

	// --- Payment gateway config ---
	payID := int64(9000 + len(uuid.New().String()))
	payment := model.Payment{
		Id:          payID,
		Name:        "PayPingTest",
		NameFA:      "پی‌پینگ تست",
		Platform:    model.PlatformPayPing,
		Config:      `{"token":"payping-secret-token","sandbox":false}`,
		Enable:      true,
		DisplayMode: "active",
	}
	if err := db.Create(&payment).Error; err != nil {
		t.Fatalf("create payment: %v", err)
	}
	var rawConfig string
	if err := db.Raw("SELECT config FROM payment WHERE id = ?", payID).Scan(&rawConfig).Error; err != nil {
		t.Fatalf("raw payment config: %v", err)
	}
	if rawConfig == `{"token":"payping-secret-token","sandbox":false}` || !strings.HasPrefix(rawConfig, "enc:v1:") {
		t.Fatalf("expected payment config encrypted at rest, got %q", rawConfig)
	}
	var loadedPayment model.Payment
	if err := db.First(&loadedPayment, "id = ?", payID).Error; err != nil {
		t.Fatalf("load payment: %v", err)
	}
	if loadedPayment.Config != `{"token":"payping-secret-token","sandbox":false}` {
		t.Fatalf("expected transparent decrypt of payment config, got %q", loadedPayment.Config)
	}

	// Masking and merge helpers.
	masked := secretstore.MaskJSON(loadedPayment.Config)
	if strings.Contains(masked, "payping-secret-token") || !strings.Contains(masked, "••••") {
		t.Fatalf("expected token masked, got %q", masked)
	}
	merged := secretstore.MergeMaskedJSON(masked, loadedPayment.Config)
	if !strings.Contains(merged, "payping-secret-token") {
		t.Fatalf("expected masked update to preserve existing secret, got %q", merged)
	}
}
