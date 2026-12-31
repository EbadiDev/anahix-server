package public

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/google/uuid"
)

// publicPlans is shared by both catalog routes, including legacy plans_json.
func publicPlans(raw string) []types.ProductPlan {
	var plans []types.ProductPlan
	if json.Unmarshal([]byte(raw), &plans) != nil {
		return nil
	}
	for i := range plans {
		plans[i].BaseCostUSD = 0
		plans[i].ExternalProvider = ""
		plans[i].ExternalProductID = 0
		plans[i].ExternalProductIDStr = ""
	}
	return plans
}

func publicTiers(raw string) string {
	var tiers []struct {
		Min int `json:"min"`
	}
	if json.Unmarshal([]byte(raw), &tiers) != nil || len(tiers) == 0 {
		return ""
	}
	b, _ := json.Marshal(tiers)
	return string(b)
}

type CatalogLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCatalogLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CatalogLogic {
	return &CatalogLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *CatalogLogic) ListProducts(search string, page, pageSize int) ([]types.ProductListItem, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 500
	}
	if pageSize > 500 {
		pageSize = 500
	}
	var products []model.Product
	db := l.svcCtx.DB.WithContext(l.ctx).Where("is_active = ?", true)
	if strings.TrimSpace(search) != "" {
		s := "%" + strings.TrimSpace(search) + "%"
		db = db.Where("title_fa LIKE ? OR title LIKE ? OR group_tag LIKE ? OR slug LIKE ?", s, s, s, s)
	}
	err := db.Order("created_at desc").Offset((page - 1) * pageSize).Limit(pageSize).Find(&products).Error
	if err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	// Batch load available inventory stock counts to eliminate N+1 database queries
	type stockGroup struct {
		ProductID uuid.UUID `gorm:"column:product_id"`
		Stock     int64     `gorm:"column:stock"`
	}
	var stockGroups []stockGroup
	stockMap := make(map[uuid.UUID]int64)

	var instantProdIDs []uuid.UUID
	for _, p := range products {
		if countsInventory(p) {
			instantProdIDs = append(instantProdIDs, p.ID)
		}
	}
	if len(instantProdIDs) > 0 {
		if err := l.svcCtx.DB.WithContext(l.ctx).
			Model(&model.InventoryItem{}).
			Select("product_id, count(*) as stock").
			Where("product_id IN ? AND status = ?", instantProdIDs, model.InventoryAvailable).
			Group("product_id").
			Scan(&stockGroups).Error; err != nil {
			return nil, xerr.NewErrCode(xerr.DatabaseError)
		}
		for _, sg := range stockGroups {
			stockMap[sg.ProductID] = sg.Stock
		}
	}

	result := make([]types.ProductListItem, len(products))
	for i, p := range products {
		result[i] = publicProduct(p, stockMap[p.ID])
	}
	return result, nil
}

func countsInventory(p model.Product) bool {
	if p.StockMode == "always_in_stock" || p.StockMode == "manual" || p.StockMode == "out_of_stock" || p.DeliveryType != model.DeliveryInstant {
		return false
	}
	external := (p.ExternalProductID > 0 || p.ExternalProductIDStr != "") && (p.DeliveryStrategy == "third_party_instant" || (p.ExternalProvider != "" && p.ExternalProvider != "manual_vault"))
	return !external
}

// publicProduct is the shared public projection for cards and product details.
func publicProduct(p model.Product, inventory int64) types.ProductListItem {
	mode := p.StockMode
	var availableStock int64
	switch {
	case mode == "out_of_stock" || mode == "always_in_stock":
	case mode == "manual":
		availableStock = int64(p.ManualStock)
	case countsInventory(p):
		availableStock = inventory
	case p.DeliveryType == model.DeliveryInstant:
		availableStock = int64(p.ManualStock)
	default:
		// Operator fulfillment is available without claiming a fixed quantity.
		mode = "always_in_stock"
	}
	var features []string
	if json.Unmarshal([]byte(p.FeaturesJSON), &features) != nil {
		features = nil
	}
	var saleEnd *string
	if p.FlashSaleEndAt != nil {
		v := p.FlashSaleEndAt.Format(time.RFC3339)
		saleEnd = &v
	}
	origPrice := p.OriginalPriceToman
	price := p.PriceToman
	if p.IsFlashSale && p.FlashSalePriceToman > 0 && p.FlashSalePriceToman < price && (p.FlashSaleEndAt == nil || p.FlashSaleEndAt.After(time.Now())) && (p.FlashSaleStock <= 0 || p.FlashSaleSold < p.FlashSaleStock) {
		origPrice, price = price, p.FlashSalePriceToman
	}
	discountPercent := 0
	if origPrice > price && price > 0 {
		discountPercent = int(100 * (origPrice - price) / origPrice)
	}
	return types.ProductListItem{CatalogPlans: publicPlans(p.PlansJSON),
		DurationDays:          p.DurationDays,
		IsShared:              p.IsShared,
		PrePurchaseNotice:     p.PrePurchaseNotice,
		PrePurchaseNoticeMode: p.PrePurchaseNoticeMode,
		PrePurchaseSnoozeDays: p.PrePurchaseSnoozeDays,
		GalleryJSON:           p.GalleryJSON,
		ParentCategorySlug:    p.ParentCategorySlug,
		CategorySlug:          p.CategorySlug,
		ShowSalesCount:        p.ShowSalesCount,
		ShowProgress:          p.ShowProgress,
		CustomStockText:       p.CustomStockText,
		RequiredCustomerInput: p.RequiredCustomerInput,
		DeliveredPayloadType:  p.DeliveredPayloadType,
		Storefront:            types.NewPublicStorefront(p.Storefront),
		ID:                    p.ID.String(),
		Title:                 p.Title,
		TitleFA:               p.TitleFA,
		Slug:                  p.Slug,
		Category:              string(p.Category),
		DeliveryType:          string(p.DeliveryType),
		PriceToman:            p.PriceToman,
		SLAMinMinutes:         p.SLAMinMinutes,
		SLAMaxMinutes:         p.SLAMaxMinutes,
		SLADisplayText:        p.SLADisplayText,
		OperatingHours:        p.OperatingHours,
		WarrantyText:          p.WarrantyText,
		DeliveryMethodText:    p.DeliveryMethodText,
		SupplierDeliveryKind:  p.SupplierDeliveryKind,
		SupplierWarranty:      p.SupplierWarranty,
		SupplierTiersJSON:     publicTiers(p.SupplierTiersJSON),

		IconURL:             p.IconURL,
		BannerURL:           p.BannerURL,
		ImageURL:            p.ImageURL,
		IsFlashSale:         p.IsFlashSale,
		FlashSalePriceToman: p.FlashSalePriceToman,
		FlashSaleEndAt:      saleEnd,
		FlashSaleStock:      p.FlashSaleStock,
		FlashSaleSold:       p.FlashSaleSold,
		OriginalPriceToman:  origPrice,
		DiscountPercent:     discountPercent,
		IsBestSeller:        p.IsBestSeller,
		IsFeatured:          p.IsFeatured,
		RatingAverage:       p.RatingAverage,
		SalesCount:          p.SalesCount,
		BadgesJSON:          p.BadgesJSON,
		AvailableStock:      availableStock,
		IsActive:            p.IsActive,
		GroupTag:            p.GroupTag,
		GroupTitleFA:        p.GroupTitleFA,
		StockDisplayMode:    p.StockDisplayMode,
		StockMode:           mode,
		OutOfStockText:      p.OutOfStockText,
		Features:            features,
	}
}

func (l *CatalogLogic) GetProductDetail(slug string) (*types.ProductDetail, error) {
	var p model.Product
	err := l.svcCtx.DB.WithContext(l.ctx).
		Where("slug = ? AND is_active = ?", slug, true).
		First(&p).Error
	if err != nil {
		return nil, xerr.NewErrCode(xerr.ProductNotFound)
	}

	var inventory int64
	if countsInventory(p) {
		if err := l.svcCtx.DB.WithContext(l.ctx).Model(&model.InventoryItem{}).Where("product_id = ? AND status = ?", p.ID, model.InventoryAvailable).Count(&inventory).Error; err != nil {
			return nil, xerr.NewErrCode(xerr.DatabaseError)
		}
	}
	item := publicProduct(p, inventory)
	plans := item.CatalogPlans
	var plansJSON string
	if len(plans) > 0 {
		encoded, _ := json.Marshal(plans)
		plansJSON = string(encoded)
	}

	// 3. Comparison Table - Only return if configured by admin
	var comparison *types.ProductComparison
	if p.ComparisonJSON != "" {
		var comp types.ProductComparison
		if err := json.Unmarshal([]byte(p.ComparisonJSON), &comp); err == nil && len(comp.Columns) > 0 {
			comparison = &comp
		}
	}

	// 4. Activation Guide - Only return if configured by admin
	var guide []types.ActivationStep
	if p.GuideJSON != "" {
		_ = json.Unmarshal([]byte(p.GuideJSON), &guide)
	}

	// 5. FAQs - Only return if configured by admin
	var faqs []types.ProductFAQ
	if p.FaqJSON != "" {
		_ = json.Unmarshal([]byte(p.FaqJSON), &faqs)
	}

	// Fall back only to published product content, never a marketing promise.
	metaTitle := strings.TrimSpace(p.MetaTitle)
	if metaTitle == "" {
		metaTitle = p.TitleFA
	}
	metaDesc := strings.TrimSpace(p.MetaDescription)
	if metaDesc == "" {
		metaDesc = p.Description
	}
	ogImg := p.OgImageURL
	if ogImg == "" {
		ogImg = p.ImageURL
	}
	if ogImg == "" {
		ogImg = p.BannerURL
	}
	if ogImg == "" {
		ogImg = p.IconURL
	}
	detail := &types.ProductDetail{
		ProductListItem:  item,
		Description:      p.Description,
		Instructions:     p.Instructions,
		DeliveryStrategy: p.DeliveryStrategy,
		SEO: types.ProductSEO{
			MetaTitle:       metaTitle,
			MetaDescription: metaDesc,
			OgImageURL:      ogImg,
		},
		Plans:           plans,
		ComparisonTable: comparison,
		ActivationGuide: guide,
		Faqs:            faqs,
		Features:        item.Features,

		// Raw strings for Admin editing
		MetaTitle:       p.MetaTitle,
		MetaDescription: p.MetaDescription,
		OgImageURL:      p.OgImageURL,
		PlansJSON:       plansJSON,
		ComparisonJSON:  p.ComparisonJSON,
		GuideJSON:       p.GuideJSON,
		FaqJSON:         p.FaqJSON,
		FeaturesJSON:    p.FeaturesJSON,
	}

	return detail, nil
}
