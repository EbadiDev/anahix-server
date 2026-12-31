package admin

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/EbadiDev/anahix-server/internal/logic/provider/fulfillment"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/types"
)

func newSupplierTestLogic(t *testing.T) *DeliveryEngineLogic {
	t.Helper()
	ctx := setupTestAdminDB(t)
	ctx.FulfillmentManager = fulfillment.NewManager()
	if err := ctx.DB.AutoMigrate(&model.SupplierSource{}, &model.SupplierProduct{}); err != nil {
		t.Fatal(err)
	}
	return NewDeliveryEngineLogic(context.Background(), ctx)
}

func TestSupplierCatalogSnapshot(t *testing.T) {
	l := newSupplierTestLogic(t)
	db := l.svcCtx.DB
	source := model.SupplierSource{Key: "a", Adapter: "a"}
	if err := db.Create(&source).Error; err != nil {
		t.Fatal(err)
	}
	items := make([]fulfillment.ProviderProductDTO, 769)
	for i := range items {
		items[i] = fulfillment.ProviderProductDTO{ID: fmt.Sprint(i), Stock: 5, PriceUSD: 10, Currency: "USD"}
	}
	if err := l.upsertSupplierProducts("a", items); err != nil {
		t.Fatal(err)
	}
	if err := l.upsertSupplierProducts("b", items[:1]); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Model(&model.SupplierProduct{}).Where("source_key = ? AND is_active = ?", "a", true).Count(&count).Error; err != nil || count != 769 {
		t.Fatalf("active rows %d: %v", count, err)
	}
	var before model.SupplierProduct
	if err := db.Where("source_key = ? AND external_id = ?", "a", "0").First(&before).Error; err != nil {
		t.Fatal(err)
	}
	items[0].Currency = "IDR"
	items[0].CanBuyIDR = 81
	items[0].Stock = 0
	items[0].PriceUSD = 7
	if err := l.upsertSupplierProducts("a", append(items[:768:768], items[0])); err != nil {
		t.Fatal(err)
	}
	var after model.SupplierProduct
	if err := db.First(&after, "id = ?", before.ID).Error; err != nil || after.CanBuyIDR != 81 || after.CostCurrency != "IDR" || after.Stock != 0 || after.CostUSD != 7 || !after.IsActive {
		t.Fatalf("snapshot update failed: %+v %v", after, err)
	}
	var src model.SupplierSource
	if err := db.First(&src, "id = ?", source.ID).Error; err != nil || src.LastSyncAt == nil {
		t.Fatal("missing sync timestamp", err)
	}
	if err := db.Exec("CREATE TRIGGER reject_late_batch BEFORE INSERT ON supplier_products WHEN NEW.external_id = '768' BEGIN SELECT RAISE(ABORT, 'late failure'); END").Error; err != nil {
		t.Fatal(err)
	}
	items[0].PriceUSD = 18
	if err := l.upsertSupplierProducts("a", items); err == nil {
		t.Fatal("lost batch error")
	}
	var rollback model.SupplierProduct
	if err := db.First(&rollback, "id = ?", before.ID).Error; err != nil || rollback.CostUSD != 7 {
		t.Fatal("partial update committed", err)
	}
	var current model.SupplierSource
	if err := db.First(&current, "id = ?", source.ID).Error; err != nil || current.LastSyncAt == nil || !src.LastSyncAt.Equal(*current.LastSyncAt) {
		t.Fatal("partial sync timestamp", err)
	}
	if err := db.Model(&model.SupplierProduct{}).Where("source_key = ? AND is_active = ?", "a", true).Count(&count).Error; err != nil || count != 768 {
		t.Fatalf("missing products not deactivated: %d %v", count, err)
	}
	if err := l.upsertSupplierProducts("a", nil); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.SupplierProduct{}).Where("is_active = ?", true).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("scope leaked across providers: %d %v", count, err)
	}
}

type adminBalanceAdapter struct {
	fulfillment.InsightXAdapter
	calls int
}

func (a *adminBalanceAdapter) GetBalance(c *http.Client, cfg fulfillment.ProviderConfig) (*fulfillment.ProviderBalanceDTO, error) {
	a.calls++
	if c.Timeout <= 0 || cfg.APIKey != "test-api-key-only" {
		return nil, fmt.Errorf("unexpected config")
	}
	return &fulfillment.ProviderBalanceDTO{BalanceUSD: 27}, nil
}

func TestProviderSettingsUseCachedBalance(t *testing.T) {
	l := newSupplierTestLogic(t)
	a := &adminBalanceAdapter{}
	l.svcCtx.FulfillmentManager.RegisterAdapter(a)
	key := fulfillment.ProviderInsightX
	for _, v := range []string{"test-api-key-only", "test••••••••only", "  ", "********"} {
		if err := l.UpdateBotProviderSettings(&types.UpdateBotProviderSettingsRequest{Key: key, APIKey: v}); err != nil {
			t.Fatal(err)
		}
	}
	providers, err := l.ListBotProviderSettings()
	if err != nil || len(providers) == 0 || a.calls != 0 {
		t.Fatal("list contacted live provider or failed", err)
	}
	if _, err := l.TestBotProviderConnection(&types.TestBotProviderConnectionRequest{Key: key, BaseURL: "https://new.example.test"}); err == nil || a.calls != 0 {
		t.Fatal("stored key used with changed URL")
	}
	if err := l.UpdateBotProviderSettings(&types.UpdateBotProviderSettingsRequest{Key: key, BaseURL: "http://example.test", APIKey: "new-test-key"}); err == nil {
		t.Fatal("insecure URL accepted")
	}
	if err := l.UpdateBotProviderSettings(&types.UpdateBotProviderSettingsRequest{Key: key, BaseURL: "https://example.test", APIKey: "test••••••••only"}); err == nil {
		t.Fatal("changed URL reused masked key")
	}
	result, err := l.TestBotProviderConnection(&types.TestBotProviderConnectionRequest{Key: key, APIKey: "test••••••••only"})
	if err != nil || !result.Success || a.calls != 1 {
		t.Fatal("explicit test did not reuse saved key and bounded client", err)
	}
	instant, err := l.GetInstantDeliverySettings()
	if err != nil || instant.BalanceUSDT != 27 || a.calls != 1 {
		t.Fatal("instant settings ignored saved balance", err)
	}
	providers, err = l.ListBotProviderSettings()
	if err != nil || a.calls != 1 {
		t.Fatal("list probed live balance", err)
	}
	for _, p := range providers {
		if p.Key == key {
			if !p.IsConnected || p.BalanceUSD != 27 || p.APIKeyMasked == "test-api-key-only" {
				t.Fatal("missing cached status or unmasked key")
			}
			return
		}
	}
	t.Fatal("provider missing")
}

func TestCreditCatalogPrice(t *testing.T) {
	l := newSupplierTestLogic(t)
	items := []fulfillment.ProviderProductDTO{{ID: "10", Currency: "CREDITS", PriceCredits: 12.5}}
	if err := l.upsertSupplierProducts(fulfillment.ProviderPixVerify, items); err != nil {
		t.Fatal(err)
	}
	var row model.SupplierProduct
	if err := l.svcCtx.DB.Where("source_key = ?", fulfillment.ProviderPixVerify).First(&row).Error; err != nil || row.CostAmount != 12.5 || row.CostUSD != 0 || !row.IsActive {
		t.Fatalf("credit snapshot: %v", err)
	}
}

func TestRepairLegacySupplierAddresses(t *testing.T) {
	l := newSupplierTestLogic(t)
	db := l.svcCtx.DB
	def, _ := fulfillment.ProviderDefinition(fulfillment.ProviderJeroAccounts)
	bad := def.DefaultURL[:14] + def.DefaultURL + def.DefaultURL[14:]
	for key, base := range map[string]string{"jero": bad, "stackvault": "https://custom.example/api", "zentivo": "https://retired.example/api"} {
		if err := db.Create(&model.SupplierSource{Key: key, Adapter: key, BaseURL: base}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := fulfillment.EnsureDefaultSources(db); err != nil {
			t.Fatal(err)
		}
	}
	for key, want := range map[string]string{"jero": def.DefaultURL, "stackvault": "https://custom.example/api"} {
		cfg, err := fulfillment.LoadProviderConfig(db, key)
		if err != nil || cfg.BaseURL != want {
			t.Fatalf("unexpected base for %s: %v", key, err)
		}
	}
	var count int64
	if err := db.Model(&model.SupplierSource{}).Where(map[string]any{"key": "zentivo"}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("retired source visible")
	}
}

func TestProviderSettingsSnapshotCounts(t *testing.T) {
	l := newSupplierTestLogic(t)
	key := fulfillment.ProviderInsightX
	if err := l.UpdateBotProviderSettings(&types.UpdateBotProviderSettingsRequest{Key: key, APIKey: "test-api-key-only"}); err != nil {
		t.Fatal(err)
	}
	read := func() *int64 {
		t.Helper()
		settings, err := l.ListBotProviderSettings()
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range settings {
			if item.Key == key {
				return item.CatalogCount
			}
		}
		t.Fatal("missing provider")
		return nil
	}
	if read() != nil {
		t.Fatal("a never synced catalog must not appear empty")
	}
	items := []fulfillment.ProviderProductDTO{{ID: "1"}, {ID: "2"}}
	if err := l.upsertSupplierProducts("other", items); err != nil {
		t.Fatal(err)
	}
	for n := len(items); n >= 0; n-- {
		if err := l.upsertSupplierProducts(key, items[:n]); err != nil {
			t.Fatal(err)
		}
		if got := read(); got == nil || *got != int64(n) {
			t.Fatalf("expected %d active items", n)
		}
	}
}
