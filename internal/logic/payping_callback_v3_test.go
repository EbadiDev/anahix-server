package logic_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/EbadiDev/anahix-server/internal/config"
	"github.com/EbadiDev/anahix-server/internal/logic/public"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestPayPingV3CallbackVerifiesAndMarksPaid(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(
		&model.Customer{}, &model.Product{}, &model.InventoryItem{}, &model.Order{},
		&model.OrderItem{}, &model.Transaction{}, &model.AdminActionLog{}, &model.SystemSetting{}, &model.Payment{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	cfg := &config.Config{
		JWT:   config.JWTConfig{AccessSecret: "test-jwt", AccessExpireHours: 24},
		Vault: config.VaultConfig{MasterKey: "payping-v3-test-vault-key-32-chars!"},
	}
	svcCtx, err := svc.NewServiceContext(cfg, db)
	if err != nil {
		t.Fatalf("svc: %v", err)
	}

	orderNo := "ANX-V3-" + uuid.New().String()[:8]
	var verifyCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v3/pay/verify" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		verifyCalls++
		if verifyCalls == 1 {
			w.WriteHeader(409)
			return
		}
		ref := orderNo
		if verifyCalls == 2 {
			ref = "different"
		}
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["paymentCode"] != "PP-CODE-1" || body["paymentRefId"] != float64(98765) {
			t.Errorf("unexpected verify body: %+v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"amount": 150000, "cardNumber": "6037****1234", "cardHashPan": "hash",
			"clientRefId": ref, "paymentRefId": 98765, "code": "PP-CODE-1",
		})
	}))
	defer srv.Close()

	gw := model.Payment{
		Name:        "PayPing V3 Test",
		NameFA:      "پی‌پینگ",
		Platform:    model.PlatformPayPing,
		Config:      fmt.Sprintf(`{"token":"pp-token","endpoint":%q}`, srv.URL),
		Enable:      true,
		DisplayMode: "active",
	}
	if err := db.Create(&gw).Error; err != nil {
		t.Fatalf("create gateway: %v", err)
	}

	orderID := uuid.New()
	accessToken := "v3-token-" + uuid.New().String()
	order := model.Order{
		ID:                  orderID,
		OrderNumber:         orderNo,
		AccessToken:         accessToken,
		PaymentAuthority:    "PP-CODE-1",
		CustomerPhone:       "09121112233",
		Status:              model.OrderPendingPayment,
		DeliveryType:        model.DeliveryManualTimed,
		SubtotalAmountToman: 150000,
		TotalAmountToman:    150000,
		PaymentMethod:       model.PaymentMethodPayping,
		ExpiresAt:           time.Now().Add(20 * time.Minute),
		Items: []model.OrderItem{
			{
				ID:             uuid.New(),
				OrderID:        orderID,
				ProductID:      uuid.New(),
				ProductTitle:   "Manual Product",
				ProductSlug:    "manual",
				DeliveryType:   model.DeliveryManualTimed,
				UnitPriceToman: 150000,
				Quantity:       1,
				SubtotalToman:  150000,
			},
		},
	}
	if err := db.Create(&order).Error; err != nil {
		t.Fatalf("create order: %v", err)
	}

	logic := public.NewOrderLogic(context.Background(), svcCtx)
	req := &types.PayPingCallbackRequest{
		ClientRefID:  orderNo,
		Token:        accessToken,
		PaymentCode:  "PP-CODE-1",
		PaymentRefID: 98765,
		Amount:       150000,
		Status:       "1",
	}
	for i := 0; i < 2; i++ {
		_, _, e := logic.VerifyPayPingCallback(req)
		var pending model.Order
		if e == nil || db.First(&pending, "id = ?", orderID).Error != nil || pending.PaidAt != nil || pending.Status != model.OrderPendingPayment {
			t.Fatal("unexpected approval")
		}
	}
	detail, gotNo, err := logic.VerifyPayPingCallback(req)
	if err != nil {
		t.Fatalf("v3 callback failed: %v", err)
	}
	if gotNo != orderNo || detail == nil {
		t.Fatalf("unexpected detail response: no=%s detail=%v", gotNo, detail)
	}
	if _, _, e := logic.VerifyPayPingCallback(req); e != nil {
		t.Fatal(e)
	}
	if verifyCalls != 3 {
		t.Fatalf("expected three verify calls, got %d", verifyCalls)
	}

	var reloaded model.Order
	db.First(&reloaded, "id = ?", orderID)
	if reloaded.Status != model.OrderInQueue || reloaded.PaymentRefID != "98765" || reloaded.PaidAt == nil {
		t.Fatalf("unexpected order state: status=%s ref=%s paid_at=%v", reloaded.Status, reloaded.PaymentRefID, reloaded.PaidAt)
	}
	if reloaded.OperatorNotes == "" {
		t.Fatalf("expected card note saved")
	}

	// Amount mismatch must not mark another order paid.
	order2ID := uuid.New()
	order2 := model.Order{
		ID: order2ID, OrderNumber: "ANX-V3-" + uuid.New().String()[:8], AccessToken: "tok-" + uuid.New().String(),
		PaymentAuthority: "PP-CODE-2", CustomerPhone: "09121112234", Status: model.OrderPendingPayment,
		DeliveryType: model.DeliveryManualTimed, TotalAmountToman: 200000, PaymentMethod: model.PaymentMethodPayping,
	}
	db.Create(&order2)
	if _, _, err := logic.VerifyPayPingCallback(&types.PayPingCallbackRequest{
		ClientRefID: order2.OrderNumber, Token: order2.AccessToken, PaymentCode: "PP-CODE-2",
		PaymentRefID: 1, Amount: 100, Status: "1",
	}); err == nil {
		t.Fatal("expected amount mismatch rejection")
	}
	var reloaded2 model.Order
	db.First(&reloaded2, "id = ?", order2ID)
	if reloaded2.Status != model.OrderPendingPayment {
		t.Fatalf("amount mismatch must leave order pending, got %s", reloaded2.Status)
	}
}
