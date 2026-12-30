package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/logic/pricing"
	"github.com/EbadiDev/anahix-server/internal/logic/provider/fulfillment"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type SupplierOpsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSupplierOpsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SupplierOpsLogic {
	return &SupplierOpsLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *SupplierOpsLogic) upsertAlert(sourceKey, alertType, severity, message string) {
	now := time.Now()
	var alert model.SupplierAlert
	err := l.svcCtx.DB.WithContext(l.ctx).
		Where("source_key = ? AND alert_type = ? AND resolved = ?", sourceKey, alertType, false).
		First(&alert).Error
	if err == nil {
		_ = l.svcCtx.DB.WithContext(l.ctx).Model(&model.SupplierAlert{}).Where("id = ?", alert.ID).
			Updates(map[string]interface{}{"message": message, "severity": severity, "updated_at": now}).Error
		return
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		_ = l.svcCtx.DB.WithContext(l.ctx).Create(&model.SupplierAlert{
			SourceKey: sourceKey, AlertType: alertType, Severity: severity, Message: message,
		}).Error
	}
}

func (l *SupplierOpsLogic) resolveAlert(sourceKey, alertType string) {
	now := time.Now()
	_ = l.svcCtx.DB.WithContext(l.ctx).Model(&model.SupplierAlert{}).
		Where("source_key = ? AND alert_type = ? AND resolved = ?", sourceKey, alertType, false).
		Updates(map[string]interface{}{"resolved": true, "resolved_at": now, "updated_at": now}).Error
}

func (l *SupplierOpsLogic) ListAlerts(includeResolved bool) ([]model.SupplierAlert, error) {
	var alerts []model.SupplierAlert
	q := l.svcCtx.DB.WithContext(l.ctx).Order("resolved asc, created_at desc").Limit(200)
	if !includeResolved {
		q = q.Where("resolved = ?", false)
	}
	if err := q.Find(&alerts).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	return alerts, nil
}

func (l *SupplierOpsLogic) ResolveAlert(idStr string) error {
	id, err := uuid.Parse(idStr)
	if err != nil {
		return xerr.NewErrCode(xerr.InvalidParams)
	}
	now := time.Now()
	if err := l.svcCtx.DB.WithContext(l.ctx).Model(&model.SupplierAlert{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{"resolved": true, "resolved_at": now, "updated_at": now}).Error; err != nil {
		return xerr.NewErrCode(xerr.DatabaseError)
	}
	return nil
}

// SyncAllCatalogs refreshes every enabled supplier catalog, persists supplier
// products, updates bindings/product metadata, and raises/resolves alerts.
func (l *SupplierOpsLogic) SyncAllCatalogs() (int, []string, error) {
	_ = fulfillment.EnsureDefaultSources(l.svcCtx.DB.WithContext(l.ctx))
	delivery := NewDeliveryEngineLogic(l.ctx, l.svcCtx)
	// Refresh provider balances first so low-balance alerts and stock limits use fresh data.
	_, _ = delivery.ListBotProviderSettings()
	var sources []model.SupplierSource
	if err := l.svcCtx.DB.WithContext(l.ctx).Where("enabled = ?", true).Find(&sources).Error; err != nil {
		return 0, nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	lowBalanceThreshold := 2.0
	if raw := strings.TrimSpace(os.Getenv("SUPPLIER_LOW_BALANCE_USD")); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v >= 0 {
			lowBalanceThreshold = v
		}
	}

	synced := 0
	var errs []string
	for _, src := range sources {
		if strings.TrimSpace(src.APIKey) == "" {
			continue
		}
		items, err := delivery.GetBotCatalog(src.Key, true)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", src.Key, err))
			l.upsertAlert(src.Key, "sync_error", "error", err.Error())
			continue
		}
		l.resolveAlert(src.Key, "sync_error")
		synced++

		now := time.Now()
		// Refresh bindings + local product supplier metadata from persisted catalog.
		var sps []model.SupplierProduct
		_ = l.svcCtx.DB.WithContext(l.ctx).Where("source_key = ? AND is_active = ?", src.Key, true).Find(&sps).Error
		for _, sp := range sps {
			_ = l.svcCtx.DB.WithContext(l.ctx).Model(&model.ProductSourceBinding{}).
				Where("source_key = ? AND external_id = ?", src.Key, sp.ExternalID).
				Updates(map[string]interface{}{
					"last_cost_usd":    sp.CostUSD,
					"last_price_toman": sp.PriceToman,
					"last_stock":       sp.Stock,
					"last_checked_at":  now,
					"updated_at":       now,
				}).Error
			_ = l.svcCtx.DB.WithContext(l.ctx).Model(&model.Product{}).
				Where("external_provider = ? AND external_product_id_str = ?", src.Key, sp.ExternalID).
				Updates(map[string]interface{}{
					"supplier_delivery_kind":   sp.DeliveryKind,
					"supplier_warranty":        sp.Warranty,
					"supplier_tiers_json":      sp.TiersJSON,
					"supplier_stock":           sp.Stock,
					"supplier_shop_stock":      sp.ShopStock,
					"supplier_stock_synced_at": now,
					"base_cost_usd":            sp.CostUSD,
				}).Error
		}

		// Out-of-stock alert when active products exist but none has stock.
		var totalActive, inStock int64
		_ = l.svcCtx.DB.WithContext(l.ctx).Model(&model.SupplierProduct{}).
			Where("source_key = ? AND is_active = ?", src.Key, true).Count(&totalActive).Error
		_ = l.svcCtx.DB.WithContext(l.ctx).Model(&model.SupplierProduct{}).
			Where("source_key = ? AND is_active = ? AND stock > 0", src.Key, true).Count(&inStock).Error
		if totalActive > 0 && inStock == 0 {
			l.upsertAlert(src.Key, "out_of_stock", "warning", "همه محصولات فعال این تامین‌کننده ناموجود هستند (موجودی تامین‌کننده/کیف پول را بررسی کنید).")
		} else {
			l.resolveAlert(src.Key, "out_of_stock")
		}

		// Low balance alert (after refreshing balance).
		var fresh model.SupplierSource
		if err := l.svcCtx.DB.WithContext(l.ctx).Where("`key` = ?", src.Key).First(&fresh).Error; err == nil {
			if fresh.BalanceUSD < lowBalanceThreshold {
				l.upsertAlert(src.Key, "low_balance", "warning", fmt.Sprintf("موجودی کیف پول تامین‌کننده %s پایین است (%.2f USD). لطفاً شارژ کنید.", src.Key, fresh.BalanceUSD))
			} else {
				l.resolveAlert(src.Key, "low_balance")
			}
		}
		_ = items
	}

	// Also refresh local product stock counters from persisted catalogs.
	_, _ = delivery.SyncInventoryWithBots()
	return synced, errs, nil
}

// ---- Product source bindings ----

func (l *SupplierOpsLogic) ListProductBindings(productIDStr string) ([]model.ProductSourceBinding, error) {
	prodUUID, err := uuid.Parse(productIDStr)
	if err != nil {
		return nil, xerr.NewErrCode(xerr.InvalidParams)
	}
	var bindings []model.ProductSourceBinding
	if err := l.svcCtx.DB.WithContext(l.ctx).
		Where("product_id = ?", prodUUID).
		Order("priority asc, last_cost_usd asc").
		Find(&bindings).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	return bindings, nil
}

func (l *SupplierOpsLogic) UpsertProductBinding(productIDStr string, req *types.UpsertProductSourceBindingRequest) (*model.ProductSourceBinding, error) {
	prodUUID, err := uuid.Parse(productIDStr)
	if err != nil {
		return nil, xerr.NewErrCode(xerr.InvalidParams)
	}
	sourceKey := strings.ToLower(strings.TrimSpace(req.SourceKey))
	if (sourceKey == fulfillment.ProviderPixVerify || sourceKey == fulfillment.ProviderNexora) && (req.Enabled == nil || *req.Enabled) {
		return nil, xerr.NewErrCodeMsg(xerr.InvalidParams, "این منبع فعلاً فقط برای مشاهده کاتالوگ در دسترس است")
	}
	externalID := strings.TrimSpace(req.ExternalID)
	if sourceKey == "" || externalID == "" {
		return nil, xerr.NewErrCodeMsg(xerr.InvalidParams, "source_key و external_id الزامی هستند")
	}
	var product model.Product
	if err := l.svcCtx.DB.WithContext(l.ctx).First(&product, "id = ?", prodUUID).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.ProductNotFound)
	}
	var binding model.ProductSourceBinding
	err = l.svcCtx.DB.WithContext(l.ctx).
		Where("product_id = ? AND source_key = ?", prodUUID, sourceKey).First(&binding).Error
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, xerr.NewErrCode(xerr.DatabaseError)
		}
		binding = model.ProductSourceBinding{
			ProductID:  prodUUID,
			SourceKey:  sourceKey,
			ExternalID: externalID,
			Priority:   req.Priority,
			Enabled:    true,
		}
	} else {
		binding.ExternalID = externalID
		if req.Priority != 0 {
			binding.Priority = req.Priority
		}
	}
	if req.Enabled != nil {
		binding.Enabled = *req.Enabled
	}
	if req.Priority != 0 {
		binding.Priority = req.Priority
	}
	// Pull latest cached supplier product cost/stock/price.
	var sp model.SupplierProduct
	if err := l.svcCtx.DB.WithContext(l.ctx).
		Where("source_key = ? AND external_id = ?", sourceKey, externalID).First(&sp).Error; err == nil {
		binding.LastCostUSD = sp.CostUSD
		binding.LastPriceToman = sp.PriceToman
		binding.LastStock = sp.Stock
	}
	now := time.Now()
	binding.LastCheckedAt = &now
	if binding.ID == uuid.Nil {
		if err := l.svcCtx.DB.WithContext(l.ctx).Create(&binding).Error; err != nil {
			return nil, xerr.NewErrCode(xerr.DatabaseError)
		}
	} else if err := l.svcCtx.DB.WithContext(l.ctx).Save(&binding).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	return &binding, nil
}

func (l *SupplierOpsLogic) DeleteProductBinding(idStr string) error {
	id, err := uuid.Parse(idStr)
	if err != nil {
		return xerr.NewErrCode(xerr.InvalidParams)
	}
	if err := l.svcCtx.DB.WithContext(l.ctx).Delete(&model.ProductSourceBinding{}, "id = ?", id).Error; err != nil {
		return xerr.NewErrCode(xerr.DatabaseError)
	}
	return nil
}

// EnsurePrimaryBinding is called when a product is imported/linked to a supplier.
func (l *SupplierOpsLogic) EnsurePrimaryBinding(productID uuid.UUID, sourceKey, externalID string) {
	if productID == uuid.Nil || sourceKey == "" || externalID == "" {
		return
	}
	sourceKey = strings.ToLower(strings.TrimSpace(sourceKey))
	if sourceKey == "third_party_api" {
		sourceKey = fulfillment.ProviderInsightX
	}
	var b model.ProductSourceBinding
	if err := l.svcCtx.DB.WithContext(l.ctx).
		Where("product_id = ? AND source_key = ?", productID, sourceKey).First(&b).Error; err == nil {
		return
	}
	_ = l.svcCtx.DB.WithContext(l.ctx).Create(&model.ProductSourceBinding{
		ProductID: productID, SourceKey: sourceKey, ExternalID: externalID, Priority: 100, Enabled: true,
	}).Error
}

// ---- Bulk import persisted supplier catalog ----

func (l *SupplierOpsLogic) BulkImportSupplierProducts(req *types.BulkImportSupplierProductsRequest) (*types.BulkImportSupplierProductsResponse, error) {
	sourceKey := strings.ToLower(strings.TrimSpace(req.SourceKey))
	if sourceKey == fulfillment.ProviderPixVerify || sourceKey == fulfillment.ProviderNexora {
		return nil, xerr.NewErrCodeMsg(xerr.InvalidParams, "این منبع فعلاً فقط برای مشاهده کاتالوگ در دسترس است")
	}
	if sourceKey == "" {
		return nil, xerr.NewErrCode(xerr.InvalidParams)
	}
	category := req.Category
	if category == "" {
		category = string(model.CategoryAIAccount)
	}
	strategy := req.DeliveryStrategy
	if strategy == "" {
		strategy = "third_party_instant"
	}
	groupTag := req.GroupTag
	if groupTag == "" {
		groupTag = "general"
	}

	var sps []model.SupplierProduct
	if err := l.svcCtx.DB.WithContext(l.ctx).
		Where("source_key = ? AND is_active = ?", sourceKey, true).Find(&sps).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	rate := pricing.EffectiveUSDRate(l.svcCtx.DB.WithContext(l.ctx))
	var src model.SupplierSource
	_ = l.svcCtx.DB.WithContext(l.ctx).Where("`key` = ?", sourceKey).First(&src).Error
	margin := src.MarginPercent
	if margin <= 0 {
		margin = 25
	}

	imported := 0
	skipped := 0
	var productIDs []string
	for _, sp := range sps {
		var existing int64
		_ = l.svcCtx.DB.WithContext(l.ctx).Model(&model.Product{}).
			Where("external_provider = ? AND external_product_id_str = ?", sourceKey, sp.ExternalID).Count(&existing).Error
		if existing > 0 {
			skipped++
			continue
		}
		priceToman := sp.PriceToman
		if priceToman <= 0 && sp.CostUSD > 0 {
			eff := pricing.Resolve(l.svcCtx.DB.WithContext(l.ctx), sourceKey, groupTag, "", pricing.Effective{MarginPercent: margin, RoundingStep: 500})
			_, priceToman = pricing.Calculate(sp.CostUSD, rate, eff)
		}
		if priceToman <= 0 {
			priceToman = 5000
		}
		slugBase := strings.ToLower(sp.ExternalID + "-" + sourceKey)
		slugBase = strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
				return r
			}
			return '-'
		}, slugBase)
		if slugBase == "" {
			slugBase = "product-" + uuid.New().String()[:8]
		}
		slug := strings.Trim(slugBase, "-")
		if slug == "" {
			slug = "product-" + uuid.New().String()[:8]
		}
		// Ensure slug uniqueness
		for i := 0; i < 5; i++ {
			var cnt int64
			l.svcCtx.DB.WithContext(l.ctx).Model(&model.Product{}).Where("slug = ?", slug).Count(&cnt)
			if cnt == 0 {
				break
			}
			slug = fmt.Sprintf("%s-%s", slug, uuid.New().String()[:4])
		}

		payloadType := "license_code"
		switch strings.ToLower(sp.DeliveryKind) {
		case "link":
			payloadType = "activation_link"
		case "account":
			payloadType = "credentials_pair"
		case "mailbox":
			payloadType = "mailbox"
		}
		prod := model.Product{
			ID: uuid.New(), Title: sp.Name, TitleFA: sp.Name, Slug: slug,
			Description: sp.Description, Category: model.ProductCategory(category),
			DeliveryType: model.DeliveryInstant, DeliveryStrategy: strategy,
			PriceToman: priceToman, BaseCostUSD: sp.CostUSD,
			IsActive:         false,
			GroupTag:         groupTag,
			ExternalProvider: sourceKey, ExternalProductIDStr: sp.ExternalID, ExternalProductName: sp.Name,
			DeliveredPayloadType: payloadType, RequiredCustomerInput: "none",
			StockMode: "auto", ManualStock: 0,
			SupplierDeliveryKind: sp.DeliveryKind, SupplierWarranty: sp.Warranty,
			SupplierTiersJSON: sp.TiersJSON, SupplierStock: sp.Stock, SupplierShopStock: sp.ShopStock,
		}
		if err := l.svcCtx.DB.WithContext(l.ctx).Create(&prod).Error; err != nil {
			skipped++
			continue
		}
		l.EnsurePrimaryBinding(prod.ID, sourceKey, sp.ExternalID)
		imported++
		productIDs = append(productIDs, prod.ID.String())
	}

	return &types.BulkImportSupplierProductsResponse{
		Success:    true,
		Imported:   imported,
		Skipped:    skipped,
		ProductIDs: productIDs,
	}, nil
}

// ---- Supplier top-up ledger ----

func (l *SupplierOpsLogic) ListTopups(sourceKey string) ([]model.SupplierTopup, error) {
	var rows []model.SupplierTopup
	q := l.svcCtx.DB.WithContext(l.ctx).Order("created_at desc").Limit(200)
	if strings.TrimSpace(sourceKey) != "" {
		q = q.Where("source_key = ?", strings.ToLower(strings.TrimSpace(sourceKey)))
	}
	if err := q.Find(&rows).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	return rows, nil
}

func (l *SupplierOpsLogic) CreateTopup(sourceKey string, req *types.CreateSupplierTopupRequest, adminUsername string) (*model.SupplierTopup, error) {
	sourceKey = strings.ToLower(strings.TrimSpace(sourceKey))
	if sourceKey == "" || req.Amount <= 0 {
		return nil, xerr.NewErrCodeMsg(xerr.InvalidParams, "منبع و مبلغ معتبر الزامی است")
	}
	currency := strings.ToUpper(strings.TrimSpace(req.Currency))
	if currency == "" {
		currency = "USD"
	}
	topup := model.SupplierTopup{
		SourceKey: sourceKey,
		Currency:  currency,
		Amount:    req.Amount,
		Reference: req.Reference,
		Note:      req.Note,
		CreatedBy: adminUsername,
	}
	if err := l.svcCtx.DB.WithContext(l.ctx).Create(&topup).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	return &topup, nil
}

// ---- Profit / cost report ----

func (l *SupplierOpsLogic) ProfitReport(req *types.ProfitReportRequest) (*types.ProfitReportResponse, error) {
	groupBy := strings.ToLower(strings.TrimSpace(req.GroupBy))
	if groupBy == "" {
		groupBy = "product"
	}
	var groupExpr string
	switch groupBy {
	case "product":
		groupExpr = "oi.product_slug"
	case "source":
		groupExpr = "CASE WHEN oi.source_key <> '' THEN oi.source_key ELSE oi.external_provider END"
	case "day":
		switch l.svcCtx.DB.Dialector.Name() {
		case "mysql", "mysql_mysql":
			groupExpr = "DATE_FORMAT(o.paid_at, '%Y-%m-%d')"
		case "postgres":
			groupExpr = "TO_CHAR(o.paid_at, 'YYYY-MM-DD')"
		default:
			groupExpr = "strftime('%Y-%m-%d', o.paid_at)"
		}
	default:
		return nil, xerr.NewErrCodeMsg(xerr.InvalidParams, "group_by باید product، source یا day باشد")
	}

	q := l.svcCtx.DB.WithContext(l.ctx).Table("order_items AS oi").
		Joins("JOIN orders AS o ON o.id = oi.order_id").
		Joins("JOIN (SELECT order_id, SUM(subtotal_toman) AS order_subtotal FROM order_items GROUP BY order_id) AS oi_sub ON oi_sub.order_id = oi.order_id").
		Where("o.paid_at IS NOT NULL").
		Where("o.status IN ?", []model.OrderStatus{model.OrderPaid, model.OrderInQueue, model.OrderProcessing, model.OrderAwaitingCustomerAction, model.OrderCompleted})
	if req.From != "" {
		q = q.Where("o.paid_at >= ?", req.From)
	}
	if req.To != "" {
		q = q.Where("o.paid_at <= ?", req.To)
	}

	type row struct {
		GroupKey string
		Revenue  float64
		Cost     int64
		Orders   int64
		Quantity int64
	}
	var rows []row
	selectExpr := fmt.Sprintf("%s AS group_key, COALESCE(SUM(oi.subtotal_toman * (CASE WHEN oi_sub.order_subtotal > 0 THEN (1.0 * o.total_amount_toman / oi_sub.order_subtotal) ELSE 1 END)),0) AS revenue, COALESCE(SUM(oi.cost_toman),0) AS cost, COUNT(DISTINCT oi.order_id) AS orders, COALESCE(SUM(oi.quantity),0) AS quantity", groupExpr)
	if err := q.Select(selectExpr).Group(groupExpr).Order("revenue DESC").Scan(&rows).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	resp := &types.ProfitReportResponse{GroupBy: groupBy}
	for _, r := range rows {
		revenue := int64(math.Round(r.Revenue))
		profit := revenue - r.Cost
		margin := 0.0
		if revenue > 0 {
			margin = float64(profit) / float64(revenue) * 100
		}
		resp.Items = append(resp.Items, types.ProfitReportRow{
			GroupKey: r.GroupKey, RevenueToman: revenue, CostToman: r.Cost, ProfitToman: profit,
			MarginPercent: margin, OrdersCount: r.Orders, Quantity: r.Quantity,
		})
		resp.TotalRevenueToman += revenue
		resp.TotalCostToman += r.Cost
		resp.TotalOrders += r.Orders
	}
	resp.TotalProfitToman = resp.TotalRevenueToman - resp.TotalCostToman
	if resp.TotalRevenueToman > 0 {
		resp.TotalMarginPercent = float64(resp.TotalProfitToman) / float64(resp.TotalRevenueToman) * 100
	}
	return resp, nil
}

// Helper used by ImportBotProduct integration (see delivery_engine_logic.go)
func upsertSupplierBinding(db *gorm.DB, productID uuid.UUID, sourceKey, externalID string) {
	if db == nil || productID == uuid.Nil || sourceKey == "" || externalID == "" {
		return
	}
	sourceKey = strings.ToLower(strings.TrimSpace(sourceKey))
	if sourceKey == "third_party_api" {
		sourceKey = fulfillment.ProviderInsightX
	}
	var b model.ProductSourceBinding
	if err := db.Where("product_id = ? AND source_key = ?", productID, sourceKey).First(&b).Error; err == nil {
		_ = db.Model(&b).Update("external_id", externalID).Error
		return
	}
	_ = db.Create(&model.ProductSourceBinding{
		ProductID: productID, SourceKey: sourceKey, ExternalID: externalID, Priority: 100, Enabled: true,
	}).Error
}

var _ = json.Marshal
