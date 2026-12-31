package admin

import (
	"errors"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"testing"
)

func TestImportSupplierDraft(t *testing.T) {
	l := newSupplierTestLogic(t)
	db := l.svcCtx.DB
	if err := db.AutoMigrate(&model.Product{}, &model.ProductSourceBinding{}); err != nil {
		t.Fatal(err)
	}
	req := types.ImportBotProductRequest{ProviderKey: "insightx", ExternalProductID: "60", TitleFA: "Bolt Pro 1 Year", TitleEN: "Bolt Pro 1 Year", ExternalProductName: "Bolt Pro 1 Year", Slug: "bolt-pro-1-year", Category: "ai-tools", GroupTag: "ai", GroupTitleFA: "هوش مصنوعی", PriceToman: 3039500, BaseCostUSD: 8, DeliveryStrategy: "third_party_instant", RequiredCustomerInput: "none", DeliveredPayloadType: "license_code", PrePurchaseNoticeMode: "modal_confirm", PrePurchaseSnoozeDays: 7, StockDisplayMode: "show_exact", Description: "⚡️ Instant coupon delivery 🚫", Stock: 17, ManualStock: 17, StockMode: "manual", OutOfStockText: "ناموجود"}
	p, err := l.ImportBotProduct(&req)
	if err != nil || p.IsActive {
		t.Fatalf("draft %v %v", p, err)
	}
	var saved model.Product
	if err = db.First(&saved, "id = ?", p.ID).Error; err != nil || saved.IsActive || saved.ManualStock != 17 || saved.Description != req.Description {
		t.Fatalf("stored draft %v %v", saved, err)
	}
	var binding model.ProductSourceBinding
	if err = db.First(&binding, "product_id = ?", p.ID).Error; err != nil || binding.ExternalID != "60" {
		t.Fatal("binding", err)
	}
	if err = db.Model(p).Update("is_active", true).Error; err != nil {
		t.Fatal(err)
	}
	req.TitleFA = "replacement"
	_, err = l.ImportBotProduct(&req)
	var conflict *xerr.CodeError
	if !errors.As(err, &conflict) || conflict.GetErrCode() != xerr.ProductSlugConflict {
		t.Fatal("missing conflict", err)
	}
	if err = db.First(&saved, "id = ?", p.ID).Error; err != nil || !saved.IsActive || saved.TitleFA == req.TitleFA {
		t.Fatal("published item overwritten")
	}
	if err = db.Delete(p).Error; err != nil {
		t.Fatal(err)
	}
	next, err := l.ImportBotProduct(&req)
	if err != nil || next.ID == p.ID || next.IsActive {
		t.Fatal("reimport", err)
	}
	if err = db.Create(&model.SupplierProduct{SourceKey: "insightx", ExternalID: "61", Name: "Sample", PriceToman: 9000, IsActive: true}).Error; err != nil {
		t.Fatal(err)
	}
	result, err := NewSupplierOpsLogic(l.ctx, l.svcCtx).BulkImportSupplierProducts(&types.BulkImportSupplierProductsRequest{SourceKey: "insightx"})
	if err != nil || result.Imported != 1 {
		t.Fatal("bulk", result, err)
	}
	var bulk model.Product
	if err = db.First(&bulk, "id = ?", result.ProductIDs[0]).Error; err != nil || bulk.IsActive {
		t.Fatal("bulk published", err)
	}
	if err = db.Migrator().DropTable(&model.ProductSourceBinding{}); err != nil {
		t.Fatal(err)
	}
	req.Slug = "rollback-test"
	if _, err = l.ImportBotProduct(&req); err == nil {
		t.Fatal("failed binding ignored")
	}
	var count int64
	if err = db.Model(&model.Product{}).Where("slug = ?", req.Slug).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("partial product persisted")
	}
}
