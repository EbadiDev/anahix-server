package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/logic/notification"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type ProductAdminLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewProductAdminLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ProductAdminLogic {
	return &ProductAdminLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ProductAdminLogic) ListProducts() ([]model.Product, error) {
	var products []model.Product
	err := l.svcCtx.DB.WithContext(l.ctx).
		Order("created_at desc").
		Find(&products).Error
	if err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	for i := range products {
		var stock int64
		if products[i].StockMode == "always_in_stock" {
			stock = 999
		} else if products[i].StockMode == "manual" {
			stock = int64(products[i].ManualStock)
		} else if products[i].StockMode == "out_of_stock" {
			stock = 0
		} else if products[i].DeliveryType == model.DeliveryInstant {
			isThirdPartyBot := (products[i].ExternalProductID > 0 || products[i].ExternalProductIDStr != "") &&
				(products[i].DeliveryStrategy == "third_party_instant" || (products[i].ExternalProvider != "" && products[i].ExternalProvider != "manual_vault"))
			if isThirdPartyBot {
				stock = int64(products[i].ManualStock)
			} else {
				l.svcCtx.DB.WithContext(l.ctx).
					Model(&model.InventoryItem{}).
					Where("product_id = ? AND status = ?", products[i].ID, model.InventoryAvailable).
					Count(&stock)
			}
		} else {
			stock = 99
		}
		if products[i].OutOfStockText == "" || products[i].OutOfStockText == "در حال تهیه و تامین مجدد" {
			products[i].OutOfStockText = "ناموجود"
		}
		products[i].AvailableStock = stock
	}

	return products, nil
}

// Persist explicit zero values in the same transaction as GORM's defaulted insert.
func (l *ProductAdminLogic) CreateFromEditor(req *types.AdminCreateProductRequest) (*model.Product, error) {
	p := &req.Product
	overrides := map[string]any{}
	if req.Active != nil {
		overrides["is_active"] = *req.Active
	}
	if req.Sales != nil {
		overrides["show_sales_count"] = *req.Sales
	}
	if req.Progress != nil {
		overrides["show_progress"] = *req.Progress
	}
	if req.Snooze != nil {
		overrides["pre_purchase_snooze_days"] = *req.Snooze
	}
	if req.Rating != nil {
		overrides["rating_average"] = *req.Rating
	}
	if req.Hours != nil {
		overrides["operating_hours"] = *req.Hours
	}
	if req.Snooze != nil && *req.Snooze < 0 {
		return nil, xerr.NewErrMsg("تعداد روزهای یادآوری نمی‌تواند منفی باشد")
	}
	if err := validateProductPresentation(p); err != nil {
		return nil, err
	}
	if p.ID == uuid.Nil {
		p.ID = uuid.New()
	}
	if err := l.validateStorefront(p.ID, p.Storefront); err != nil {
		return nil, err
	}
	if p.Slug == "" {
		p.Slug = fmt.Sprintf("prod-%s", p.ID.String()[:8])
	}
	err := l.svcCtx.DB.WithContext(l.ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(p).Error; err != nil {
			return err
		}
		if len(overrides) == 0 {
			return nil
		}
		if err := tx.Model(p).Updates(overrides).Error; err != nil {
			return err
		}
		return tx.First(p, "id = ?", p.ID).Error
	})
	if err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	return p, nil
}

func validateProductPresentation(p *model.Product) error {
	if p.DurationDays < 0 || p.PrePurchaseSnoozeDays < 0 {
		return xerr.NewErrMsg("مدت و تعداد روزهای یادآوری باید نامنفی باشند")
	}
	var gallery []string
	if raw := strings.TrimSpace(p.GalleryJSON); raw != "" {
		if !strings.HasPrefix(raw, "[") || json.Unmarshal([]byte(raw), &gallery) != nil {
			return xerr.NewErrMsg("گالری باید فهرست نشانی تصاویر باشد")
		}
		for _, image := range gallery {
			if strings.TrimSpace(image) == "" {
				return xerr.NewErrMsg("نشانی خالی در گالری مجاز نیست")
			}
		}
	}
	return nil
}

func (l *ProductAdminLogic) CreateProduct(p *model.Product) (*model.Product, error) {
	created, err := l.CreateFromEditor(&types.AdminCreateProductRequest{Product: *p})
	if err != nil {
		return nil, err
	}
	*p = *created
	return p, nil
}

func (l *ProductAdminLogic) GetProduct(prodID uuid.UUID) (*model.Product, error) {
	var p model.Product
	if err := l.svcCtx.DB.WithContext(l.ctx).First(&p, "id = ?", prodID).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.ProductNotFound)
	}

	var stock int64
	if p.StockMode == "always_in_stock" {
		stock = 999
	} else if p.StockMode == "manual" {
		stock = int64(p.ManualStock)
	} else if p.StockMode == "out_of_stock" {
		stock = 0
	} else if p.DeliveryType == model.DeliveryInstant {
		isThirdPartyBot := (p.ExternalProductID > 0 || p.ExternalProductIDStr != "") &&
			(p.DeliveryStrategy == "third_party_instant" || (p.ExternalProvider != "" && p.ExternalProvider != "manual_vault"))
		if isThirdPartyBot {
			stock = int64(p.ManualStock)
		} else {
			l.svcCtx.DB.WithContext(l.ctx).
				Model(&model.InventoryItem{}).
				Where("product_id = ? AND status = ?", p.ID, model.InventoryAvailable).
				Count(&stock)
		}
	} else {
		stock = 99
	}
	if p.OutOfStockText == "" || p.OutOfStockText == "در حال تهیه و تامین مجدد" {
		p.OutOfStockText = "ناموجود"
	}
	p.AvailableStock = stock

	return &p, nil
}

func (l *ProductAdminLogic) UpdateProduct(prodID uuid.UUID, req *types.AdminUpdateProductRequest) (*model.Product, error) {
	var existing model.Product
	if err := l.svcCtx.DB.WithContext(l.ctx).First(&existing, "id = ?", prodID).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.ProductNotFound)
	}

	wasOutOfStock := existing.StockMode == "out_of_stock" || (existing.StockMode == "manual" && existing.ManualStock <= 0)

	if req.DurationDays != nil {
		existing.DurationDays = *req.DurationDays
	}
	if req.IsShared != nil {
		existing.IsShared = *req.IsShared
	}
	if req.CustomStockText != nil {
		existing.CustomStockText = *req.CustomStockText
	}
	if req.GalleryJSON != nil {
		existing.GalleryJSON = *req.GalleryJSON
	}
	if req.PrePurchaseNotice != nil {
		existing.PrePurchaseNotice = *req.PrePurchaseNotice
	}
	if req.PrePurchaseNoticeMode != nil {
		existing.PrePurchaseNoticeMode = *req.PrePurchaseNoticeMode
	}
	if req.PrePurchaseSnoozeDays != nil {
		existing.PrePurchaseSnoozeDays = *req.PrePurchaseSnoozeDays
	}
	if req.ParentCategorySlug != nil {
		existing.ParentCategorySlug = *req.ParentCategorySlug
	}
	if req.CategorySlug != nil {
		existing.CategorySlug = *req.CategorySlug
	}
	if req.ShowSalesCount != nil {
		existing.ShowSalesCount = *req.ShowSalesCount
	}
	if req.ShowProgress != nil {
		existing.ShowProgress = *req.ShowProgress
	}
	if req.RequiredCustomerInput != nil {
		existing.RequiredCustomerInput = *req.RequiredCustomerInput
	}
	if req.DeliveredPayloadType != nil {
		existing.DeliveredPayloadType = *req.DeliveredPayloadType
	}
	if req.BannerURL != nil {
		existing.BannerURL = *req.BannerURL
	}
	if req.ExternalProvider != nil {
		existing.ExternalProvider = *req.ExternalProvider
	}
	if req.ExternalProductIDStr != nil && *req.ExternalProductIDStr != existing.ExternalProductIDStr {
		existing.ExternalProductIDStr = *req.ExternalProductIDStr
		existing.ExternalProductID = 0
		if n, err := strconv.ParseInt(existing.ExternalProductIDStr, 10, 64); err == nil && n > 0 {
			existing.ExternalProductID = n
		}
	}
	if req.Title != nil {
		existing.Title = *req.Title
	}
	if req.TitleFA != nil {
		existing.TitleFA = *req.TitleFA
	}
	if req.Slug != nil && *req.Slug != "" {
		existing.Slug = *req.Slug
	}
	if req.Description != nil {
		existing.Description = *req.Description
	}
	if req.Category != nil {
		existing.Category = *req.Category
	}
	if req.DeliveryType != nil {
		existing.DeliveryType = *req.DeliveryType
	}
	if req.SLAMinMinutes != nil {
		existing.SLAMinMinutes = *req.SLAMinMinutes
	}
	if req.SLAMaxMinutes != nil {
		existing.SLAMaxMinutes = *req.SLAMaxMinutes
	}
	if req.SLADisplayText != nil {
		existing.SLADisplayText = *req.SLADisplayText
	}
	if req.OperatingHours != nil {
		existing.OperatingHours = *req.OperatingHours
	}
	if req.WarrantyText != nil {
		existing.WarrantyText = *req.WarrantyText
	}
	if req.DeliveryMethodText != nil {
		existing.DeliveryMethodText = *req.DeliveryMethodText
	}
	if req.BaseCostUSD != nil {
		existing.BaseCostUSD = *req.BaseCostUSD
	}
	if req.PriceToman != nil {
		existing.PriceToman = *req.PriceToman
	}
	if req.OriginalPriceToman != nil {
		existing.OriginalPriceToman = *req.OriginalPriceToman
	}
	if req.DiscountPercent != nil {
		existing.DiscountPercent = *req.DiscountPercent
	}
	if req.IsActive != nil {
		existing.IsActive = *req.IsActive
	}
	if req.Instructions != nil {
		existing.Instructions = *req.Instructions
	}
	if req.GroupTag != nil {
		existing.GroupTag = *req.GroupTag
	}
	if req.GroupTitleFA != nil {
		existing.GroupTitleFA = *req.GroupTitleFA
	}
	if req.DeliveryStrategy != nil {
		existing.DeliveryStrategy = *req.DeliveryStrategy
	}
	if req.StockMode != nil {
		existing.StockMode = *req.StockMode
	}
	if req.ManualStock != nil {
		existing.ManualStock = *req.ManualStock
	}
	if req.StockDisplayMode != nil {
		existing.StockDisplayMode = *req.StockDisplayMode
	}
	if req.OutOfStockText != nil {
		existing.OutOfStockText = *req.OutOfStockText
	}
	if req.MetaTitle != nil {
		existing.MetaTitle = *req.MetaTitle
	}
	if req.MetaDescription != nil {
		existing.MetaDescription = *req.MetaDescription
	}
	if req.OgImageURL != nil {
		existing.OgImageURL = *req.OgImageURL
	}
	if req.ImageURL != nil {
		existing.ImageURL = *req.ImageURL
	}
	if req.IconURL != nil {
		existing.IconURL = *req.IconURL
	}
	if req.IsFlashSale != nil {
		existing.IsFlashSale = *req.IsFlashSale
	}
	if req.FlashSalePriceToman != nil {
		existing.FlashSalePriceToman = *req.FlashSalePriceToman
	}
	if req.FlashSaleStock != nil {
		existing.FlashSaleStock = *req.FlashSaleStock
	}
	if req.FlashSaleSold != nil {
		existing.FlashSaleSold = *req.FlashSaleSold
	}
	if req.FlashSaleEndAt != nil {
		if *req.FlashSaleEndAt != "" {
			if t, err := time.Parse(time.RFC3339, *req.FlashSaleEndAt); err == nil {
				existing.FlashSaleEndAt = &t
			} else if t, err := time.Parse("2006-01-02T15:04", *req.FlashSaleEndAt); err == nil {
				existing.FlashSaleEndAt = &t
			} else if t, err := time.Parse("2006-01-02", *req.FlashSaleEndAt); err == nil {
				existing.FlashSaleEndAt = &t
			}
		} else {
			existing.FlashSaleEndAt = nil
		}
	}
	if req.Storefront != nil {
		if err := l.validateStorefront(prodID, req.Storefront); err != nil {
			return nil, err
		}
		existing.Storefront = req.Storefront
	}
	if req.BadgesJSON != nil {
		existing.BadgesJSON = *req.BadgesJSON
	}
	if req.RatingAverage != nil {
		existing.RatingAverage = *req.RatingAverage
	}
	if req.IsBestSeller != nil {
		existing.IsBestSeller = *req.IsBestSeller
	}
	if req.IsFeatured != nil {
		existing.IsFeatured = *req.IsFeatured
	}
	if req.PlansJSON != nil {
		existing.PlansJSON = *req.PlansJSON
	}
	if req.ComparisonJSON != nil {
		existing.ComparisonJSON = *req.ComparisonJSON
	}
	if req.GuideJSON != nil {
		existing.GuideJSON = *req.GuideJSON
	}
	if req.FaqJSON != nil {
		existing.FaqJSON = *req.FaqJSON
	}
	if req.FeaturesJSON != nil {
		existing.FeaturesJSON = *req.FeaturesJSON
	}

	if err := validateProductPresentation(&existing); err != nil {
		return nil, err
	}
	if err := l.svcCtx.DB.WithContext(l.ctx).Save(&existing).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	// Trigger Stock Alert SMS if restocked
	isNowInStock := (existing.StockMode != "out_of_stock") && (existing.StockMode != "manual" || existing.ManualStock > 0)
	if wasOutOfStock && isNowInStock {
		notifier := notification.NewSMSPatternNotifier(l.svcCtx)
		notifier.NotifyRestock(l.ctx, existing.ID.String(), existing.TitleFA, existing.Slug)
	}

	return &existing, nil
}

func (l *ProductAdminLogic) DeleteProduct(prodID uuid.UUID) (*model.Product, error) {
	var existing model.Product
	if err := l.svcCtx.DB.WithContext(l.ctx).First(&existing, "id = ?", prodID).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.ProductNotFound)
	}

	if err := l.svcCtx.DB.WithContext(l.ctx).Delete(&existing).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	return &existing, nil
}
