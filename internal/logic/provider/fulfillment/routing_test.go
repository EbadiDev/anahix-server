package fulfillment

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type fakeRoutingAdapter struct {
	key       string
	failCalls int
	lastReq   ProviderOrderRequest
}

func (f *fakeRoutingAdapter) GetProviderKey() string    { return f.key }
func (f *fakeRoutingAdapter) GetProviderNameFA() string { return f.key }
func (f *fakeRoutingAdapter) GetDefaultBaseURL() string { return "http://example.test" }
func (f *fakeRoutingAdapter) GetBalance(*http.Client, ProviderConfig) (*ProviderBalanceDTO, error) {
	return &ProviderBalanceDTO{ProviderKey: f.key}, nil
}
func (f *fakeRoutingAdapter) GetCatalog(*http.Client, ProviderConfig) ([]ProviderProductDTO, error) {
	return nil, nil
}
func (f *fakeRoutingAdapter) CreateOrder(_ *http.Client, _ ProviderConfig, req ProviderOrderRequest) (*ProviderOrderResultDTO, error) {
	f.lastReq = req
	if f.failCalls > 0 {
		f.failCalls--
		return nil, errors.New("out of stock")
	}
	return &ProviderOrderResultDTO{
		Success: true, ProviderKey: f.key, OrderID: "EXT-1",
		DeliveredPayload: "CODE-1", PayloadType: "license_code", UnitCostUSD: 1.0, TotalCostUSD: 2.0,
	}, nil
}

func TestFulfillWithRoutingFailsOverAndArchivesAttempts(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&model.SupplierSource{}, &model.ProductSourceBinding{}, &model.SupplierOrderAttempt{}, &model.Product{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	src1 := model.SupplierSource{Key: "src1", Adapter: "src1", APIKey: "k1", Enabled: true, Priority: 1, MarginPercent: 20}
	src2 := model.SupplierSource{Key: "src2", Adapter: "src2", APIKey: "k2", Enabled: true, Priority: 2, MarginPercent: 20}
	db.Create(&src1)
	db.Create(&src2)

	product := model.Product{ID: uuid.New(), Title: "Test", TitleFA: "Test", Slug: "test-" + uuid.New().String()[:6], Category: model.CategoryAIAccount, DeliveryType: model.DeliveryInstant, DeliveryStrategy: "third_party_instant", PriceToman: 100000, IsActive: true}
	db.Create(&product)
	db.Create(&model.ProductSourceBinding{ProductID: product.ID, SourceKey: "src1", ExternalID: "p1", Priority: 1, Enabled: true, LastStock: 5, LastCostUSD: 1.0})
	db.Create(&model.ProductSourceBinding{ProductID: product.ID, SourceKey: "src2", ExternalID: "p2", Priority: 2, Enabled: true, LastStock: 5, LastCostUSD: 1.2})

	m := NewManager()
	a1 := &fakeRoutingAdapter{key: "src1", failCalls: 1}
	a2 := &fakeRoutingAdapter{key: "src2"}
	m.RegisterAdapter(a1)
	m.RegisterAdapter(a2)

	res, used, err := m.FulfillWithRouting(db, product, "", "", 0, ProviderOrderRequest{
		Quantity: 2, IdempotencyKey: "order_item", OrderID: product.ID.String(),
	})
	if err != nil {
		t.Fatalf("expected failover success, got error: %v", err)
	}
	if used != "src2" || !res.Success || res.DeliveredPayload != "CODE-1" {
		t.Fatalf("unexpected routing result: used=%s res=%+v", used, res)
	}
	if a2.lastReq.ProductID != "p2" || a2.lastReq.Quantity != 2 {
		t.Fatalf("second supplier should receive mapped product/quantity, got %+v", a2.lastReq)
	}

	var attempts []model.SupplierOrderAttempt
	db.Where("client_order_id = ?", "order_item").Order("created_at asc").Find(&attempts)
	if len(attempts) != 2 {
		t.Fatalf("expected 2 archived attempts, got %d", len(attempts))
	}
	if attempts[0].Status != "failed" || attempts[1].Status != "success" {
		t.Fatalf("unexpected attempt statuses: %s, %s", attempts[0].Status, attempts[1].Status)
	}
	_ = time.Now()
}
