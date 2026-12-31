package admin

import (
	"context"
	"encoding/json"
	"github.com/EbadiDev/anahix-server/internal/types"
	"testing"
)

func TestEditorPersistence(t *testing.T) {
	svc := setupTestDB(t)
	l := NewProductAdminLogic(context.Background(), svc)
	var c types.AdminCreateProductRequest
	if err := json.Unmarshal([]byte(`{"title":"Test","title_fa":"آزمایش","slug":"editor-test","duration_days":8,"is_shared":true,"is_active":false,"show_sales_count":false,"show_progress":false,"rating_average":0,"operating_hours":"","pre_purchase_snooze_days":0,"banner_url":"/banner.png","stock_mode":"manual","manual_stock":2}`), &c); err != nil {
		t.Fatal(err)
	}
	p, err := l.CreateFromEditor(&c)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.DB.Unscoped().Delete(p)
	if p.IsActive || p.ShowSalesCount || p.ShowProgress || p.OperatingHours != "" || p.PrePurchaseSnoozeDays != 0 || p.RatingAverage != 0 || !p.IsShared || p.DurationDays != 8 {
		t.Fatal("creation discarded explicit values")
	}
	var update types.AdminUpdateProductRequest
	if err := json.Unmarshal([]byte(`{"duration_days":0,"is_shared":false,"show_progress":true,"banner_url":"","gallery_json":"[\"/image.jpg\"]","pre_purchase_notice":"notice","pre_purchase_notice_mode":"both","custom_stock_text":"stock","category_slug":"test","parent_category_slug":"parent","required_customer_input":"email","delivered_payload_type":"link","external_product_id_str":"84"}`), &update); err != nil {
		t.Fatal(err)
	}
	if _, err := l.UpdateProduct(p.ID, &update); err != nil {
		t.Fatal(err)
	}
	next, err := l.GetProduct(p.ID)
	if err != nil || next.DurationDays != 0 || next.IsShared || !next.ShowProgress || next.BannerURL != "" || next.GalleryJSON == "" || next.PrePurchaseNotice != "notice" || next.PrePurchaseNoticeMode != "both" || next.CustomStockText != "stock" || next.CategorySlug != "test" || next.ParentCategorySlug != "parent" || next.RequiredCustomerInput != "email" || next.DeliveredPayloadType != "link" || next.ExternalProductID != 84 {
		t.Fatal("editor update did not round-trip", err)
	}
}
