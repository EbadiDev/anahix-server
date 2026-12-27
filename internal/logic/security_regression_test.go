package logic_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/EbadiDev/anahix-server/internal/config"
	"github.com/EbadiDev/anahix-server/internal/logic/public"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/orm"
	"github.com/google/uuid"
)

func setupSecurityContext(t *testing.T) *svc.ServiceContext {
	t.Helper()
	db, err := orm.InitTestDB()
	if err != nil {
		t.Fatalf("init test db: %v", err)
	}
	cfg := &config.Config{
		JWT:   config.JWTConfig{AccessSecret: "test-jwt-secret", AccessExpireHours: 72},
		Vault: config.VaultConfig{MasterKey: "test-vault-secret-key-32-bytes-long!"},
	}
	svcCtx, err := svc.NewServiceContext(cfg, db)
	if err != nil {
		t.Fatalf("init svc: %v", err)
	}
	return svcCtx
}

func TestOrderDetailHidesInstructionsWithoutTokenAndInvoiceRequiresAuth(t *testing.T) {
	svcCtx := setupSecurityContext(t)
	ctx := context.Background()

	prodID := uuid.New()
	db := svcCtx.DB
	db.Create(&model.Product{
		ID:           prodID,
		TitleFA:      "Test Product",
		Title:        "Test Product",
		Slug:         "test-product-" + uuid.New().String()[:8],
		Category:     "ai_chat",
		DeliveryType: model.DeliveryInstant,
		PriceToman:   100000,
		IsActive:     true,
	})

	orderID := uuid.New()
	orderNo := "ANX-SEC-" + strings.ToUpper(uuid.New().String()[:8])
	accessToken := "secret-order-token-" + uuid.New().String()
	now := time.Now()
	order := model.Order{
		ID:                  orderID,
		OrderNumber:         orderNo,
		AccessToken:         accessToken,
		CustomerPhone:       "09120000077",
		CustomerEmail:       "buyer@example.com",
		Status:              model.OrderPaid,
		DeliveryType:        model.DeliveryInstant,
		SubtotalAmountToman: 100000,
		TotalAmountToman:    100000,
		PaymentMethod:       model.PaymentMethodBalance,
		PaidAt:              &now,
		Items: []model.OrderItem{
			{
				ID:               uuid.New(),
				OrderID:          orderID,
				ProductID:        prodID,
				ProductTitle:     "Test Product",
				ProductSlug:      "slug",
				DeliveryType:     model.DeliveryInstant,
				UnitPriceToman:   100000,
				Quantity:         1,
				SubtotalToman:    100000,
				DeliveredPayload: "TOP-SECRET-LICENSE",
				Instructions:     "TOP-SECRET-LICENSE",
			},
		},
	}
	if err := db.Create(&order).Error; err != nil {
		t.Fatalf("seed order: %v", err)
	}

	orderLogic := public.NewOrderLogic(ctx, svcCtx)

	// Without token: no payload and no instructions.
	detail, err := orderLogic.GetOrderDetail(orderNo, "")
	if err != nil {
		t.Fatalf("get detail: %v", err)
	}
	if len(detail.DeliveredItems) > 0 {
		if detail.DeliveredItems[0].Payload != "" {
			t.Fatalf("payload leaked without token: %q", detail.DeliveredItems[0].Payload)
		}
		if detail.DeliveredItems[0].Instructions != "" {
			t.Fatalf("instructions leaked without token: %q", detail.DeliveredItems[0].Instructions)
		}
	}

	// With token: payload is delivered.
	detailWithToken, err := orderLogic.GetOrderDetail(orderNo, accessToken)
	if err != nil {
		t.Fatalf("get detail with token: %v", err)
	}
	if len(detailWithToken.DeliveredItems) != 1 || detailWithToken.DeliveredItems[0].Payload != "TOP-SECRET-LICENSE" {
		t.Fatalf("expected payload with valid token, got %+v", detailWithToken.DeliveredItems)
	}

	invoiceLogic := public.NewInvoiceLogic(ctx, svcCtx)
	if _, err := invoiceLogic.GetOrderInvoice(orderNo, "", nil, false); err == nil {
		t.Fatal("invoice must require order token or owner auth")
	}
	if _, err := invoiceLogic.GetOrderInvoice(orderNo, accessToken, nil, false); err != nil {
		t.Fatalf("invoice with order token should succeed: %v", err)
	}
}

func TestPayPingCallbackRequiresTokenAndCancelsOnlyOwnOrder(t *testing.T) {
	svcCtx := setupSecurityContext(t)
	ctx := context.Background()
	db := svcCtx.DB

	inv := model.InventoryItem{
		ID:               uuid.New(),
		ProductID:        uuid.New(),
		PayloadEncrypted: "enc",
		Status:           model.InventoryAvailable,
	}
	db.Create(&inv)

	orderID := uuid.New()
	orderNo := "ANX-PP-" + strings.ToUpper(uuid.New().String()[:8])
	accessToken := "pp-token-" + uuid.New().String()
	order := model.Order{
		ID:               orderID,
		OrderNumber:      orderNo,
		AccessToken:      accessToken,
		CustomerPhone:    "09120000088",
		Status:           model.OrderPendingPayment,
		DeliveryType:     model.DeliveryInstant,
		TotalAmountToman: 100000,
		PaymentMethod:    model.PaymentMethodPayping,
		ExpiresAt:        time.Now().Add(20 * time.Minute),
		Items: []model.OrderItem{
			{
				ID:              uuid.New(),
				OrderID:         orderID,
				ProductID:       inv.ProductID,
				InventoryItemID: &inv.ID,
				ProductTitle:    "Test",
				ProductSlug:     "test",
				DeliveryType:    model.DeliveryInstant,
				UnitPriceToman:  100000,
				Quantity:        1,
				SubtotalToman:   100000,
			},
		},
	}
	db.Create(&order)
	db.Model(&model.InventoryItem{}).Where("id = ?", inv.ID).
		Updates(map[string]interface{}{"status": model.InventoryReserved, "reserved_order_id": orderID})

	logic := public.NewOrderLogic(ctx, svcCtx)

	// No token -> rejected, order remains pending.
	if _, _, err := logic.VerifyPayPingCallback(&types.PayPingCallbackRequest{
		ClientRefID: orderNo,
		Status:      "cancelled",
	}); err == nil {
		t.Fatal("callback without order token must be rejected")
	}
	var reloaded model.Order
	db.First(&reloaded, "id = ?", orderID)
	if reloaded.Status != model.OrderPendingPayment {
		t.Fatalf("order must remain pending, got %s", reloaded.Status)
	}

	// Wrong token -> rejected.
	if _, _, err := logic.VerifyPayPingCallback(&types.PayPingCallbackRequest{
		ClientRefID: orderNo,
		Token:       "wrong-token",
		RefID:       "0",
	}); err == nil {
		t.Fatal("callback with wrong order token must be rejected")
	}

	// Valid token + cancel -> cancelled and reservation released.
	if _, _, err := logic.VerifyPayPingCallback(&types.PayPingCallbackRequest{
		ClientRefID: orderNo,
		Token:       accessToken,
		Status:      "cancelled",
	}); err == nil {
		t.Fatal("expected cancellation error result")
	}
	db.First(&reloaded, "id = ?", orderID)
	if reloaded.Status != model.OrderCancelled {
		t.Fatalf("expected cancelled order, got %s", reloaded.Status)
	}
	var invReloaded model.InventoryItem
	db.First(&invReloaded, "id = ?", inv.ID)
	if invReloaded.Status != model.InventoryAvailable || invReloaded.ReservedOrderID != nil {
		t.Fatalf("reservation must be released, got status=%s reserved=%v", invReloaded.Status, invReloaded.ReservedOrderID)
	}
}

func TestVirtualNumberOwnershipAndTimeoutRefundIsIdempotent(t *testing.T) {
	svcCtx := setupSecurityContext(t)
	ctx := context.Background()
	db := svcCtx.DB

	owner := model.Customer{ID: uuid.New(), Phone: "09120000101", IsActive: true, BalanceToman: 0}
	other := model.Customer{ID: uuid.New(), Phone: "09120000102", IsActive: true, BalanceToman: 0}
	db.Create(&owner)
	db.Create(&other)

	vnOrderID := uuid.New()
	vnOrder := model.VirtualNumberOrder{
		ID:            vnOrderID,
		OrderNo:       "VNUM-" + uuid.New().String(),
		Phone:         "+447900000001",
		Country:       "england",
		Service:       "telegram",
		ServiceNameFA: "تلگرام",
		PriceToman:    50000,
		Status:        model.VNumStatusPending,
		CustomerPhone: owner.Phone,
		CustomerID:    &owner.ID,
		ExpiresAt:     time.Now().Add(-time.Minute),
	}
	db.Create(&vnOrder)

	logic := public.NewVirtualNumberLogic(ctx, svcCtx)

	// Other customer cannot read the order/SMS code.
	if _, err := logic.GetOrderDetail(vnOrder.OrderNo, other.ID.String()); err == nil {
		t.Fatal("virtual-number detail must enforce ownership")
	}

	// CreateOrder without authenticated identity must fail.
	if _, err := logic.CreateOrder(&types.BuyVirtualNumberRequest{
		Country:       "england",
		Service:       "telegram",
		CustomerPhone: owner.Phone,
	}); err == nil {
		t.Fatal("CreateOrder must require an authenticated customer id")
	}

	// Expired pending order is transitioned to TIMEOUT and refunded once.
	detail, err := logic.GetOrderDetail(vnOrder.OrderNo, owner.ID.String())
	if err != nil {
		t.Fatalf("owner detail failed: %v", err)
	}
	if detail.Status != string(model.VNumStatusTimeout) {
		t.Fatalf("expected TIMEOUT status, got %s", detail.Status)
	}
	var ownerAfter model.Customer
	db.First(&ownerAfter, "id = ?", owner.ID)
	if ownerAfter.BalanceToman != 50000 {
		t.Fatalf("expected refund 50000, got %d", ownerAfter.BalanceToman)
	}

	// Second call must not refund again.
	if _, err := logic.GetOrderDetail(vnOrder.OrderNo, owner.ID.String()); err != nil {
		t.Fatalf("second owner detail failed: %v", err)
	}
	db.First(&ownerAfter, "id = ?", owner.ID)
	if ownerAfter.BalanceToman != 50000 {
		t.Fatalf("refund must be idempotent, balance is %d", ownerAfter.BalanceToman)
	}
}

func TestOrderNumberHasHighEntropySuffix(t *testing.T) {
	svcCtx := setupSecurityContext(t)
	ctx := context.Background()
	db := svcCtx.DB

	prod := model.Product{
		ID:           uuid.New(),
		TitleFA:      "Entropy Product",
		Title:        "Entropy",
		Slug:         "entropy-" + uuid.New().String()[:8],
		Category:     "ai_chat",
		DeliveryType: model.DeliveryManualTimed,
		PriceToman:   100000,
		IsActive:     true,
		StockMode:    "always_in_stock",
	}
	db.Create(&prod)

	custEntropy := model.Customer{ID: uuid.New(), Phone: "09120000103", IsActive: true, BalanceToman: 500000}
	db.Create(&custEntropy)
	if err := svcCtx.DB.Create(&model.Payment{Id: -1, Platform: model.PlatformBalance, Name: "wallet", Enable: true, DisplayMode: "active"}).Error; err != nil {
		t.Fatal(err)
	}
	orderLogic := public.NewOrderLogic(ctx, svcCtx)
	resp, err := orderLogic.CreateOrder(&types.CreateOrderRequest{
		ProductID:      prod.ID.String(),
		CustomerPhone:  custEntropy.Phone,
		AuthCustomerID: &custEntropy.ID,
		PaymentMethod:  "balance",
	})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	parts := strings.Split(resp.OrderNumber, "-")
	if len(parts) != 3 || len(parts[2]) != 12 {
		t.Fatalf("expected high-entropy 12-hex suffix order number, got %q", resp.OrderNumber)
	}
}
