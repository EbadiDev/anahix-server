package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/EbadiDev/anahix-server/internal/config"
	"github.com/EbadiDev/anahix-server/internal/logic/provider/smsir"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupTestAdminDB(t *testing.T) *svc.ServiceContext {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite memory db: %v", err)
	}

	err = db.AutoMigrate(
		&model.Customer{},
		&model.OTPVerification{},
		&model.SystemSetting{},
		&model.AdminActionLog{},
	)
	if err != nil {
		t.Fatalf("failed to auto migrate tables: %v", err)
	}

	cfg := &config.Config{
		JWT: config.JWTConfig{
			AccessSecret:      "test-secret-key-1234567890",
			AccessExpireHours: 720,
		},
	}

	return &svc.ServiceContext{
		DB:          db,
		Config:      cfg,
		SMSIRClient: smsir.NewClient(),
	}
}

func TestSMSSettingsLogic(t *testing.T) {
	ctx := context.Background()
	svcCtx := setupTestAdminDB(t)
	logic := NewSMSSettingsLogic(ctx, svcCtx)

	// 1. Initial settings check
	resp, err := logic.GetSMSSettings()
	if err != nil {
		t.Fatalf("GetSMSSettings failed: %v", err)
	}
	if resp.Provider != "smsir" {
		t.Fatalf("expected provider 'smsir', got '%s'", resp.Provider)
	}

	// 2. Update settings
	apiKey := ""
	lineNum := "30004505000017"
	templateID := "654321"
	template2FA := "200001"
	templateOrderComplete := "200002"
	templateRenewal := "200003"
	isSandbox := true

	err = logic.UpdateSMSSettings(&types.UpdateSMSSettingsRequest{
		APIKey:                &apiKey,
		LineNumber:            &lineNum,
		TemplateID:            &templateID,
		Template2FA:           &template2FA,
		TemplateOrderComplete: &templateOrderComplete,
		TemplateRenewal:       &templateRenewal,
		IsSandbox:             &isSandbox,
	}, "admin")
	if err != nil {
		t.Fatalf("UpdateSMSSettings failed: %v", err)
	}

	// 3. Verify settings updated & templates populated
	respUpdated, err := logic.GetSMSSettings()
	if err != nil {
		t.Fatalf("GetSMSSettings after update failed: %v", err)
	}
	if respUpdated.TemplateID != templateID {
		t.Fatalf("expected templateID %s, got %s", templateID, respUpdated.TemplateID)
	}
	if respUpdated.Template2FA != template2FA {
		t.Fatalf("expected template2FA %s, got %s", template2FA, respUpdated.Template2FA)
	}
	if respUpdated.TemplateOrderComplete != templateOrderComplete {
		t.Fatalf("expected templateOrderComplete %s, got %s", templateOrderComplete, respUpdated.TemplateOrderComplete)
	}
	if respUpdated.TemplateRenewal != templateRenewal {
		t.Fatalf("expected templateRenewal %s, got %s", templateRenewal, respUpdated.TemplateRenewal)
	}
	if len(respUpdated.Templates) != 4 {
		t.Fatalf("expected 4 templates, got %d", len(respUpdated.Templates))
	}
	if respUpdated.LineNumber != lineNum {
		t.Fatalf("expected lineNum %s, got %s", lineNum, respUpdated.LineNumber)
	}

	for _, kind := range []string{"otp", "two_factor", "order_complete", "renewal"} {
		if err := logic.SendTestSMS(&types.SendTestSMSRequest{Mobile: "09121112233", TemplateType: kind}, "admin"); err == nil {
			t.Errorf("reported %s delivery without a key", kind)
		}
	}
	var logCount int64
	svcCtx.DB.Model(&model.AdminActionLog{}).Count(&logCount)
	if logCount != 1 {
		t.Fatalf("unexpected audit count: %d", logCount)
	}
}

func TestSMSKeyPreserved(t *testing.T) {
	svcCtx := setupTestAdminDB(t)
	logic := NewSMSSettingsLogic(context.Background(), svcCtx)
	enabled := false
	for _, value := range []string{"example-test-key", "  ", "••••••••"} {
		if err := logic.UpdateSMSSettings(&types.UpdateSMSSettingsRequest{APIKey: &value, Enabled: &enabled}, "admin"); err != nil {
			t.Fatal(err)
		}
	}
	var setting model.SystemSetting
	if err := svcCtx.DB.Where("key = ?", "smsir_api_key").First(&setting).Error; err != nil || setting.Value != "example-test-key" {
		t.Fatal("key lost", err)
	}
	if err := svcCtx.DB.Where("key = ?", "sms_enabled").First(&model.SystemSetting{}).Error; err != nil {
		t.Fatal(err)
	}
	invalid := "-1"
	if err := logic.UpdateSMSSettings(&types.UpdateSMSSettingsRequest{TemplateOTP: &invalid}, "admin"); err == nil {
		t.Fatal("invalid template accepted")
	}
	if err := svcCtx.DB.Migrator().DropTable(&model.AdminActionLog{}); err != nil {
		t.Fatal(err)
	}
	enabled = true
	if err := logic.UpdateSMSSettings(&types.UpdateSMSSettingsRequest{Enabled: &enabled}, "admin"); err == nil {
		t.Fatal("audit failure ignored")
	}
	var flag model.SystemSetting
	if err := svcCtx.DB.Where("key = ?", "sms_enabled").First(&flag).Error; err != nil || flag.Value != "false" {
		t.Fatal("partial save", err)
	}
}

type smsAdminTransport struct{ t *testing.T }

func (f smsAdminTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Header.Get("X-API-KEY") != "example-test-key" {
		f.t.Fatal("wrong API key")
	}
	data := "0"
	switch r.URL.Path {
	case "/v1/credit":
	case "/v1/line":
		data = "[1234]"
	case "/v1/send/bulk":
		data = `{"packId":"test","messageIds":[5],"cost":1}`
	case "/v1/send/verify":
		var payload smsir.VerifyRequest
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			f.t.Fatal(err)
		}
		if payload.TemplateID == 321 && (len(payload.Parameters) != 1 || payload.Parameters[0].Name != "CODE" || payload.Parameters[0].Value != "57321") {
			f.t.Error("wrong CODE parameter")
		}
		data = `{"messageId":5,"cost":1}`
	default:
		f.t.Fatal("unexpected provider route")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":1,"data":` + data + `}`))}, nil
}
func TestSMSConfiguredGateway(t *testing.T) {
	ctx := setupTestAdminDB(t)
	ctx.SMSIRClient = smsir.NewClientWithTransport(smsAdminTransport{t})
	l := NewSMSSettingsLogic(context.Background(), ctx)
	key, tid := "example-test-key", "321"
	if err := l.UpdateSMSSettings(&types.UpdateSMSSettingsRequest{APIKey: &key, TemplateOTP: &tid}, "admin"); err != nil {
		t.Fatal(err)
	}
	res, err := l.GetSMSSettings()
	if err != nil || res.APIKeyMask != "••••••••" || res.LiveCredit == nil || *res.LiveCredit != 0 || len(res.Lines) != 1 {
		t.Fatal("unexpected gateway settings", err)
	}
	for _, kind := range []string{"otp", "two_factor", "order_complete", "renewal"} {
		if err := l.SendTestSMS(&types.SendTestSMSRequest{Mobile: "09121112233", TemplateType: kind, Parameters: map[string]string{"CODE": "57321"}}, "admin"); err != nil {
			t.Fatal(err)
		}
	}
}
