package logic_test

import (
	"context"
	"testing"
	"time"

	"github.com/EbadiDev/anahix-server/internal/logic/admin"
	"github.com/EbadiDev/anahix-server/internal/logic/public"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/google/uuid"
)

func TestExpireStaleOrdersAndVirtualNumbers(t *testing.T) {
	svcCtx := setupSecurityContext(t)
	ctx := context.Background()
	db := svcCtx.DB

	// ---- Order expiry & inventory release ----
	prodID := uuid.New()
	db.Create(&model.Product{
		ID:           prodID,
		TitleFA:      "Reaper Product",
		Title:        "Reaper",
		Slug:         "reaper-" + uuid.New().String()[:8],
		Category:     "ai_chat",
		DeliveryType: model.DeliveryInstant,
		PriceToman:   100000,
		IsActive:     true,
	})
	invID := uuid.New()
	orderID := uuid.New()
	orderNo := "ANX-REAP-" + uuid.New().String()[:8]
	db.Create(&model.InventoryItem{
		ID:               invID,
		ProductID:        prodID,
		PayloadEncrypted: "enc",
		Status:           model.InventoryReserved,
		ReservedOrderID:  &orderID,
		ReservedUntil:    ptrTime(time.Now().Add(-time.Minute)),
	})
	if err := db.Create(&model.Order{
		ID:               orderID,
		OrderNumber:      orderNo,
		AccessToken:      "tok-" + uuid.New().String(),
		CustomerPhone:    "09120000201",
		Status:           model.OrderPendingPayment,
		DeliveryType:     model.DeliveryInstant,
		TotalAmountToman: 100000,
		PaymentMethod:    model.PaymentMethodZarinpal,
		ExpiresAt:        time.Now().Add(-time.Minute),
		Items: []model.OrderItem{
			{
				ID:              uuid.New(),
				OrderID:         orderID,
				ProductID:       prodID,
				InventoryItemID: &invID,
				ProductTitle:    "Reaper Product",
				ProductSlug:     "reaper",
				DeliveryType:    model.DeliveryInstant,
				UnitPriceToman:  100000,
				Quantity:        1,
				SubtotalToman:   100000,
			},
		},
	}).Error; err != nil {
		t.Fatalf("seed order: %v", err)
	}

	orderLogic := public.NewOrderLogic(ctx, svcCtx)
	expired, err := orderLogic.ExpireStaleOrders(100)
	if err != nil || expired < 1 {
		t.Fatalf("expected expired orders >=1, got n=%d err=%v", expired, err)
	}
	var reloadedOrder model.Order
	db.First(&reloadedOrder, "id = ?", orderID)
	if reloadedOrder.Status != model.OrderExpired {
		t.Fatalf("expected expired order status, got %s", reloadedOrder.Status)
	}
	var reloadedInv model.InventoryItem
	db.First(&reloadedInv, "id = ?", invID)
	if reloadedInv.Status != model.InventoryAvailable || reloadedInv.ReservedOrderID != nil {
		t.Fatalf("expected inventory reservation released, got status=%s reserved=%v", reloadedInv.Status, reloadedInv.ReservedOrderID)
	}

	// ---- Virtual-number expiry & refund ----
	customer := model.Customer{ID: uuid.New(), Phone: "09120000202", IsActive: true, BalanceToman: 0}
	db.Create(&customer)
	vnOrder := model.VirtualNumberOrder{
		ID:            uuid.New(),
		OrderNo:       "VNUM-REAP-" + uuid.New().String(),
		Phone:         "+447900000099",
		Country:       "england",
		Service:       "telegram",
		ServiceNameFA: "تلگرام",
		PriceToman:    65000,
		Status:        model.VNumStatusPending,
		CustomerPhone: customer.Phone,
		CustomerID:    &customer.ID,
		ExpiresAt:     time.Now().Add(-time.Minute),
	}
	db.Create(&vnOrder)

	vnLogic := public.NewVirtualNumberLogic(ctx, svcCtx)
	expiredVN, err := vnLogic.ExpireStaleOrders(100)
	if err != nil || expiredVN < 1 {
		t.Fatalf("expected expired virtual numbers >=1, got n=%d err=%v", expiredVN, err)
	}
	var reloadedVN model.VirtualNumberOrder
	db.First(&reloadedVN, "id = ?", vnOrder.ID)
	if reloadedVN.Status != model.VNumStatusTimeout {
		t.Fatalf("expected timeout status, got %s", reloadedVN.Status)
	}
	var refreshed model.Customer
	db.First(&refreshed, "id = ?", customer.ID)
	if refreshed.BalanceToman != 65000 {
		t.Fatalf("expected refund 65000, got %d", refreshed.BalanceToman)
	}
}

func TestUpdateOrderStatusRefundIsAtomicAndSingle(t *testing.T) {
	svcCtx := setupSecurityContext(t)
	ctx := context.Background()
	db := svcCtx.DB

	cust := model.Customer{ID: uuid.New(), Phone: "09120000203", IsActive: true, BalanceToman: 0}
	db.Create(&cust)
	orderID := uuid.New()
	if err := db.Create(&model.Order{
		ID:               orderID,
		OrderNumber:      "ANX-REF-" + uuid.New().String()[:8],
		AccessToken:      "tok-" + uuid.New().String(),
		CustomerID:       &cust.ID,
		CustomerPhone:    cust.Phone,
		Status:           model.OrderPaid,
		DeliveryType:     model.DeliveryInstant,
		TotalAmountToman: 120000,
		PaymentMethod:    model.PaymentMethodBalance,
	}).Error; err != nil {
		t.Fatalf("seed refund order: %v", err)
	}

	desk := admin.NewOrderDeskLogic(ctx, svcCtx)
	req := &types.AdminUpdateOrderStatusRequest{Status: model.OrderRefunded, RefundToWallet: true}
	if err := desk.UpdateOrderStatus(orderID.String(), req, "tester"); err != nil {
		t.Fatalf("first refund failed: %v", err)
	}
	var after model.Customer
	db.First(&after, "id = ?", cust.ID)
	if after.BalanceToman != 120000 {
		t.Fatalf("expected 120000 balance, got %d", after.BalanceToman)
	}

	// Second refund attempt must fail and not credit again.
	if err := desk.UpdateOrderStatus(orderID.String(), req, "tester"); err == nil {
		t.Fatal("second refund attempt must fail")
	}
	db.First(&after, "id = ?", cust.ID)
	if after.BalanceToman != 120000 {
		t.Fatalf("balance must not change after duplicate refund, got %d", after.BalanceToman)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
