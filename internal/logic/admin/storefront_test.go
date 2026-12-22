package admin

import (
	"context"
	"github.com/EbadiDev/anahix-server/internal/logic/public"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"testing"
)

func TestStorefrontPersistence(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(&model.Product{}); err != nil {
		t.Fatal(err)
	}
	logic := NewProductAdminLogic(context.Background(), &svc.ServiceContext{DB: db})
	other, err := logic.CreateProduct(&model.Product{Slug: "other"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := logic.CreateProduct(&model.Product{Slug: "one", IsActive: true, StockMode: "always_in_stock", PlansJSON: `[{"id":"monthly","price_toman":1000,"external_provider":"internal","base_cost_usd":42}]`, Storefront: &model.StorefrontOptions{RelatedIDs: []uuid.UUID{other.ID}, Suppliers: []string{" One ", "Two"}}})
	if err != nil {
		t.Fatal(err)
	}
	catalog := public.NewCatalogLogic(context.Background(), &svc.ServiceContext{DB: db})
	list, err := catalog.ListProducts("one", 1, 50)
	if err != nil || len(list) != 1 || list[0].Storefront == nil || len(list[0].CatalogPlans) != 1 || list[0].CatalogPlans[0].BaseCostUSD != 0 || list[0].CatalogPlans[0].ExternalProvider != "" {
		t.Fatalf("catalog mismatch %v %v", err, list)
	}
	detail, err := catalog.GetProductDetail("one")
	if err != nil || detail.Storefront == nil || detail.Storefront.RelatedIDs[0] != other.ID {
		t.Fatal("detail", err)
	}
	for _, bad := range []*model.StorefrontOptions{{RelatedIDs: []uuid.UUID{p.ID}}, {RelatedIDs: []uuid.UUID{uuid.New()}}, {RelatedIDs: []uuid.UUID{other.ID, other.ID}}, {Suppliers: []string{"a", "A"}}} {
		if _, err = logic.UpdateProduct(p.ID, &types.AdminUpdateProductRequest{Storefront: bad}); err == nil {
			t.Fatal("invalid selection accepted")
		}
	}
	saved, err := logic.UpdateProduct(p.ID, &types.AdminUpdateProductRequest{})
	if err != nil || saved.Storefront == nil || saved.Storefront.Suppliers[0] != "One" || saved.Storefront.RelatedIDs[0] != other.ID {
		t.Fatal("lost options", err)
	}
	if _, err = logic.UpdateProduct(p.ID, &types.AdminUpdateProductRequest{Storefront: &model.StorefrontOptions{}}); err != nil {
		t.Fatal(err)
	}
	var check model.Product
	if err = db.First(&check, "id = ?", p.ID).Error; err != nil || check.Storefront == nil || len(check.Storefront.RelatedIDs)+len(check.Storefront.Suppliers) > 0 {
		t.Fatal("not cleared", err)
	}
}
