package integration

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EbadiDev/anahix-server/internal/config"
	"github.com/EbadiDev/anahix-server/internal/logic/admin"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openPostgresTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN not set; skipping PostgreSQL integration tests")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("connect postgres: %v", err)
	}
	if err := db.AutoMigrate(
		&model.Customer{},
		&model.Product{},
		&model.InventoryItem{},
		&model.Order{},
		&model.OrderItem{},
		&model.Transaction{},
		&model.AdminActionLog{},
		&model.SystemSetting{},
	); err != nil {
		t.Fatalf("migrate postgres: %v", err)
	}
	return db
}

func TestPostgresConcurrentOrderRefundIsExactlyOnce(t *testing.T) {
	db := openPostgresTestDB(t)
	cfg := &config.Config{
		Vault: config.VaultConfig{MasterKey: "postgres-integration-test-vault-key-32chars"},
	}
	svcCtx, err := svc.NewServiceContext(cfg, db)
	if err != nil {
		t.Fatalf("svc context: %v", err)
	}

	cust := model.Customer{
		ID:           uuid.New(),
		Phone:        "09" + uuid.New().String()[:9],
		IsActive:     true,
		BalanceToman: 0,
	}
	cust.Phone = "0912" + uuid.New().String()[:7]
	if err := db.Create(&cust).Error; err != nil {
		t.Fatalf("create customer: %v", err)
	}
	orderID := uuid.New()
	order := model.Order{
		ID:               orderID,
		OrderNumber:      "ANX-PG-" + uuid.New().String(),
		AccessToken:      "token-" + uuid.New().String(),
		CustomerID:       &cust.ID,
		CustomerPhone:    cust.Phone,
		Status:           model.OrderPaid,
		DeliveryType:     model.DeliveryInstant,
		TotalAmountToman: 175000,
		PaymentMethod:    model.PaymentMethodBalance,
	}
	if err := db.Create(&order).Error; err != nil {
		t.Fatalf("create order: %v", err)
	}

	desk := admin.NewOrderDeskLogic(context.Background(), svcCtx)
	req := &types.AdminUpdateOrderStatusRequest{Status: model.OrderRefunded, RefundToWallet: true}

	const goroutines = 8
	var wg sync.WaitGroup
	var successes int32
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := desk.UpdateOrderStatus(orderID.String(), req, "pg-tester"); err == nil {
				atomic.AddInt32(&successes, 1)
			}
		}()
	}
	wg.Wait()

	if successes != 1 {
		t.Fatalf("expected exactly 1 successful refund transition, got %d", successes)
	}

	time.Sleep(50 * time.Millisecond)
	var refreshed model.Customer
	if err := db.First(&refreshed, "id = ?", cust.ID).Error; err != nil {
		t.Fatalf("reload customer: %v", err)
	}
	if refreshed.BalanceToman != 175000 {
		t.Fatalf("expected balance credited exactly once (175000), got %d", refreshed.BalanceToman)
	}

	var refundCount int64
	if err := db.Model(&model.Transaction{}).
		Where("order_id = ? AND order_type = ?", orderID, model.TxTypeRefund).
		Count(&refundCount).Error; err != nil {
		t.Fatalf("count refund tx: %v", err)
	}
	if refundCount != 1 {
		t.Fatalf("expected exactly 1 refund transaction, got %d", refundCount)
	}
}
