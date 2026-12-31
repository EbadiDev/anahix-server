package public

import (
	"context"
	"github.com/EbadiDev/anahix-server/internal/model"
	"testing"
)

func TestAdminProductPresentation(t *testing.T) {
	ctx := setupTestDB(t)
	if err := ctx.DB.AutoMigrate(&model.Product{}); err != nil {
		t.Fatal(err)
	}
	p := model.Product{Slug: "catalog-item", TitleFA: "نمونه", StockMode: "manual", ManualStock: 3, StockDisplayMode: "custom_text", CustomStockText: "قابل سفارش", IsActive: true, DurationDays: 21, GalleryJSON: `["/a.png"]`, PriceToman: 400, OriginalPriceToman: 500, PrePurchaseNotice: "شرایط", RequiredCustomerInput: "none"}
	if err := ctx.DB.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	l := NewCatalogLogic(context.Background(), ctx)
	cards, err := l.ListProducts("", 1, 10)
	if err != nil || len(cards) != 1 || cards[0].CustomStockText != p.CustomStockText || cards[0].PrePurchaseNotice != p.PrePurchaseNotice || cards[0].DiscountPercent != 20 {
		t.Fatalf("card mismatch: %v", err)
	}
	detail, err := l.GetProductDetail(p.Slug)
	if err != nil || detail.AvailableStock != 3 || detail.GalleryJSON != p.GalleryJSON || detail.DurationDays != 21 || detail.SEO.MetaTitle != p.TitleFA || detail.SEO.MetaDescription != "" || len(detail.Plans) != 0 || len(detail.Faqs) != 0 {
		t.Fatalf("detail mismatch: %v", err)
	}
}
