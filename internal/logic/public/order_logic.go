package public

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/logic/audit"
	"github.com/EbadiDev/anahix-server/internal/logic/loyalty"
	"github.com/EbadiDev/anahix-server/internal/logic/notification"
	"github.com/EbadiDev/anahix-server/internal/logic/pricing"
	"github.com/EbadiDev/anahix-server/internal/logic/provider/fulfillment"
	"github.com/EbadiDev/anahix-server/internal/logic/provider/payment"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrPaymentReview = fmt.Errorf("نتیجهٔ پرداخت هنوز قطعی نیست. دوباره پرداخت نکنید و وضعیت سفارش را پیگیری کنید.")

type OrderLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func (l *OrderLogic) refreshOrderLoyalty(order *model.Order) {
	if order.CustomerID != nil {
		go loyalty.RecalculateCustomerTier(context.Background(), l.svcCtx.DB, *order.CustomerID)
	} else if order.CustomerPhone != "" {
		go loyalty.RecalculateByPhone(context.Background(), l.svcCtx.DB, order.CustomerPhone)
	}
}

func NewOrderLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OrderLogic {
	return &OrderLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// generateSecureToken creates a 32-byte hex random string for order access
func generateSecureToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

// generateOrderNumber creates a human-readable order code with 48 bits of
// cryptographic entropy to prevent enumeration/collisions.
func generateOrderNumber() (string, error) {
	now := time.Now()
	randomSuffix := make([]byte, 6)
	if _, err := rand.Read(randomSuffix); err != nil {
		return "", err
	}
	return fmt.Sprintf("ANX-%s-%s", now.Format("0601021504"), strings.ToUpper(hex.EncodeToString(randomSuffix))), nil
}

func (l *OrderLogic) CreateOrder(req *types.CreateOrderRequest) (*types.CreateOrderResponse, error) {
	req.CustomerPhone = strings.TrimSpace(req.CustomerPhone)
	if req.AuthCustomerID == nil && (req.CustomerPhone == "" || isSyntheticPhone(req.CustomerPhone)) {
		return nil, xerr.NewErrMsg("برای خرید بدون شماره موبایل، لطفاً وارد حساب خود شوید")
	}
	switch model.PaymentMethod(req.PaymentMethod) {
	case model.PaymentMethodBalance:
		if req.AuthCustomerID == nil {
			return nil, xerr.NewErrMsg("جهت پرداخت از موجودی کیف پول، لطفاً ابتدا وارد حساب کاربری خود شوید")
		}
		if !NewPaymentLogic(l.ctx, l.svcCtx).walletAvailable() {
			return nil, xerr.NewErrMsg("پرداخت از کیف پول فعال نیست")
		}
	case model.PaymentMethodPayping:
		// validated below against the enabled PayPing gateway configuration
	default:
		return nil, xerr.NewErrCodeMsg(xerr.InvalidParams, "روش پرداخت انتخاب‌شده در حال حاضر پشتیبانی نمی‌شود")
	}
	// 1. Resolve requested items
	type itemEntry struct {
		Product    model.Product
		Quantity   int
		PriceToman int64
		CostUSD    float64
		PlanID     string
		Plan       *types.ProductPlan
	}
	var entries []itemEntry

	resolvePlan := func(prod *model.Product, planID string) (int64, *types.ProductPlan) {
		if planID != "" && prod.PlansJSON != "" {
			var plans []types.ProductPlan
			if err := json.Unmarshal([]byte(prod.PlansJSON), &plans); err == nil {
				for _, pl := range plans {
					if pl.ID == planID {
						price := prod.PriceToman
						if pl.PriceToman > 0 {
							price = pl.PriceToman
						}
						return price, &pl
					}
				}
			}
		}
		return prod.PriceToman, nil
	}

	effectiveUSDRate := pricing.EffectiveUSDRate(l.svcCtx.DB.WithContext(l.ctx))
	resolveTierCost := func(prod *model.Product, plan *types.ProductPlan, qty int) (float64, bool) {
		sourceKey := strings.TrimSpace(prod.ExternalProvider)
		if sourceKey == "" || sourceKey == "third_party_api" {
			sourceKey = fulfillment.ProviderInsightX
		}
		externalID := strings.TrimSpace(prod.ExternalProductIDStr)
		if plan != nil {
			if plan.ExternalProvider != "" {
				sourceKey = plan.ExternalProvider
				if sourceKey == "third_party_api" {
					sourceKey = fulfillment.ProviderInsightX
				}
			}
			if plan.ExternalProductIDStr != "" {
				externalID = plan.ExternalProductIDStr
			}
		}
		if externalID == "" && prod.ExternalProductID > 0 {
			externalID = strconv.FormatInt(prod.ExternalProductID, 10)
		}
		if externalID == "" || qty <= 1 {
			return 0, false
		}
		var sp model.SupplierProduct
		if err := l.svcCtx.DB.WithContext(l.ctx).
			Where("source_key = ? AND external_id = ?", sourceKey, externalID).First(&sp).Error; err != nil {
			return 0, false
		}
		var tiers []fulfillment.ProviderPriceTierDTO
		if sp.TiersJSON == "" || json.Unmarshal([]byte(sp.TiersJSON), &tiers) != nil || len(tiers) == 0 {
			return 0, false
		}
		best := -1
		for i := range tiers {
			if tiers[i].Min <= qty && (best == -1 || tiers[i].Min > tiers[best].Min) {
				best = i
			}
		}
		if best == -1 || tiers[best].PriceUSD <= 0 {
			return 0, false
		}
		var src model.SupplierSource
		margin := 25.0
		if err := l.svcCtx.DB.WithContext(l.ctx).Where("`key` = ?", sourceKey).First(&src).Error; err == nil && src.MarginPercent > 0 {
			margin = src.MarginPercent
		}
		_ = margin
		return tiers[best].PriceUSD, true
	}
	resolveTierSellingPrice := func(prod *model.Product, plan *types.ProductPlan, qty int, fallbackPrice int64) (int64, float64) {
		tierCost, ok := resolveTierCost(prod, plan, qty)
		if !ok {
			return fallbackPrice, prod.BaseCostUSD
		}
		sourceKey := strings.TrimSpace(prod.ExternalProvider)
		if sourceKey == "" || sourceKey == "third_party_api" {
			sourceKey = fulfillment.ProviderInsightX
		}
		if plan != nil && plan.ExternalProvider != "" {
			sourceKey = plan.ExternalProvider
			if sourceKey == "third_party_api" {
				sourceKey = fulfillment.ProviderInsightX
			}
		}
		var src model.SupplierSource
		margin := 25.0
		if err := l.svcCtx.DB.WithContext(l.ctx).Where("`key` = ?", sourceKey).First(&src).Error; err == nil && src.MarginPercent > 0 {
			margin = src.MarginPercent
		}
		eff := pricing.Resolve(l.svcCtx.DB.WithContext(l.ctx), sourceKey, prod.GroupTag, prod.ID.String(), pricing.Effective{MarginPercent: margin, RoundingStep: 500})
		_, price := pricing.Calculate(tierCost, effectiveUSDRate, eff)
		if price > 0 {
			return price, tierCost
		}
		return fallbackPrice, prod.BaseCostUSD
	}

	validateStock := func(prod *model.Product, qty int) error {
		if prod.StockMode == "out_of_stock" {
			return xerr.NewErrCodeMsg(xerr.OutOfStock, fmt.Sprintf("محصول «%s» در حال حاضر ناموجود است و امکان خرید وجود ندارد", prod.TitleFA))
		}
		if prod.StockMode == "always_in_stock" {
			return nil
		}
		if prod.StockMode == "manual" {
			if prod.ManualStock <= 0 {
				return xerr.NewErrCodeMsg(xerr.OutOfStock, fmt.Sprintf("محصول «%s» در حال حاضر ناموجود است (موجودی صفر)", prod.TitleFA))
			}
			if prod.ManualStock < qty {
				return xerr.NewErrCodeMsg(xerr.OutOfStock, fmt.Sprintf("موجودی محصول «%s» کافی نمی‌باشد (موجودی فعلی: %d عدد)", prod.TitleFA, prod.ManualStock))
			}
			return nil
		}
		// If third-party instant bot product (linked to external supplier with an external product ID)
		isThirdPartyBot := (prod.ExternalProductID > 0 || prod.ExternalProductIDStr != "") &&
			(prod.DeliveryStrategy == "third_party_instant" || (prod.ExternalProvider != "" && prod.ExternalProvider != "manual_vault"))
		if isThirdPartyBot {
			if prod.ManualStock <= 0 {
				return xerr.NewErrCodeMsg(xerr.OutOfStock, fmt.Sprintf("محصول «%s» در حال حاضر ناموجود است (موجودی صفر)", prod.TitleFA))
			}
			if prod.ManualStock < qty {
				return xerr.NewErrCodeMsg(xerr.OutOfStock, fmt.Sprintf("موجودی محصول «%s» کافی نمی‌باشد (موجودی فعلی: %d عدد)", prod.TitleFA, prod.ManualStock))
			}
			return nil
		}
		// Local inventory instant delivery (keys/links stored in inventory_items)
		if prod.DeliveryType == model.DeliveryInstant {
			var count int64
			l.svcCtx.DB.WithContext(l.ctx).Model(&model.InventoryItem{}).
				Where("product_id = ? AND status = ?", prod.ID, model.InventoryAvailable).
				Count(&count)
			if count <= 0 {
				return xerr.NewErrCodeMsg(xerr.OutOfStock, fmt.Sprintf("محصول «%s» در حال حاضر ناموجود است (موجودی صفر)", prod.TitleFA))
			}
			if count < int64(qty) {
				return xerr.NewErrCodeMsg(xerr.OutOfStock, fmt.Sprintf("موجودی کلیدهای محصول «%s» کافی نمی‌باشد (موجودی فعلی: %d عدد)", prod.TitleFA, count))
			}
		}
		return nil
	}

	if len(req.Items) > 0 {
		for _, it := range req.Items {
			pID, err := uuid.Parse(it.ProductID)
			if err != nil {
				return nil, xerr.NewErrCodeMsg(xerr.InvalidParams, "شناسه کالا معتبر نیست. شماره مجازی را از بخش شماره‌ها بخرید.")
			}
			qty := it.Quantity
			if qty <= 0 {
				qty = 1
			}
			var prod model.Product
			if err := l.svcCtx.DB.WithContext(l.ctx).Where("id = ? AND is_active = ?", pID, true).First(&prod).Error; err == nil {
				if err := validateStock(&prod, qty); err != nil {
					return nil, err
				}
				planPrice, planObj := resolvePlan(&prod, it.PlanID)
				if it.PlanID != "" && planObj == nil {
					return nil, xerr.NewErrCodeMsg(xerr.InvalidParams, "پلن انتخاب‌شده دیگر در دسترس نیست. محصول را دوباره انتخاب کنید.")
				}
				unitPrice, costOverride := resolveTierSellingPrice(&prod, planObj, qty, planPrice)
				entries = append(entries, itemEntry{
					Product:    prod,
					Quantity:   qty,
					PriceToman: unitPrice,
					CostUSD:    costOverride,
					PlanID:     it.PlanID,
					Plan:       planObj,
				})
			} else {
				return nil, xerr.NewErrMsg("یکی از کالاهای سبد در دسترس نیست. سبد را به‌روز کنید.")
			}
		}
	} else if req.ProductID != "" {
		pID, err := uuid.Parse(req.ProductID)
		if err == nil {
			var prod model.Product
			if err := l.svcCtx.DB.WithContext(l.ctx).Where("id = ? AND is_active = ?", pID, true).First(&prod).Error; err == nil {
				if err := validateStock(&prod, 1); err != nil {
					return nil, err
				}
				planPrice, planObj := resolvePlan(&prod, req.PlanID)
				if req.PlanID != "" && planObj == nil {
					return nil, xerr.NewErrCodeMsg(xerr.InvalidParams, "پلن انتخاب‌شده دیگر در دسترس نیست. محصول را دوباره انتخاب کنید.")
				}
				unitPrice, costOverride := resolveTierSellingPrice(&prod, planObj, 1, planPrice)
				entries = append(entries, itemEntry{
					Product:    prod,
					Quantity:   1,
					PriceToman: unitPrice,
					CostUSD:    costOverride,
					PlanID:     req.PlanID,
					Plan:       planObj,
				})
			}
		}
	}

	if len(entries) == 0 {
		return nil, xerr.NewErrMsg("هیچ محصول معتبری در سبد خرید یافت نشد")
	}

	// 2. Compute Subtotal
	var subtotalToman int64
	for _, entry := range entries {
		subtotalToman += entry.PriceToman * int64(entry.Quantity)
	}

	// Resolve authenticated customer for loyalty and per-user coupon checks.
	var authCustomer *model.Customer
	if req.AuthCustomerID != nil {
		var ac model.Customer
		if err := l.svcCtx.DB.WithContext(l.ctx).
			Where("id = ? AND is_active = ?", *req.AuthCustomerID, true).First(&ac).Error; err != nil {
			return nil, xerr.NewErrMsg("حساب کاربری در دسترس نیست. دوباره وارد شوید")
		}
		authCustomer = &ac
		req.CustomerPhone = strings.TrimSpace(ac.Phone)
		if isSyntheticPhone(req.CustomerPhone) {
			req.CustomerPhone = ""
		}
		if email := strings.TrimSpace(ac.Email); email != "" {
			req.CustomerEmail = email
		} else if req.CustomerPhone == "" {
			return nil, xerr.NewErrMsg("لطفاً ایمیل یا شماره موبایل حساب را تکمیل کنید")
		}
	}

	// 3. Process Coupon if provided
	var couponDiscountToman int64
	var appliedCoupon *model.Coupon
	if req.CouponCode != "" {
		code := strings.ToUpper(strings.TrimSpace(req.CouponCode))
		var c model.Coupon
		if err := l.svcCtx.DB.WithContext(l.ctx).Where("code = ? AND is_active = ?", code, true).First(&c).Error; err == nil {
			now := time.Now()
			valid := true
			if c.StartsAt != nil && now.Before(*c.StartsAt) {
				valid = false
			}
			if c.ExpiresAt != nil && now.After(*c.ExpiresAt) {
				valid = false
			}
			if c.MaxUsage > 0 && c.CurrentUsage >= c.MaxUsage {
				valid = false
			}
			if c.MinOrderAmountToman > 0 && subtotalToman < c.MinOrderAmountToman {
				valid = false
			}
			if c.Category != "" && c.Category != "all" {
				categoryMatched := false
				for _, entry := range entries {
					if strings.EqualFold(string(entry.Product.Category), c.Category) {
						categoryMatched = true
						break
					}
				}
				if !categoryMatched {
					valid = false
				}
			}
			if c.PerUserLimit > 0 {
				var usedCount int64
				db := l.svcCtx.DB.WithContext(l.ctx)
				usage := db.Model(&model.CouponUsage{}).Where("coupon_id = ?", c.ID)
				if authCustomer != nil {
					orders := db.Model(&model.Order{}).Select("id").Where("customer_id = ?", authCustomer.ID)
					usage = usage.Where("(order_id IN (?) OR (customer_phone <> '' AND customer_phone = ?))", orders, req.CustomerPhone)
				} else {
					usage = usage.Where("customer_phone = ?", req.CustomerPhone)
				}
				if err := usage.Count(&usedCount).Error; err != nil || usedCount >= int64(c.PerUserLimit) {
					valid = false
				}
			}
			if valid {
				if c.DiscountType == model.DiscountTypePercentage {
					couponDiscountToman = (subtotalToman * c.DiscountValue) / 100
					if c.MaxDiscountToman > 0 && couponDiscountToman > c.MaxDiscountToman {
						couponDiscountToman = c.MaxDiscountToman
					}
				} else {
					couponDiscountToman = c.DiscountValue
				}
				if couponDiscountToman > subtotalToman {
					couponDiscountToman = subtotalToman
				}
				appliedCoupon = &c
			}
		}
	}

	// 4. Resolve Dynamic Customer Loyalty Tier & VIP Automatic Discount
	customerTierCode := "bronze"
	priorityScore := 0
	var loyaltyDiscountToman int64 = 0

	var loyaltySetting model.SystemSetting
	loyaltyActive := true
	if err := l.svcCtx.DB.WithContext(l.ctx).Where("category = ? AND `key` = ?", "loyalty", "loyalty_enabled").First(&loyaltySetting).Error; err == nil {
		val := strings.ToLower(strings.TrimSpace(loyaltySetting.Value))
		if val == "false" || val == "disabled" || val == "coming_soon" {
			loyaltyActive = false
		}
	}

	if loyaltyActive && authCustomer != nil {
		if authCustomer.Tier != "" {
			customerTierCode = strings.ToLower(authCustomer.Tier)
		}
	}

	if loyaltyActive {
		// Fetch dynamic tier configuration from database (zero hardcoding)
		var activeTier model.LoyaltyTier
		if err := l.svcCtx.DB.WithContext(l.ctx).Where("code = ? AND is_active = ?", customerTierCode, true).First(&activeTier).Error; err == nil {
			priorityScore = activeTier.QueuePriority
			if activeTier.DiscountPercent > 0 {
				loyaltyDiscountToman = int64(float64(subtotalToman) * (activeTier.DiscountPercent / 100.0))
			}
		}
	}

	totalDiscountToman := couponDiscountToman + loyaltyDiscountToman
	if totalDiscountToman > subtotalToman {
		totalDiscountToman = subtotalToman
	}

	totalAmountToman := subtotalToman - totalDiscountToman
	if totalAmountToman < 0 {
		totalAmountToman = 0
	}

	accessToken, err := generateSecureToken()
	if err != nil {
		return nil, xerr.NewErrCode(xerr.ERROR)
	}
	orderNumber, err := generateOrderNumber()
	if err != nil {
		return nil, xerr.NewErrCode(xerr.ERROR)
	}
	payPingToken := ""
	var payPingCfg payment.PayPingConfig
	if req.PaymentMethod == string(model.PaymentMethodPayping) {
		var paypingGW model.Payment
		if err := l.svcCtx.DB.WithContext(l.ctx).Where("platform = ?", model.PlatformPayPing).First(&paypingGW).Error; err != nil || !paypingGW.Enable {
			return nil, xerr.NewErrMsg("درگاه پرداخت پی‌پینگ پیکربندی نشده است")
		}
		payPingCfg = payment.ParsePayPingConfig(paypingGW.Config)
		payPingToken = payPingCfg.Token
		if payPingToken == "" {
			return nil, xerr.NewErrMsg("درگاه پرداخت پی‌پینگ پیکربندی نشده است (توکن خالی است)")
		}
	}
	expiresAt := time.Now().Add(20 * time.Minute)
	primaryDeliveryType := entries[0].Product.DeliveryType

	var createdOrder model.Order

	type pendingFulfillment struct {
		itemID            uuid.UUID
		orderID           uuid.UUID
		productID         uuid.UUID
		quantity          int
		overrideSource    string
		overrideExternal  string
		overrideNumericID int64
		customerEmail     string
		customerPassword  string
		customerNotes     string
	}
	var pendingFulfillments []pendingFulfillment

	txErr := l.svcCtx.DB.WithContext(l.ctx).Transaction(func(tx *gorm.DB) error {
		orderID := uuid.New()
		now := time.Now()

		// If payment is via wallet balance, verify and debit customer
		isPaid := false
		var payingCustomer *model.Customer
		if req.PaymentMethod == string(model.PaymentMethodBalance) {
			var cust model.Customer
			var findErr error
			if req.AuthCustomerID == nil {
				return xerr.NewErrMsg("جهت پرداخت از موجودی کیف پول، لطفاً ابتدا وارد حساب کاربری خود شوید")
			}
			findErr = tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("id = ? AND is_active = ?", *req.AuthCustomerID, true).First(&cust).Error
			if findErr != nil {
				return xerr.NewErrMsg("حساب کاربری یافت نشد یا غیرفعال است")
			}
			if cust.BalanceToman < totalAmountToman {
				return xerr.NewErrMsg(fmt.Sprintf("موجودی کیف پول شما (%d تومان) برای پرداخت این سفارش (%d تومان) کافی نیست", cust.BalanceToman, totalAmountToman))
			}
			cust.BalanceToman -= totalAmountToman
			if err := tx.Save(&cust).Error; err != nil {
				return err
			}
			payingCustomer = &cust
			isPaid = true
		}

		// Prepare Order Items and reserve inventory where applicable
		var orderItems []model.OrderItem
		for _, entry := range entries {
			prod := entry.Product
			effectiveStrategy := prod.DeliveryStrategy
			effectiveProvider := prod.ExternalProvider
			externalProdID := prod.ExternalProductID
			externalProdIDStr := prod.ExternalProductIDStr
			costUSD := prod.BaseCostUSD
			if entry.CostUSD > 0 {
				costUSD = entry.CostUSD
			}

			// Plan-level granular override (e.g. Gemini 6m instant vs 18m manual or different bot)
			if entry.Plan != nil {
				if entry.Plan.DeliveryStrategy != "" {
					effectiveStrategy = entry.Plan.DeliveryStrategy
				}
				if entry.Plan.ExternalProvider != "" {
					effectiveProvider = entry.Plan.ExternalProvider
				}
				if entry.Plan.ExternalProductIDStr != "" {
					externalProdIDStr = entry.Plan.ExternalProductIDStr
				}
				if entry.Plan.ExternalProductID > 0 {
					externalProdID = entry.Plan.ExternalProductID
				}
				if entry.Plan.BaseCostUSD > 0 {
					costUSD = entry.Plan.BaseCostUSD
				}
			}

			if effectiveStrategy == "" || effectiveStrategy == "auto" {
				if externalProdID > 0 || externalProdIDStr != "" {
					effectiveStrategy = "third_party_instant"
				} else if prod.DeliveryType == model.DeliveryInstant {
					effectiveStrategy = "local_inventory"
				} else {
					effectiveStrategy = "manual_operator"
				}
			}

			itemCount := entry.Quantity
			aggregateQty := false
			hasCandidates := l.svcCtx.FulfillmentManager.HasSupplierCandidates(tx, prod)
			planOverrideSource, planOverrideExternal, planOverrideNumeric := "", "", int64(0)
			if entry.Plan != nil && (entry.Plan.ExternalProvider != "" || entry.Plan.ExternalProductIDStr != "" || entry.Plan.ExternalProductID > 0) {
				planOverrideSource = entry.Plan.ExternalProvider
				planOverrideExternal = entry.Plan.ExternalProductIDStr
				planOverrideNumeric = entry.Plan.ExternalProductID
			}
			if effectiveStrategy == "third_party_instant" && (hasCandidates || externalProdID > 0 || externalProdIDStr != "") {
				itemCount = 1
				aggregateQty = true
			}
			for q := 0; q < itemCount; q++ {
				itemID := uuid.New()
				itemQuantity := 1
				if aggregateQty {
					itemQuantity = entry.Quantity
				}
				var reservedItemID *uuid.UUID
				deliveredPayload := ""
				deliveredPayloadType := prod.DeliveredPayloadType
				if deliveredPayloadType == "" {
					deliveredPayloadType = "license_code"
				}
				externalOrderID := ""
				instructions := prod.Instructions

				if effectiveStrategy == "local_inventory" {
					var item model.InventoryItem
					err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
						Where("product_id = ? AND status = ?", prod.ID, model.InventoryAvailable).
						First(&item).Error
					if err != nil {
						return xerr.NewErrCode(xerr.OutOfStock)
					}

					if isPaid {
						item.Status = model.InventorySold
						item.SoldAt = &now
						item.DeliveredAt = &now
					} else {
						reservedUntil := expiresAt
						item.Status = model.InventoryReserved
						item.ReservedUntil = &reservedUntil
					}
					item.ReservedOrderID = &orderID
					if err := tx.Save(&item).Error; err != nil {
						return err
					}
					reservedItemID = &item.ID

					if isPaid {
						dec, decErr := l.svcCtx.Vault.Decrypt(item.PayloadEncrypted)
						if decErr == nil {
							deliveredPayload = dec
						}
					}
				} else if effectiveStrategy == "third_party_instant" && isPaid && (hasCandidates || externalProdID > 0 || externalProdIDStr != "") {
					// Third-party supplier calls are executed AFTER the transaction commits.
					pendingFulfillments = append(pendingFulfillments, pendingFulfillment{
						itemID:            itemID,
						orderID:           orderID,
						productID:         prod.ID,
						quantity:          itemQuantity,
						overrideSource:    planOverrideSource,
						overrideExternal:  planOverrideExternal,
						overrideNumericID: planOverrideNumeric,
						customerEmail:     req.CustomerAccountEmail,
						customerPassword:  req.CustomerAccountPassword,
						customerNotes:     req.CustomerNotes,
					})
				}

				costToman := int64(costUSD * float64(effectiveUSDRate))

				customerInput := ""
				if req.CustomerNotes != "" {
					customerInput = req.CustomerNotes
				}

				// Identify the exact catalog revision and the effective unit price after tiers.
				version := fmt.Sprintf("v1:%d:%d", prod.UpdatedAt.UTC().UnixNano(), entry.PriceToman)
				var offerID *string
				if entry.Plan != nil {
					offerID = &entry.Plan.ID
				}
				orderItems = append(orderItems, model.OrderItem{
					OfferPlanID: offerID, PriceVersion: &version,
					ID:                   itemID,
					OrderID:              orderID,
					ProductID:            prod.ID,
					InventoryItemID:      reservedItemID,
					ProductTitle:         prod.TitleFA,
					ProductSlug:          prod.Slug,
					DeliveryType:         prod.DeliveryType,
					UnitPriceToman:       entry.PriceToman,
					Quantity:             itemQuantity,
					SubtotalToman:        entry.PriceToman * int64(itemQuantity),
					CostUSD:              costUSD,
					CostToman:            costToman,
					SourceKey:            effectiveProvider,
					DeliveredPayload:     deliveredPayload,
					DeliveredPayloadType: deliveredPayloadType,
					ExternalOrderID:      externalOrderID,
					ExternalProvider:     effectiveProvider,
					CustomerInputData:    customerInput,
					Instructions:         instructions,
				})
			}
		}

		// Encrypt credentials if on-account upgrade
		var encryptedCreds string
		if req.CustomerAccountEmail != "" {
			plainCreds := fmt.Sprintf("Email: %s | Pass: %s | Notes: %s",
				req.CustomerAccountEmail, req.CustomerAccountPassword, req.CustomerNotes)
			enc, encErr := l.svcCtx.Vault.Encrypt(plainCreds)
			if encErr == nil {
				encryptedCreds = enc
			}
		}

		initialStatus := model.OrderPendingPayment
		var paidAtTime *time.Time
		var completedAtTime *time.Time

		if isPaid {
			paidAtTime = &now

			// Decrement manual stock for products with manual stock mode
			for _, entry := range entries {
				if entry.Product.StockMode == "manual" {
					var currentProd model.Product
					if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", entry.Product.ID).First(&currentProd).Error; err != nil {
						return err
					}
					newStock := currentProd.ManualStock - entry.Quantity
					if newStock < 0 {
						newStock = 0
					}
					if err := tx.Model(&currentProd).Update("manual_stock", newStock).Error; err != nil {
						return err
					}
				}
			}

			if len(pendingFulfillments) > 0 {
				initialStatus = model.OrderProcessing
			} else {
				// Check if all items are instantly fulfilled
				allInstantDelivered := true
				for _, oi := range orderItems {
					if oi.DeliveredPayload == "" {
						allInstantDelivered = false
						break
					}
				}
				if allInstantDelivered {
					initialStatus = model.OrderCompleted
					completedAtTime = &now
				} else {
					// Graceful fail-safe fallback to Operator Queue (Mode C)
					initialStatus = model.OrderInQueue
				}
			}
		}

		isCorp := false
		if req.IsCorporate != nil {
			isCorp = *req.IsCorporate
		} else if payingCustomer != nil && payingCustomer.IsCorporate {
			isCorp = true
		}

		compName := req.CompanyName
		natID := req.NationalID
		econCode := req.EconomicCode
		regNo := req.RegistrationNo
		postCode := req.PostalCode
		buyerAddr := req.BuyerAddress
		buyerPhone := req.BuyerPhone

		if payingCustomer != nil && payingCustomer.IsCorporate {
			if compName == "" {
				compName = payingCustomer.CompanyName
			}
			if natID == "" {
				natID = payingCustomer.NationalID
			}
			if econCode == "" {
				econCode = payingCustomer.EconomicCode
			}
			if regNo == "" {
				regNo = payingCustomer.RegistrationNo
			}
			if postCode == "" {
				postCode = payingCustomer.PostalCode
			}
			if buyerAddr == "" {
				buyerAddr = payingCustomer.CompanyAddress
			}
			if buyerPhone == "" {
				buyerPhone = payingCustomer.CompanyPhone
			}
		}

		var orderCustomerID *uuid.UUID
		if payingCustomer != nil {
			id := payingCustomer.ID
			orderCustomerID = &id
		} else if req.AuthCustomerID != nil {
			id := *req.AuthCustomerID
			orderCustomerID = &id
		}

		order := model.Order{
			ID:                           orderID,
			OrderNumber:                  orderNumber,
			CustomerID:                   orderCustomerID,
			CustomerPhone:                req.CustomerPhone,
			CustomerEmail:                req.CustomerEmail,
			AccessToken:                  accessToken,
			Status:                       initialStatus,
			DeliveryType:                 primaryDeliveryType,
			SubtotalAmountToman:          subtotalToman,
			DiscountAmountToman:          totalDiscountToman,
			LoyaltyDiscountToman:         loyaltyDiscountToman,
			CustomerTier:                 customerTierCode,
			PriorityScore:                priorityScore,
			CouponCode:                   req.CouponCode,
			ReferralCode:                 req.ReferralCode,
			TotalAmountToman:             totalAmountToman,
			PaymentMethod:                model.PaymentMethod(req.PaymentMethod),
			PaidAt:                       paidAtTime,
			CompletedAt:                  completedAtTime,
			ExpiresAt:                    expiresAt,
			CustomerCredentialsEncrypted: encryptedCreds,
			TwoFactorStatus:              model.TwoFactorIdle,
			IsCorporate:                  isCorp,
			CompanyName:                  compName,
			NationalID:                   natID,
			EconomicCode:                 econCode,
			RegistrationNo:               regNo,
			PostalCode:                   postCode,
			BuyerAddress:                 buyerAddr,
			BuyerPhone:                   buyerPhone,
			Items:                        orderItems,
		}

		if err := tx.Create(&order).Error; err != nil {
			return err
		}

		// Coupon usage and referral commission are recorded exactly once for paid orders
		if isPaid {
			if err := l.applyCouponUsage(tx, appliedCoupon, req.CustomerPhone, orderID, couponDiscountToman, now); err != nil {
				return err
			}
			var payingID *uuid.UUID
			if payingCustomer != nil {
				id := payingCustomer.ID
				payingID = &id
			} else if req.AuthCustomerID != nil {
				id := *req.AuthCustomerID
				payingID = &id
			}
			if err := l.applyReferralCommission(tx, req.ReferralCode, orderID, req.CustomerPhone, payingID, totalAmountToman, now); err != nil {
				return err
			}
		}

		// Financial transaction log
		txnStatus := model.TxStatusPending
		if isPaid {
			txnStatus = model.TxStatusSuccess
		}
		_ = audit.RecordTransaction(l.ctx, tx, &model.Transaction{
			OrderID:         &order.ID,
			OrderType:       model.TxTypeStoreOrder,
			CustomerPhone:   order.CustomerPhone,
			CustomerEmail:   order.CustomerEmail,
			AmountToman:     order.TotalAmountToman,
			PaymentPlatform: model.PaymentPlatform(order.PaymentMethod),
			PaymentRefID:    order.PaymentRefID,
			Status:          txnStatus,
			Description:     fmt.Sprintf("سفارش فروشگاهی #%s (%d آیتم)", order.OrderNumber, len(orderItems)),
		})

		createdOrder = order
		return nil
	})

	if txErr != nil {
		return nil, txErr
	}

	// Fulfill third-party supplier items AFTER transaction commit using multi-source routing.
	if len(pendingFulfillments) > 0 {
		fulfilRate := pricing.EffectiveUSDRate(l.svcCtx.DB.WithContext(l.ctx))
		for _, pf := range pendingFulfillments {
			var fullProd model.Product
			if err := l.svcCtx.DB.WithContext(l.ctx).Where("id = ?", pf.productID).First(&fullProd).Error; err != nil {
				continue
			}
			botReq := fulfillment.ProviderOrderRequest{
				Quantity:         pf.quantity,
				IdempotencyKey:   fmt.Sprintf("%s_%s", pf.orderID.String(), pf.itemID.String()),
				OrderID:          pf.orderID.String(),
				OrderItemID:      pf.itemID.String(),
				CustomerEmail:    pf.customerEmail,
				CustomerPassword: pf.customerPassword,
				TelegramUsername: pf.customerNotes,
			}
			orderRes, usedSource, oErr := l.svcCtx.FulfillmentManager.FulfillWithRouting(
				l.svcCtx.DB.WithContext(l.ctx), fullProd, pf.overrideSource, pf.overrideExternal, pf.overrideNumericID, botReq,
			)
			if oErr != nil || orderRes == nil || !orderRes.Success || (orderRes.DeliveredPayload == "" && orderRes.OrderID == "") {
				continue
			}
			updates := map[string]interface{}{
				"external_order_id": orderRes.OrderID,
				"external_provider": usedSource,
				"source_key":        usedSource,
				"cost_usd":          orderRes.TotalCostUSD,
				"cost_toman":        int64(orderRes.TotalCostUSD * float64(fulfilRate)),
			}
			if orderRes.DeliveredPayload != "" {
				updates["delivered_payload"] = orderRes.DeliveredPayload
				updates["delivered_payload_type"] = orderRes.PayloadType
			}
			if orderRes.Instructions != "" {
				updates["instructions"] = orderRes.Instructions
			}
			_ = l.svcCtx.DB.WithContext(l.ctx).Model(&model.OrderItem{}).Where("id = ?", pf.itemID).Updates(updates).Error
		}

		var allItems []model.OrderItem
		if err := l.svcCtx.DB.WithContext(l.ctx).Where("order_id = ?", createdOrder.ID).Find(&allItems).Error; err == nil {
			allDelivered := len(allItems) > 0
			for _, it := range allItems {
				if it.DeliveredPayload == "" {
					allDelivered = false
					break
				}
			}
			now := time.Now()
			statusUpdates := map[string]interface{}{"status": model.OrderInQueue, "updated_at": now}
			if allDelivered {
				statusUpdates["status"] = model.OrderCompleted
				statusUpdates["completed_at"] = &now
				createdOrder.CompletedAt = &now
			}
			createdOrder.Status = statusUpdates["status"].(model.OrderStatus)
			_ = l.svcCtx.DB.WithContext(l.ctx).Model(&model.Order{}).Where("id = ?", createdOrder.ID).Updates(statusUpdates).Error
			createdOrder.Items = allItems
		}
	}

	// Recalculate customer loyalty tier if paid
	if createdOrder.Status == model.OrderPaid || createdOrder.Status == model.OrderCompleted {
		l.refreshOrderLoyalty(&createdOrder)
	}

	// Dispatch Pattern SMS upon instant delivery & completion
	if createdOrder.Status == model.OrderCompleted && createdOrder.CustomerPhone != "" {
		payload := ""
		if len(createdOrder.Items) > 0 {
			payload = createdOrder.Items[0].DeliveredPayload
			if payload == "" {
				payload = createdOrder.Items[0].ProductTitle
			}
		}
		notifier := notification.NewSMSPatternNotifier(l.svcCtx)
		notifier.SendOrderCompletedAsync(createdOrder.CustomerPhone, createdOrder.OrderNumber, payload)
	}

	paymentURL := fmt.Sprintf("/checkout/pay/%s?token=%s", createdOrder.ID.String(), accessToken)
	if createdOrder.PaymentMethod == model.PaymentMethodPayping {
		// PayPing v3 POSTs the callback to this backend endpoint; it verifies and
		// redirects the browser to the /track page.
		returnURL := fmt.Sprintf("/api/v1/payments/verify/payping?order_no=%s&token=%s", createdOrder.OrderNumber, accessToken)
		if domain := strings.TrimRight(strings.TrimSpace(l.svcCtx.Config.Site.Domain), "/"); domain != "" {
			returnURL = domain + returnURL
		}
		ppClient := l.svcCtx.PayPingClient
		if payPingCfg.Endpoint != "" || payPingCfg.Proxy != "" {
			ppClient = payment.NewClientWithConfig(payPingCfg)
		}
		code, gotoURL, ppErr := ppClient.RequestPayment(l.ctx, payPingToken, payment.PayPingCreateRequest{
			Amount:        createdOrder.TotalAmountToman,
			PayerIdentity: createdOrder.CustomerPhone,
			Description:   fmt.Sprintf("خرید سفارش #%s از فروشگاه", createdOrder.OrderNumber),
			ReturnUrl:     returnURL,
			ClientRefId:   createdOrder.OrderNumber,
			IsReversible:  payPingCfg.Reversible,
			IsBlocked:     payPingCfg.Blocked,
		})
		if ppErr != nil || gotoURL == "" || code == "" {
			_ = l.svcCtx.DB.WithContext(l.ctx).Transaction(func(tx *gorm.DB) error {
				res := tx.Model(&model.Order{}).
					Where("id = ? AND status = ?", createdOrder.ID, model.OrderPendingPayment).
					Updates(map[string]interface{}{"status": model.OrderCancelled, "updated_at": time.Now()})
				if res.Error == nil && res.RowsAffected > 0 {
					_ = l.releaseOrderReservations(tx, createdOrder.ID)
				}
				return nil
			})
			if ppErr != nil {
				log.Printf("⚠️ [PayPing] create payment failed for order %s: %v", createdOrder.OrderNumber, ppErr)
			}
			return nil, xerr.NewErrMsg("ایجاد پرداخت در درگاه پی‌پینگ ناموفق بود. لطفاً دوباره تلاش کنید یا با پشتیبانی تماس بگیرید")
		}
		paymentURL = gotoURL
		_ = l.svcCtx.DB.WithContext(l.ctx).Model(&createdOrder).Update("payment_authority", code).Error
	}

	return &types.CreateOrderResponse{
		OrderID:             createdOrder.ID.String(),
		OrderNumber:         createdOrder.OrderNumber,
		AccessToken:         createdOrder.AccessToken,
		SubtotalAmountToman: createdOrder.SubtotalAmountToman,
		DiscountAmountToman: createdOrder.DiscountAmountToman,
		TotalAmountToman:    createdOrder.TotalAmountToman,
		PaymentMethod:       string(createdOrder.PaymentMethod),
		PaymentURL:          paymentURL,
		ExpiresAt:           createdOrder.ExpiresAt,
	}, nil
}

func (l *OrderLogic) GetOrderDetail(orderIDOrNo string, token string) (*types.OrderDetailResponse, error) {
	var order model.Order
	query := l.svcCtx.DB.WithContext(l.ctx).Preload("Items")

	if orderUUID, err := uuid.Parse(orderIDOrNo); err == nil {
		query = query.Where("id = ?", orderUUID)
	} else {
		query = query.Where("order_number = ?", orderIDOrNo)
	}

	if err := query.First(&order).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.OrderNotFound)
	}

	tokenMatches := token != "" && order.AccessToken == token

	maskedPhone := order.CustomerPhone
	if !tokenMatches && len(maskedPhone) >= 7 {
		maskedPhone = maskedPhone[:4] + "***" + maskedPhone[len(maskedPhone)-4:]
	}

	resp := &types.OrderDetailResponse{
		OrderID:              order.ID.String(),
		OrderNumber:          order.OrderNumber,
		Status:               string(order.Status),
		DeliveryType:         string(order.DeliveryType),
		SubtotalAmountToman:  order.SubtotalAmountToman,
		DiscountAmountToman:  order.DiscountAmountToman,
		CouponCode:           order.CouponCode,
		TotalAmountToman:     order.TotalAmountToman,
		CustomerPhone:        maskedPhone,
		PaymentMethod:        string(order.PaymentMethod),
		CreatedAt:            order.CreatedAt,
		PaidAt:               order.PaidAt,
		CompletedAt:          order.CompletedAt,
		TwoFactorPrompt:      order.TwoFactorPrompt,
		TwoFactorStatus:      string(order.TwoFactorStatus),
		TwoFactorRequestedAt: order.TwoFactorRequestedAt,
	}

	// If the order is paid or completed AND token matches, decrypt any fulfilled items
	isDelivered := order.Status == model.OrderPaid || order.Status == model.OrderCompleted
	var deliveredDTOs []types.DeliveredItemDTO
	for _, item := range order.Items {
		payloadText := ""
		if isDelivered && tokenMatches {
			if item.InventoryItemID != nil {
				var invItem model.InventoryItem
				if err := l.svcCtx.DB.WithContext(l.ctx).Where("id = ?", *item.InventoryItemID).First(&invItem).Error; err == nil {
					decrypted, decErr := l.svcCtx.Vault.Decrypt(invItem.PayloadEncrypted)
					if decErr == nil {
						payloadText = decrypted
					}
				}
			} else if item.DeliveredPayload != "" {
				payloadText = item.DeliveredPayload
			}
		}

		instructionsText := ""
		if tokenMatches {
			instructionsText = item.Instructions
		}
		deliveredDTOs = append(deliveredDTOs, types.DeliveredItemDTO{
			ProductTitle: item.ProductTitle,
			ProductSlug:  item.ProductSlug,
			DeliveryType: string(item.DeliveryType),
			Payload:      payloadText,
			Instructions: instructionsText,
		})
	}
	resp.DeliveredItems = deliveredDTOs

	return resp, nil
}

func (l *OrderLogic) SubmitTwoFactor(orderIDOrNo string, token string, code string) error {
	if strings.TrimSpace(token) == "" {
		return xerr.NewErrCodeMsg(xerr.InvalidAccessToken, "توکن دسترسی سفارش الزامی است")
	}
	var order model.Order
	query := l.svcCtx.DB.WithContext(l.ctx).Where("access_token = ?", token)

	if orderUUID, err := uuid.Parse(orderIDOrNo); err == nil {
		query = query.Where("id = ?", orderUUID)
	} else {
		query = query.Where("order_number = ?", orderIDOrNo)
	}

	if err := query.First(&order).Error; err != nil {
		return xerr.NewErrCode(xerr.OrderNotFound)
	}

	if order.TwoFactorStatus != model.TwoFactorRequested {
		return xerr.NewErrCodeMsg(xerr.OrderInvalidStatus, "در حال حاضر نیازی به کد تایید دومرحله‌ای نیست")
	}

	order.TwoFactorCode = code
	order.TwoFactorStatus = model.TwoFactorSubmitted

	if err := l.svcCtx.DB.WithContext(l.ctx).Save(&order).Error; err != nil {
		return xerr.NewErrCode(xerr.DatabaseError)
	}

	return nil
}

// CheckCartStock inspects real-time stock availability for a list of cart items before payment
func (l *OrderLogic) CheckCartStock(req *types.CheckCartStockRequest) (*types.CheckCartStockResponse, error) {
	resp := &types.CheckCartStockResponse{
		AllInStock:      true,
		OutOfStockItems: make([]types.OutOfStockItemDTO, 0),
	}

	for _, it := range req.Items {
		prodUUID, err := uuid.Parse(it.ProductID)
		if err != nil {
			resp.AllInStock = false
			resp.OutOfStockItems = append(resp.OutOfStockItems, types.OutOfStockItemDTO{ProductID: it.ProductID, ProductTitle: "قلم پشتیبانی‌نشده", Reason: "شناسه کالا معتبر نیست. شماره مجازی را از بخش شماره‌ها بخرید."})
			continue
		}
		var prod model.Product
		if err := l.svcCtx.DB.WithContext(l.ctx).Where("id = ? AND is_active = ?", prodUUID, true).First(&prod).Error; err != nil {
			resp.AllInStock = false
			resp.OutOfStockItems = append(resp.OutOfStockItems, types.OutOfStockItemDTO{
				ProductID:    it.ProductID,
				ProductTitle: "محصول نامشخص",
				Reason:       "محصول در کاتالوگ فروشگاه یافت نشد",
			})
			continue
		}

		if !prod.IsActive || prod.StockMode == "out_of_stock" {
			resp.AllInStock = false
			resp.OutOfStockItems = append(resp.OutOfStockItems, types.OutOfStockItemDTO{
				ProductID:    it.ProductID,
				ProductTitle: prod.TitleFA,
				Reason:       "این محصول در حال حاضر غیرفعال یا ناموجود است",
			})
			continue
		}

		if prod.StockMode == "always_in_stock" {
			continue
		}

		if prod.StockMode == "manual" {
			if prod.ManualStock < it.Quantity {
				resp.AllInStock = false
				resp.OutOfStockItems = append(resp.OutOfStockItems, types.OutOfStockItemDTO{
					ProductID:    it.ProductID,
					ProductTitle: prod.TitleFA,
					Reason:       fmt.Sprintf("موجودی ناکافی (موجودی فعلی: %d عدد)", prod.ManualStock),
				})
			}
			continue
		}

		// Instant delivery checks
		if prod.DeliveryType == model.DeliveryInstant {
			isThirdPartyBot := l.svcCtx.FulfillmentManager.HasSupplierCandidates(l.svcCtx.DB.WithContext(l.ctx), prod)
			if isThirdPartyBot {
				// Live check primary candidate catalog cache
				providerKey := prod.ExternalProvider
				if providerKey == "" || providerKey == "third_party_api" {
					providerKey = fulfillment.ProviderInsightX
				}
				pcfg, _ := fulfillment.LoadProviderConfig(l.svcCtx.DB.WithContext(l.ctx), providerKey)
				if pcfg.APIKey != "" {
					items, gerr := l.svcCtx.FulfillmentManager.GetCatalog(providerKey, pcfg, false)
					if gerr == nil {
						found := false
						inStock := false
						for _, bi := range items {
							if (prod.ExternalProductIDStr != "" && bi.ID == prod.ExternalProductIDStr) ||
								(prod.ExternalProductID > 0 && bi.NumericID == prod.ExternalProductID) {
								found = true
								inStock = bi.InStock || bi.Unlimited || bi.Stock >= int64(it.Quantity)
								break
							}
						}
						if found && !inStock {
							resp.AllInStock = false
							resp.OutOfStockItems = append(resp.OutOfStockItems, types.OutOfStockItemDTO{
								ProductID:    it.ProductID,
								ProductTitle: prod.TitleFA,
								Reason:       "موجودی این سرویس در انبار تامین‌کننده به اتمام رسیده است",
							})
						}
					}
				} else if prod.ManualStock < it.Quantity {
					resp.AllInStock = false
					resp.OutOfStockItems = append(resp.OutOfStockItems, types.OutOfStockItemDTO{
						ProductID:    it.ProductID,
						ProductTitle: prod.TitleFA,
						Reason:       "موجودی این محصول در حال حاضر کافی نیست",
					})
				}
			} else {
				var count int64
				l.svcCtx.DB.WithContext(l.ctx).Model(&model.InventoryItem{}).
					Where("product_id = ? AND status = ?", prod.ID, model.InventoryAvailable).
					Count(&count)
				if count < int64(it.Quantity) {
					resp.AllInStock = false
					resp.OutOfStockItems = append(resp.OutOfStockItems, types.OutOfStockItemDTO{
						ProductID:    it.ProductID,
						ProductTitle: prod.TitleFA,
						Reason:       "کلیدهای آماده در مخزن انبار برای این تعداد کافی نیست",
					})
				}
			}
		}
	}

	return resp, nil
}

// VerifyPayPingCallback processes PayPing gateway return callbacks.
// Security invariants:
//   - callbacks must carry the order access token (present in our ReturnUrl)
//   - authority code is matched against the stored payment authority
//   - payment is verified with PayPing v3 before state transition
//   - paid transition is claimed atomically to avoid duplicate processing
//   - supplier fulfillment runs outside the DB transaction with multi-source failover
func (l *OrderLogic) VerifyPayPingCallback(req *types.PayPingCallbackRequest) (*types.OrderDetailResponse, string, error) {
	var order model.Order
	query := l.svcCtx.DB.WithContext(l.ctx).Preload("Items")

	if req.ClientRefID != "" {
		query = query.Where("order_number = ?", req.ClientRefID)
	} else if req.PaymentCode != "" || req.Code != "" {
		authority := req.PaymentCode
		if authority == "" {
			authority = req.Code
		}
		query = query.Where("payment_authority = ?", authority)
	} else {
		return nil, "", fmt.Errorf("شناسه پیگیری یا کد تراکنش ارائه نشده است")
	}

	if err := query.First(&order).Error; err != nil {
		return nil, "", fmt.Errorf("سفارش مربوط به این تراکنش یافت نشد")
	}

	orderNo := order.OrderNumber
	if req.Token == "" || order.AccessToken == "" ||
		subtle.ConstantTimeCompare([]byte(req.Token), []byte(order.AccessToken)) != 1 {
		return nil, orderNo, xerr.NewErrCodeMsg(xerr.InvalidAccessToken, "توکن دسترسی سفارش نامعتبر است")
	}

	callbackCode := req.PaymentCode
	if callbackCode == "" {
		callbackCode = req.Code
	}
	if callbackCode != "" && order.PaymentAuthority != "" && callbackCode != order.PaymentAuthority {
		return nil, orderNo, xerr.NewErrMsg("کد تراکنش با سفارش مطابقت ندارد")
	}

	if order.PaymentMethod != model.PaymentMethodPayping {
		return nil, orderNo, fmt.Errorf("روش پرداخت سفارش معتبر نیست")
	}
	if order.Status == model.OrderPaid || order.Status == model.OrderCompleted || (order.PaidAt != nil && order.PaymentRefID != "") {
		detail, _ := l.GetOrderDetail(orderNo, req.Token)
		return detail, orderNo, nil
	}

	if order.Status != model.OrderPendingPayment {
		return nil, orderNo, fmt.Errorf("این سفارش در انتظار پرداخت نیست")
	}
	statusLower := strings.ToLower(strings.TrimSpace(req.Status))
	explicitFail := statusLower == "0" || statusLower == "cancelled" || statusLower == "canceled" || statusLower == "failed" || statusLower == "error"
	hasIdentifier := req.PaymentRefID > 0 || (req.RefID != "" && req.RefID != "0") || callbackCode != ""
	isCancelled := explicitFail || !hasIdentifier

	if isCancelled {
		now := time.Now()
		_ = l.svcCtx.DB.WithContext(l.ctx).Transaction(func(tx *gorm.DB) error {
			res := tx.Model(&model.Order{}).
				Where("id = ? AND status = ?", order.ID, model.OrderPendingPayment).
				Updates(map[string]interface{}{"status": model.OrderCancelled, "updated_at": now})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return nil
			}
			if err := l.releaseOrderReservations(tx, order.ID); err != nil {
				return err
			}
			return audit.RecordTransaction(l.ctx, tx, &model.Transaction{
				OrderID:         &order.ID,
				OrderType:       model.TxTypeStoreOrder,
				CustomerPhone:   order.CustomerPhone,
				CustomerEmail:   order.CustomerEmail,
				AmountToman:     order.TotalAmountToman,
				PaymentPlatform: model.PlatformPayPing,
				Status:          model.TxStatusCancelled,
				Description:     fmt.Sprintf("تراکنش پی‌پینگ برای سفارش #%s توسط کاربر لغو گردید", order.OrderNumber),
				CreatedAt:       now,
			})
		})
		detail, _ := l.GetOrderDetail(orderNo, req.Token)
		return detail, orderNo, fmt.Errorf("پرداخت لغو شد یا بازگشت ناموفق بود")
	}

	paymentRefID := req.PaymentRefID
	if paymentRefID <= 0 && req.RefID != "" {
		if parsed, pErr := strconv.ParseInt(strings.TrimSpace(req.RefID), 10, 64); pErr == nil {
			paymentRefID = parsed
		}
	}
	paymentCode := callbackCode
	if paymentCode == "" {
		paymentCode = order.PaymentAuthority
	}
	if paymentRefID <= 0 || paymentCode == "" {
		return nil, orderNo, fmt.Errorf("اطلاعات تایید تراکنش پی‌پینگ ناقص است")
	}
	if req.Amount > 0 && req.Amount != order.TotalAmountToman {
		return nil, orderNo, fmt.Errorf("مبلغ تراکنش با مبلغ سفارش مطابقت ندارد")
	}

	var paypingGW model.Payment
	var ppCfg payment.PayPingConfig
	if err := l.svcCtx.DB.WithContext(l.ctx).Where("platform = ?", model.PlatformPayPing).First(&paypingGW).Error; err == nil {
		ppCfg = payment.ParsePayPingConfig(paypingGW.Config)
	}
	if strings.TrimSpace(ppCfg.Token) == "" {
		return nil, orderNo, fmt.Errorf("درگاه پرداخت پی‌پینگ پیکربندی نشده است")
	}
	ppClient := l.svcCtx.PayPingClient
	if ppCfg.Endpoint != "" || ppCfg.Proxy != "" {
		ppClient = payment.NewClientWithConfig(ppCfg)
	}

	if order.PaymentMethod != model.PaymentMethodPayping || order.PaymentAuthority == "" || order.PaymentAuthority != paymentCode {
		return nil, orderNo, fmt.Errorf("درگاه یا کد پرداخت با سفارش یکسان نیست")
	}
	verifyRes, verifyStatus, verifyErr := ppClient.VerifyWithRetry(l.ctx, ppCfg.Token, payment.PayPingVerifyRequest{
		PaymentRefId: paymentRefID, PaymentCode: paymentCode, Amount: order.TotalAmountToman,
	})
	if verifyErr != nil || verifyStatus != http.StatusOK || verifyRes == nil {
		if verifyStatus == http.StatusAccepted || verifyStatus == http.StatusBadGateway || verifyStatus == http.StatusConflict || verifyStatus == 0 || verifyStatus >= 500 {
			return nil, orderNo, ErrPaymentReview
		}
		return nil, orderNo, fmt.Errorf("پرداخت نیاز به بررسی دارد. پیش از پرداخت دوباره با پشتیبانی تماس بگیرید")
	}
	if verifyRes.Amount != order.TotalAmountToman || verifyRes.PaymentRefId != paymentRefID || verifyRes.ClientRefId != orderNo || verifyRes.Code != paymentCode {
		return nil, orderNo, fmt.Errorf("اطلاعات تأیید درگاه با سفارش مطابقت ندارد")
	}
	now := time.Now()
	refIDStr := strconv.FormatInt(paymentRefID, 10)
	updates := map[string]interface{}{
		"status":         model.OrderPaid,
		"paid_at":        &now,
		"payment_ref_id": refIDStr,
		"updated_at":     now,
	}
	if verifyRes != nil && verifyRes.CardNumber != "" {
		updates["operator_notes"] = fmt.Sprintf("کارت پرداخت: %s", verifyRes.CardNumber)
	}
	claim := l.svcCtx.DB.WithContext(l.ctx).Model(&model.Order{}).
		Where("id = ? AND status = ? AND paid_at IS NULL", order.ID, model.OrderPendingPayment).
		Updates(updates)
	if claim.Error != nil {
		return nil, orderNo, xerr.NewErrCode(xerr.DatabaseError)
	}
	if claim.RowsAffected == 0 {
		var current model.Order
		if err := l.svcCtx.DB.WithContext(l.ctx).First(&current, "id = ?", order.ID).Error; err != nil || current.PaidAt == nil || current.PaymentRefID != refIDStr {
			return nil, orderNo, ErrPaymentReview
		}
		detail, _ := l.GetOrderDetail(orderNo, req.Token)
		return detail, orderNo, nil
	}

	var fullOrder model.Order
	if err := l.svcCtx.DB.WithContext(l.ctx).Preload("Items").Where("id = ?", order.ID).First(&fullOrder).Error; err != nil {
		return nil, orderNo, xerr.NewErrCode(xerr.DatabaseError)
	}
	fullOrder.Status = model.OrderPaid
	fullOrder.PaidAt = &now
	fullOrder.PaymentRefID = refIDStr

	settleErr := l.svcCtx.DB.WithContext(l.ctx).Transaction(func(tx *gorm.DB) error {
		if err := l.settleReservedInventory(tx, &fullOrder, now); err != nil {
			return err
		}
		if err := l.decrementManualStock(tx, &fullOrder); err != nil {
			return err
		}
		if err := l.applyCouponUsageByCode(tx, fullOrder.CouponCode, fullOrder.CustomerPhone, fullOrder.ID, fullOrder.DiscountAmountToman, now); err != nil {
			return err
		}
		var custID *uuid.UUID
		if fullOrder.CustomerID != nil {
			custID = fullOrder.CustomerID
		} else if fullOrder.CustomerPhone != "" {
			var c model.Customer
			if err := tx.Where("phone = ?", fullOrder.CustomerPhone).First(&c).Error; err == nil {
				custID = &c.ID
			}
		}
		return l.applyReferralCommission(tx, fullOrder.ReferralCode, fullOrder.ID, fullOrder.CustomerPhone, custID, fullOrder.TotalAmountToman, now)
	})
	if settleErr != nil {
		log.Printf("⚠️ [PayPing] settlement failed for order %s: %v", orderNo, settleErr)
	}

	allDelivered := true
	fulfilRate := pricing.EffectiveUSDRate(l.svcCtx.DB.WithContext(l.ctx))
	for i := range fullOrder.Items {
		item := &fullOrder.Items[i]
		if item.DeliveredPayload != "" {
			continue
		}

		var fullProd model.Product
		if err := l.svcCtx.DB.WithContext(l.ctx).Where("id = ?", item.ProductID).First(&fullProd).Error; err != nil {
			allDelivered = false
			continue
		}
		if fullProd.DeliveryType != model.DeliveryInstant {
			allDelivered = false
			continue
		}
		if fullProd.ExternalProductID <= 0 && fullProd.ExternalProductIDStr == "" &&
			!l.svcCtx.FulfillmentManager.HasSupplierCandidates(l.svcCtx.DB.WithContext(l.ctx), fullProd) {
			allDelivered = false
			continue
		}

		itemQty := item.Quantity
		if itemQty <= 0 {
			itemQty = 1
		}
		botReq := fulfillment.ProviderOrderRequest{
			Quantity:       itemQty,
			IdempotencyKey: fmt.Sprintf("%s_%s", fullOrder.ID.String(), item.ID.String()),
			OrderID:        fullOrder.ID.String(),
			OrderItemID:    item.ID.String(),
			CustomerEmail:  fullOrder.CustomerEmail,
		}
		orderRes, usedSource, oErr := l.svcCtx.FulfillmentManager.FulfillWithRouting(
			l.svcCtx.DB.WithContext(l.ctx), fullProd, "", "", 0, botReq,
		)
		if oErr != nil || orderRes == nil || !orderRes.Success || (orderRes.DeliveredPayload == "" && orderRes.OrderID == "") {
			allDelivered = false
			continue
		}

		item.DeliveredPayload = orderRes.DeliveredPayload
		if orderRes.PayloadType != "" && item.DeliveredPayload != "" {
			item.DeliveredPayloadType = orderRes.PayloadType
		}
		item.ExternalOrderID = orderRes.OrderID
		item.ExternalProvider = usedSource
		if orderRes.Instructions != "" {
			item.Instructions = orderRes.Instructions
		}
		upd := map[string]interface{}{
			"external_order_id": item.ExternalOrderID,
			"external_provider": usedSource,
			"source_key":        usedSource,
			"cost_usd":          orderRes.TotalCostUSD,
			"cost_toman":        int64(orderRes.TotalCostUSD * float64(fulfilRate)),
			"instructions":      item.Instructions,
		}
		if item.DeliveredPayload != "" {
			upd["delivered_payload"] = item.DeliveredPayload
			upd["delivered_payload_type"] = item.DeliveredPayloadType
		}
		if err := l.svcCtx.DB.WithContext(l.ctx).Model(&model.OrderItem{}).
			Where("id = ?", item.ID).Updates(upd).Error; err != nil {
			log.Printf("⚠️ [PayPing] failed to save fulfilled item %s: %v", item.ID, err)
		}
		if item.DeliveredPayload == "" {
			allDelivered = false
		}
	}

	statusUpdates := map[string]interface{}{
		"status":     model.OrderInQueue,
		"updated_at": now,
	}
	if allDelivered && len(fullOrder.Items) > 0 && settleErr == nil {
		statusUpdates["status"] = model.OrderCompleted
		statusUpdates["completed_at"] = &now
		fullOrder.Status = model.OrderCompleted
		fullOrder.CompletedAt = &now
	} else {
		fullOrder.Status = model.OrderInQueue
	}
	if err := l.svcCtx.DB.WithContext(l.ctx).Model(&model.Order{}).Where("id = ?", fullOrder.ID).Updates(statusUpdates).Error; err != nil {
		log.Printf("⚠️ [PayPing] failed to update final status for order %s: %v", orderNo, err)
	}

	_ = audit.RecordTransaction(l.ctx, l.svcCtx.DB.WithContext(l.ctx), &model.Transaction{
		OrderID:         &fullOrder.ID,
		OrderType:       model.TxTypeStoreOrder,
		CustomerPhone:   fullOrder.CustomerPhone,
		CustomerEmail:   fullOrder.CustomerEmail,
		AmountToman:     fullOrder.TotalAmountToman,
		PaymentPlatform: model.PlatformPayPing,
		PaymentRefID:    refIDStr,
		Status:          model.TxStatusSuccess,
		Description:     fmt.Sprintf("پرداخت موفق درگاه پی‌پینگ برای سفارش #%s", fullOrder.OrderNumber),
		CreatedAt:       now,
	})

	l.refreshOrderLoyalty(&fullOrder)

	if fullOrder.Status == model.OrderCompleted && fullOrder.CustomerPhone != "" {
		payload := ""
		if len(fullOrder.Items) > 0 {
			payload = fullOrder.Items[0].DeliveredPayload
			if payload == "" {
				payload = fullOrder.Items[0].ProductTitle
			}
		}
		notifier := notification.NewSMSPatternNotifier(l.svcCtx)
		notifier.SendOrderCompletedAsync(fullOrder.CustomerPhone, fullOrder.OrderNumber, payload)
	}

	detail, _ := l.GetOrderDetail(orderNo, req.Token)
	return detail, orderNo, nil
}
