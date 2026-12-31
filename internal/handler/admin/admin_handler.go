package admin

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/EbadiDev/anahix-server/internal/logic/admin"
	"github.com/EbadiDev/anahix-server/internal/logic/audit"
	"github.com/EbadiDev/anahix-server/internal/logic/notification"
	"github.com/EbadiDev/anahix-server/internal/logic/public"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/result"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type AdminHandler struct {
	svcCtx *svc.ServiceContext
}

func (h *AdminHandler) CheckIPStatus(c *gin.Context) {
	l := admin.NewAuthLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.CheckIPStatus(c.ClientIP())
	result.HttpResult(c, resp, err)
}

func NewAdminHandler(svcCtx *svc.ServiceContext) *AdminHandler {
	return &AdminHandler{svcCtx: svcCtx}
}

func getAdminID(c *gin.Context) *uuid.UUID {
	idStr := c.GetString("admin_id")
	if idStr == "" {
		return nil
	}
	u, err := uuid.Parse(idStr)
	if err != nil {
		return nil
	}
	return &u
}

func (h *AdminHandler) Login(c *gin.Context) {
	var req types.AdminLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewAuthLogic(c.Request.Context(), h.svcCtx)
	resp, failure, err := l.Login(&req, c.ClientIP(), c.Request.UserAgent())
	if err != nil {
		result.HttpResultWithErrorData(c, failure, err)
		return
	}
	result.HttpResult(c, resp, nil)
}

func (h *AdminHandler) ExchangeCustomerToken(c *gin.Context) {
	custIDVal, exists := c.Get("customer_id")
	if !exists {
		c.AbortWithStatusJSON(http.StatusUnauthorized, result.Error(xerr.Unauthorized, "لطفاً ابتدا وارد حساب کاربری خود شوید"))
		return
	}
	custIDStr, _ := custIDVal.(string)

	l := admin.NewAuthLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ExchangeCustomerToken(custIDStr, c.ClientIP(), c.Request.UserAgent())
	if err != nil {
		result.HttpResult(c, nil, err)
		return
	}
	result.HttpResult(c, resp, nil)
}

func (h *AdminHandler) BulkImportInventory(c *gin.Context) {
	var req types.BulkImportInventoryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewInventoryLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.BulkImport(&req)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "BULK_IMPORT_INVENTORY", "inventory", "", fmt.Sprintf("واردسازی دسته‌ای موجودی اکانت (%d قلم)", len(req.Items)), req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) ListQueueOrders(c *gin.Context) {
	status := c.Query("status")
	deliveryType := c.Query("delivery_type")

	l := admin.NewOrderDeskLogic(c.Request.Context(), h.svcCtx)
	orders, err := l.ListQueueOrders(status, deliveryType)
	result.HttpResult(c, orders, err)
}

func (h *AdminHandler) GetOrderDetail(c *gin.Context) {
	orderID := c.Param("order_id")
	l := admin.NewOrderDeskLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetOrderDetail(orderID)
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) RequestTwoFactor(c *gin.Context) {
	orderID := c.Param("order_id")
	var req types.RequestTwoFactorRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewOrderDeskLogic(c.Request.Context(), h.svcCtx)
	err := l.RequestTwoFactor(orderID, &req)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "OPERATOR_REQUEST_2FA", "order", orderID, fmt.Sprintf("ارسال درخواست کد تایید دو مرحله‌ای (2FA) برای سفارش #%s", orderID), req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, gin.H{"status": "two_factor_requested"}, err)
}

func (h *AdminHandler) CompleteOrder(c *gin.Context) {
	orderID := c.Param("order_id")
	var req types.CompleteOrderRequest
	_ = c.ShouldBindJSON(&req)

	l := admin.NewOrderDeskLogic(c.Request.Context(), h.svcCtx)
	err := l.CompleteOrder(orderID, &req)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "OPERATOR_COMPLETE_ORDER", "order", orderID, fmt.Sprintf("تکمیل و تحویل نهایی سفارش دستی #%s", orderID), req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, gin.H{"status": "completed"}, err)
}

func (h *AdminHandler) RetryOrderBotFulfillment(c *gin.Context) {
	orderID := c.Param("order_id")
	l := admin.NewOrderDeskLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.RetryOrderBotFulfillment(orderID)
	if err == nil && resp != nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "OPERATOR_RETRY_BOT", "order", orderID, fmt.Sprintf("تلاش مجدد و صدور خودکار سفارش #%s از ربات", orderID), resp, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) ListProducts(c *gin.Context) {
	l := admin.NewProductAdminLogic(c.Request.Context(), h.svcCtx)
	products, err := l.ListProducts()
	result.HttpResult(c, products, err)
}

func (h *AdminHandler) CreateProduct(c *gin.Context) {
	var p types.AdminCreateProductRequest
	if err := c.ShouldBindJSON(&p); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewProductAdminLogic(c.Request.Context(), h.svcCtx)
	created, err := l.CreateFromEditor(&p)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "CREATE_PRODUCT", "product", created.ID.String(), fmt.Sprintf("ایجاد محصول جدید: %s (%s)", created.TitleFA, created.Slug), created, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, created, err)
}

func (h *AdminHandler) UpdateProduct(c *gin.Context) {
	idStr := c.Param("id")
	prodID, err := uuid.Parse(idStr)
	if err != nil {
		result.ParamErrorResult(c, fmt.Errorf("شناسه محصول نامعتبر است"))
		return
	}

	var req types.AdminUpdateProductRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewProductAdminLogic(c.Request.Context(), h.svcCtx)
	updated, err := l.UpdateProduct(prodID, &req)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "UPDATE_PRODUCT", "product", updated.ID.String(), fmt.Sprintf("ویرایش محصول: %s (%s)", updated.TitleFA, updated.Slug), updated, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, updated, err)
}

func (h *AdminHandler) DeleteProduct(c *gin.Context) {
	idStr := c.Param("id")
	prodID, err := uuid.Parse(idStr)
	if err != nil {
		result.ParamErrorResult(c, fmt.Errorf("شناسه محصول نامعتبر است"))
		return
	}

	l := admin.NewProductAdminLogic(c.Request.Context(), h.svcCtx)
	deleted, err := l.DeleteProduct(prodID)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "DELETE_PRODUCT", "product", prodID.String(), fmt.Sprintf("حذف محصول: %s (%s)", deleted.TitleFA, deleted.Slug), nil, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, gin.H{"deleted": true, "id": prodID.String()}, err)
}

func (h *AdminHandler) GetProduct(c *gin.Context) {
	idStr := c.Param("id")
	prodID, err := uuid.Parse(idStr)
	if err != nil {
		result.ParamErrorResult(c, fmt.Errorf("شناسه محصول نامعتبر است"))
		return
	}

	l := admin.NewProductAdminLogic(c.Request.Context(), h.svcCtx)
	p, err := l.GetProduct(prodID)
	result.HttpResult(c, p, err)
}

func (h *AdminHandler) GetVirtualNumberSettings(c *gin.Context) {
	l := admin.NewVirtualNumberAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetSettings()
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) GetFiveSimSettings(c *gin.Context) {
	h.GetVirtualNumberSettings(c)
}

func (h *AdminHandler) UpdateVirtualNumberSettings(c *gin.Context) {
	var req types.UpdateVirtualNumberSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewVirtualNumberAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.UpdateSettings(&req)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "UPDATE_VN_SETTINGS", "virtual_numbers", "", "به‌روزرسانی تنظیمات و نرخ‌های سامانه شماره‌های مجازی", req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) UpdateFiveSimSettings(c *gin.Context) {
	h.UpdateVirtualNumberSettings(c)
}

func (h *AdminHandler) ListVirtualOrders(c *gin.Context) {
	l := admin.NewVirtualNumberAdminLogic(c.Request.Context(), h.svcCtx)
	page, _ := strconv.Atoi(c.Query("page"))
	if page < 1 || page > 100000 {
		page = 1
	}
	orders, err := l.ListVirtualOrders(page)
	result.HttpResult(c, orders, err)
}

// Delivery Engine & Instant Fulfillment Provider Handlers

func (h *AdminHandler) GetInstantDeliverySettings(c *gin.Context) {
	l := admin.NewDeliveryEngineLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetInstantDeliverySettings()
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) GetInsightXSettings(c *gin.Context) {
	h.GetInstantDeliverySettings(c)
}

func (h *AdminHandler) UpdateInstantDeliverySettings(c *gin.Context) {
	var req types.UpdateInstantDeliverySettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewDeliveryEngineLogic(c.Request.Context(), h.svcCtx)
	err := l.UpdateInstantDeliverySettings(&req)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "UPDATE_DELIVERY_SETTINGS", "delivery_engine", "", "به‌روزرسانی تنظیمات موتور تحویل آنی آناهیکس", req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, gin.H{"status": "ok"}, err)
}

func (h *AdminHandler) UpdateInsightXSettings(c *gin.Context) {
	h.UpdateInstantDeliverySettings(c)
}

func (h *AdminHandler) ListProviderCatalog(c *gin.Context) {
	l := admin.NewDeliveryEngineLogic(c.Request.Context(), h.svcCtx)
	prods, err := l.ListProviderCatalog()
	result.HttpResult(c, prods, err)
}

func (h *AdminHandler) ListInsightXProducts(c *gin.Context) {
	h.ListProviderCatalog(c)
}

func (h *AdminHandler) ListProductGroups(c *gin.Context) {
	l := admin.NewDeliveryEngineLogic(c.Request.Context(), h.svcCtx)
	groups, err := l.ListProductGroups()
	result.HttpResult(c, groups, err)
}

func (h *AdminHandler) UpdateGroupDeliveryStrategy(c *gin.Context) {
	var req types.UpdateGroupStrategyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewDeliveryEngineLogic(c.Request.Context(), h.svcCtx)
	err := l.UpdateGroupDeliveryStrategy(&req)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "UPDATE_GROUP_STRATEGY", "delivery_engine", req.GroupTag, fmt.Sprintf("تغییر استراتژی تحویل گروه %s به %s", req.GroupTag, req.DeliveryStrategy), req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, gin.H{"status": "ok"}, err)
}

func (h *AdminHandler) DeleteProductGroup(c *gin.Context) {
	groupTag := c.Param("group_tag")
	l := admin.NewDeliveryEngineLogic(c.Request.Context(), h.svcCtx)
	err := l.DeleteProductGroup(groupTag)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "DELETE_PRODUCT_GROUP", "delivery_engine", groupTag, fmt.Sprintf("حذف گروه برند %s و ارجاع محصولات به عمومی", groupTag), nil, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, gin.H{"status": "deleted"}, err)
}

func (h *AdminHandler) LinkProductProvider(c *gin.Context) {
	var req types.LinkProductProviderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewDeliveryEngineLogic(c.Request.Context(), h.svcCtx)
	err := l.LinkProductToProvider(&req)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "LINK_PRODUCT_PROVIDER", "delivery_engine", req.ProductID, fmt.Sprintf("اتصال محصول %s به مخزن لایسنس #%d", req.ProductID, req.ExternalProductID), req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, gin.H{"status": "ok"}, err)
}

func (h *AdminHandler) LinkProductInsightX(c *gin.Context) {
	h.LinkProductProvider(c)
}

func (h *AdminHandler) ListPricingRules(c *gin.Context) {
	l := admin.NewPricingAdminLogic(c.Request.Context(), h.svcCtx)
	rules, err := l.List()
	result.HttpResult(c, rules, err)
}

func (h *AdminHandler) CreatePricingRule(c *gin.Context) {
	var req types.UpsertPricingRuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	l := admin.NewPricingAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.Create(&req)
	if err == nil && resp != nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "CREATE_PRICING_RULE", "pricing", resp.ID.String(), fmt.Sprintf("ایجاد قانون قیمت‌گذاری %s", resp.Name), req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) UpdatePricingRule(c *gin.Context) {
	id := c.Param("id")
	var req types.UpsertPricingRuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	l := admin.NewPricingAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.Update(id, &req)
	if err == nil && resp != nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "UPDATE_PRICING_RULE", "pricing", id, fmt.Sprintf("به‌روزرسانی قانون قیمت‌گذاری %s", resp.Name), req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) DeletePricingRule(c *gin.Context) {
	id := c.Param("id")
	l := admin.NewPricingAdminLogic(c.Request.Context(), h.svcCtx)
	err := l.Delete(id)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "DELETE_PRICING_RULE", "pricing", id, "حذف قانون قیمت‌گذاری", nil, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, gin.H{"deleted": true}, err)
}

func (h *AdminHandler) ListSupplierProducts(c *gin.Context) {
	source := c.Query("provider")
	if source == "" {
		source = c.Query("source")
	}
	l := admin.NewDeliveryEngineLogic(c.Request.Context(), h.svcCtx)
	items, err := l.ListSupplierProducts(source)
	result.HttpResult(c, items, err)
}

func (h *AdminHandler) ListBotProviderSettings(c *gin.Context) {
	l := admin.NewDeliveryEngineLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ListBotProviderSettings()
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) UpdateBotProviderSettings(c *gin.Context) {
	var req types.UpdateBotProviderSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewDeliveryEngineLogic(c.Request.Context(), h.svcCtx)
	err := l.UpdateBotProviderSettings(&req)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "UPDATE_BOT_SETTINGS", "delivery_engine", req.Key, fmt.Sprintf("به‌روزرسانی تنظیمات ربات %s", req.Key), req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, gin.H{"status": "ok"}, err)
}

func (h *AdminHandler) TestBotProviderConnection(c *gin.Context) {
	var req types.TestBotProviderConnectionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewDeliveryEngineLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.TestBotProviderConnection(&req)
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) GetBotCatalog(c *gin.Context) {
	providerKey := c.DefaultQuery("provider", "insightx")
	forceRefresh := c.Query("refresh") == "true"

	l := admin.NewDeliveryEngineLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetBotCatalog(providerKey, forceRefresh)
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) SyncInventoryWithBots(c *gin.Context) {
	l := admin.NewDeliveryEngineLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.SyncInventoryWithBots()
	if err == nil && resp != nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "SYNC_BOT_INVENTORY", "delivery_engine", "", fmt.Sprintf("همگام‌سازی موجودی انبار با ربات‌ها (%d محصول)", resp.SyncedProductsCount), nil, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) ImportBotProduct(c *gin.Context) {
	var req types.ImportBotProductRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewDeliveryEngineLogic(c.Request.Context(), h.svcCtx)
	prod, err := l.ImportBotProduct(&req)
	if err == nil && prod != nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "IMPORT_BOT_PRODUCT", "catalog", prod.ID.String(), fmt.Sprintf("ایمپورت محصول %s از ربات %s", prod.TitleFA, req.ProviderKey), req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, prod, err)
}

func (h *AdminHandler) ListStoreCategories(c *gin.Context) {
	l := admin.NewDeliveryEngineLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ListStoreCategories()
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) CreateStoreCategory(c *gin.Context) {
	var req types.CreateStoreCategoryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewDeliveryEngineLogic(c.Request.Context(), h.svcCtx)
	err := l.CreateStoreCategory(&req)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "CREATE_STORE_CATEGORY", "categories", req.Slug, fmt.Sprintf("ایجاد دسته‌بندی %s", req.TitleFA), req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, gin.H{"status": "ok"}, err)
}

func (h *AdminHandler) UpdateStoreCategory(c *gin.Context) {
	id := c.Param("id")
	var req types.UpdateStoreCategoryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewDeliveryEngineLogic(c.Request.Context(), h.svcCtx)
	err := l.UpdateStoreCategory(id, &req)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "UPDATE_STORE_CATEGORY", "categories", id, fmt.Sprintf("به‌روزرسانی دسته‌بندی %s", req.TitleFA), req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, gin.H{"status": "ok"}, err)
}

func (h *AdminHandler) DeleteStoreCategory(c *gin.Context) {
	id := c.Param("id")
	l := admin.NewDeliveryEngineLogic(c.Request.Context(), h.svcCtx)
	err := l.DeleteStoreCategory(id)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "DELETE_STORE_CATEGORY", "categories", id, "حذف دسته‌بندی فروشگاه", nil, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, gin.H{"status": "ok"}, err)
}

// Audit & Transaction Log Endpoints

func (h *AdminHandler) ListTransactions(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "25"))
	search := c.Query("search")
	status := c.Query("status")
	orderType := c.Query("order_type")
	paymentPlatform := c.Query("payment_platform")

	l := admin.NewAuditLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ListTransactions(page, pageSize, search, status, orderType, paymentPlatform)
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) UpdateTransactionStatus(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	var req struct {
		Status string `json:"status" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewAuditLogic(c.Request.Context(), h.svcCtx)
	err := l.UpdateTransactionStatus(id, req.Status)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "UPDATE_TX_STATUS", "transaction", id, fmt.Sprintf("تغییر وضعیت تراکنش به (%s)", req.Status), req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, gin.H{"updated": true}, err)
}

func (h *AdminHandler) ListAdminActions(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "25"))
	search := c.Query("search")
	action := c.Query("action")
	resource := c.Query("resource")
	adminUsername := c.Query("admin_username")

	l := admin.NewAuditLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ListAdminActions(page, pageSize, search, action, resource, adminUsername)
	result.HttpResult(c, resp, err)
}

// SMS.ir Gateway Settings Endpoints

func (h *AdminHandler) GetSMSSettings(c *gin.Context) {
	l := admin.NewSMSSettingsLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetSMSSettings()
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) UpdateSMSSettings(c *gin.Context) {
	var req types.UpdateSMSSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewSMSSettingsLogic(c.Request.Context(), h.svcCtx)
	err := l.UpdateSMSSettings(&req, c.GetString("username"))
	result.HttpResult(c, gin.H{"status": "ok"}, err)
}

func (h *AdminHandler) SendTestSMS(c *gin.Context) {
	var req types.SendTestSMSRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewSMSSettingsLogic(c.Request.Context(), h.svcCtx)
	err := l.SendTestSMS(&req, c.GetString("username"))
	result.HttpResult(c, gin.H{"status": "sent", "message": "پیامک آزمایشی با موفقیت ارسال شد"}, err)
}

// Inventory Management Handlers

func (h *AdminHandler) GetInventoryStats(c *gin.Context) {
	l := admin.NewInventoryLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetStats()
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) ListInventory(c *gin.Context) {
	productID := c.Query("product_id")
	status := c.Query("status")
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))

	l := admin.NewInventoryLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ListInventory(productID, status, page, pageSize)
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) ReplaceKey(c *gin.Context) {
	var req types.ReplaceKeyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewInventoryLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ReplaceKey(&req)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "REPLACE_INVENTORY_KEY", "inventory", req.OldInventoryItemID, fmt.Sprintf("جایگزینی کلید لایسنس برای سفارش #%s (علت: %s)", req.OrderID, req.Reason), req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) ExportKeys(c *gin.Context) {
	productID := c.Query("product_id")
	status := c.Query("status")

	l := admin.NewInventoryLogic(c.Request.Context(), h.svcCtx)
	keys, err := l.ExportKeys(productID, status)
	result.HttpResult(c, gin.H{"keys": keys, "count": len(keys)}, err)
}

// Coupon Management Handlers

func (h *AdminHandler) ListCoupons(c *gin.Context) {
	l := admin.NewCouponAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ListCoupons()
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) CreateCoupon(c *gin.Context) {
	var req types.CreateCouponRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewCouponAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.CreateCoupon(&req)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "CREATE_COUPON", "coupon", resp.ID, fmt.Sprintf("ایجاد کد تخفیف جدید (%s)", resp.Code), req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) UpdateCoupon(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	var req types.UpdateCouponRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewCouponAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.UpdateCoupon(id, &req)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "UPDATE_COUPON", "coupon", id, fmt.Sprintf("ویرایش کد تخفیف (%s)", id), req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) DeleteCoupon(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	l := admin.NewCouponAdminLogic(c.Request.Context(), h.svcCtx)
	err := l.DeleteCoupon(id)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "DELETE_COUPON", "coupon", id, fmt.Sprintf("حذف کد تخفیف (%s)", id), nil, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, gin.H{"deleted": true}, err)
}

func (h *AdminHandler) ToggleCoupon(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	l := admin.NewCouponAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ToggleCoupon(id)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "TOGGLE_COUPON", "coupon", id, fmt.Sprintf("تغییر وضعیت فعال‌بودن کد تخفیف (%s)", id), nil, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, resp, err)
}

// Review Management Handlers

func (h *AdminHandler) ListReviews(c *gin.Context) {
	var req types.AdminReviewListRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewReviewAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ListReviews(&req)
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) UpdateReviewStatus(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	var req types.AdminUpdateReviewStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	adminUsername := c.GetString("username")
	l := admin.NewReviewAdminLogic(c.Request.Context(), h.svcCtx)
	err := l.UpdateReviewStatus(id, req.Status, req.RejectionReason, adminUsername)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), adminUsername, "UPDATE_REVIEW_STATUS", "review", id, fmt.Sprintf("تغییر وضعیت نظر به %s", req.Status), req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, gin.H{"status": req.Status}, err)
}

func (h *AdminHandler) ReplyReview(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	var req types.AdminReplyReviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	adminUsername := c.GetString("username")
	l := admin.NewReviewAdminLogic(c.Request.Context(), h.svcCtx)
	err := l.ReplyReview(id, req.Reply, req.Author, adminUsername)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), adminUsername, "REPLY_REVIEW", "review", id, "ارسال پاسخ رسمی پشتیبانی به نظر خریدار", req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, gin.H{"status": "replied"}, err)
}

func (h *AdminHandler) FeatureReview(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	var req types.AdminFeatureReviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewReviewAdminLogic(c.Request.Context(), h.svcCtx)
	err := l.FeatureReview(id, req.IsFeatured)
	result.HttpResult(c, gin.H{"is_featured": req.IsFeatured}, err)
}

func (h *AdminHandler) DeleteReview(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	l := admin.NewReviewAdminLogic(c.Request.Context(), h.svcCtx)
	err := l.DeleteReview(id)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "DELETE_REVIEW", "review", id, "حذف نظر کاربر توسط ادمین", nil, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, gin.H{"deleted": true}, err)
}

// Support Tickets Admin Handlers

func (h *AdminHandler) ListTickets(c *gin.Context) {
	var req types.AdminTicketListRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewTicketAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ListTickets(&req)
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) GetTicketDetail(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	l := admin.NewTicketAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetTicketDetail(id)
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) ReplyTicket(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	var req types.AdminReplyTicketRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	adminUsername := c.GetString("username")
	l := admin.NewTicketAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ReplyTicket(id, &req, adminUsername)
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) UpdateTicket(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	var req types.AdminUpdateTicketRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	adminUsername := c.GetString("username")
	l := admin.NewTicketAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.UpdateTicket(id, &req, adminUsername)
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) DeleteTicket(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	adminUsername := c.GetString("username")
	l := admin.NewTicketAdminLogic(c.Request.Context(), h.svcCtx)
	err := l.DeleteTicket(id, adminUsername)
	result.HttpResult(c, gin.H{"deleted": true}, err)
}

func (h *AdminHandler) UploadTicketAttachment(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		result.ParamErrorResult(c, errors.New("فایل ارسال نشده است"))
		return
	}

	l := admin.NewTicketAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.UploadAttachment(file)
	result.HttpResult(c, resp, err)
}

// ==========================================
// Official Tax Invoice & Seller Billing Settings
// ==========================================

func (h *AdminHandler) GetBillingSettings(c *gin.Context) {
	l := admin.NewBillingSettingsLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetBillingSettings()
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) UpdateBillingSettings(c *gin.Context) {
	var req types.UpdateBillingSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewBillingSettingsLogic(c.Request.Context(), h.svcCtx)
	err := l.UpdateBillingSettings(&req)
	result.HttpResult(c, gin.H{"status": "ok", "message": "تنظیمات فاکتور رسمی و مشخصات حقوقی با موفقیت به‌روزرسانی شد"}, err)
}

func (h *AdminHandler) GetOrderInvoice(c *gin.Context) {
	orderIDOrNo := c.Param("order_id")
	l := public.NewInvoiceLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetOrderInvoice(orderIDOrNo, "", nil, true)
	result.HttpResult(c, resp, err)
}

// ==========================================
// 360-Degree Customer Management Handlers
// ==========================================

func (h *AdminHandler) ListCustomers(c *gin.Context) {
	var req types.AdminListCustomersRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewCustomerAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ListCustomers(&req)
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) GetCustomer360(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	l := admin.NewCustomerAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetCustomer360(id)
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) AdjustCustomerWallet(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	var req types.AdminAdjustCustomerWalletRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	adminUsername := c.GetString("username")
	if adminUsername == "" {
		adminUsername = "admin"
	}

	l := admin.NewCustomerAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.AdjustWallet(id, &req, adminUsername)
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) UpdateCustomer(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	var req types.AdminUpdateCustomerStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	adminUsername := c.GetString("username")
	if adminUsername == "" {
		adminUsername = "admin"
	}

	l := admin.NewCustomerAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.UpdateCustomer(id, &req, adminUsername)
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) SendCustomerSMS(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	var req types.AdminSendCustomerSMSRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	adminUsername := c.GetString("username")
	if adminUsername == "" {
		adminUsername = "admin"
	}

	l := admin.NewCustomerAdminLogic(c.Request.Context(), h.svcCtx)
	err := l.SendDirectSMS(id, &req, adminUsername)
	result.HttpResult(c, gin.H{"sent": true, "message": "پیامک با موفقیت ارسال گردید"}, err)
}

func (h *AdminHandler) ReplaceCustomerOrderKey(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	var req types.AdminReplaceCustomerKeyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	adminUsername := c.GetString("username")
	if adminUsername == "" {
		adminUsername = "admin"
	}

	l := admin.NewCustomerAdminLogic(c.Request.Context(), h.svcCtx)
	err := l.ReplaceOrderKey(id, &req, adminUsername)
	result.HttpResult(c, gin.H{"updated": true, "message": "لایسنس با موفقیت جایگزین و بروزرسانی شد"}, err)
}

// ==========================================
// Enhanced All-Orders Management Handlers
// ==========================================

func (h *AdminHandler) ListAllOrders(c *gin.Context) {
	status := c.Query("status")
	deliveryType := c.Query("delivery_type")
	paymentMethod := c.Query("payment_method")
	search := c.Query("search")
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))

	l := admin.NewOrderDeskLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ListAllOrders(status, deliveryType, paymentMethod, search, page, pageSize)
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) UpdateOrderStatus(c *gin.Context) {
	orderID := c.Param("order_id")
	if orderID == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	var req types.AdminUpdateOrderStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	adminUsername := c.GetString("username")
	if adminUsername == "" {
		adminUsername = "admin"
	}

	l := admin.NewOrderDeskLogic(c.Request.Context(), h.svcCtx)
	err := l.UpdateOrderStatus(orderID, &req, adminUsername)
	result.HttpResult(c, gin.H{"updated": true, "message": "وضعیت سفارش با موفقیت به‌روزرسانی شد"}, err)
}

func (h *AdminHandler) CreateGateway(c *gin.Context) {
	var req struct {
		Platform string `json:"platform" binding:"required"`
		Name     string `json:"name" binding:"required,max=100"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	data, err := admin.NewSiteAdminLogic(c.Request.Context(), h.svcCtx).CreateGateway(req.Platform, req.Name)
	result.HttpResult(c, data, err)
}
func (h *AdminHandler) RemoveGateway(c *gin.Context) {
	err := admin.NewSiteAdminLogic(c.Request.Context(), h.svcCtx).RemoveGateway(c.Param("id"))
	result.HttpResult(c, err == nil, err)
}
func (h *AdminHandler) ListPaymentGateways(c *gin.Context) {
	l := admin.NewSiteAdminLogic(c.Request.Context(), h.svcCtx)
	payments, err := l.ListPaymentGateways()
	result.HttpResult(c, payments, err)
}

func (h *AdminHandler) UpdatePaymentGateway(c *gin.Context) {
	idStr := c.Param("id")
	var req struct {
		Name        *string `json:"name"`
		NameFA      *string `json:"name_fa"`
		Icon        *string `json:"icon"`
		Description *string `json:"description"`
		Config      *string `json:"config"`
		Enable      *bool   `json:"enable"`
		DisplayMode *string `json:"display_mode"`
		Sort        *int    `json:"sort"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewSiteAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.UpdatePaymentGateway(idStr, admin.UpdatePaymentGatewayInput{
		Name: req.Name, NameFA: req.NameFA, Icon: req.Icon, Description: req.Description,
		Config: req.Config, Enable: req.Enable, DisplayMode: req.DisplayMode, Sort: req.Sort,
	})
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "UPDATE_PAYMENT_GATEWAY", "payment", fmt.Sprintf("%d", resp.Id), fmt.Sprintf("به‌روزرسانی تنظیمات درگاه پرداخت %s", resp.Name), map[string]interface{}{"platform": resp.Platform, "enable": resp.Enable, "display_mode": resp.DisplayMode}, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) ListAnnouncements(c *gin.Context) {
	l := admin.NewSiteAdminLogic(c.Request.Context(), h.svcCtx)
	list, err := l.ListAnnouncements()
	result.HttpResult(c, list, err)
}

func (h *AdminHandler) CreateAnnouncement(c *gin.Context) {
	var a model.SystemAnnouncement
	if err := c.ShouldBindJSON(&a); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	l := admin.NewSiteAdminLogic(c.Request.Context(), h.svcCtx)
	err := l.CreateAnnouncement(&a)
	result.HttpResult(c, a, err)
}

func (h *AdminHandler) UpdateAnnouncement(c *gin.Context) {
	idStr := c.Param("id")
	var a model.SystemAnnouncement
	if err := c.ShouldBindJSON(&a); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	l := admin.NewSiteAdminLogic(c.Request.Context(), h.svcCtx)
	err := l.UpdateAnnouncement(idStr, &a)
	result.HttpResult(c, a, err)
}

func (h *AdminHandler) DeleteAnnouncement(c *gin.Context) {
	idStr := c.Param("id")
	l := admin.NewSiteAdminLogic(c.Request.Context(), h.svcCtx)
	err := l.DeleteAnnouncement(idStr)
	result.HttpResult(c, gin.H{"deleted": true}, err)
}

func (h *AdminHandler) GetInboxPolicy(c *gin.Context) {
	p, err := notification.NewInboxLogic(c.Request.Context(), h.svcCtx).Policy()
	result.HttpResult(c, p, err)
}

func (h *AdminHandler) SetInboxPolicy(c *gin.Context) {
	var req types.InboxPolicy
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	err := notification.NewInboxLogic(c.Request.Context(), h.svcCtx).Save(req)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "UPDATE_INBOX_POLICY", "notifications", "", "تنظیمات پیام‌های کاربران", req, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, req, err)
}

func (h *AdminHandler) ListCustomerNotifications(c *gin.Context) {
	l := admin.NewSiteAdminLogic(c.Request.Context(), h.svcCtx)
	res, err := l.ListCustomerNotifications()
	result.HttpResult(c, res, err)
}

func (h *AdminHandler) SendCustomerNotification(c *gin.Context) {
	var req struct {
		Target     string `json:"target"`
		CustomerID string `json:"customer_id"`
		Title      string `json:"title" binding:"required"`
		Message    string `json:"message" binding:"required"`
		Type       string `json:"type"`
		Link       string `json:"link"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := admin.NewSiteAdminLogic(c.Request.Context(), h.svcCtx)
	created, sentCount, err := l.SendCustomerNotification(req.Target, req.CustomerID, req.Title, req.Message, req.Type, req.Link)
	if err != nil {
		result.HttpResult(c, nil, err)
		return
	}
	if created != nil {
		result.HttpResult(c, created, nil)
		return
	}
	result.HttpResult(c, gin.H{"sent_count": sentCount, "message": "پیام به کلیه کاربران با موفقیت ارسال شد"}, nil)
}

func (h *AdminHandler) DeleteCustomerNotification(c *gin.Context) {
	idStr := c.Param("id")
	l := admin.NewSiteAdminLogic(c.Request.Context(), h.svcCtx)
	err := l.DeleteCustomerNotification(idStr)
	result.HttpResult(c, gin.H{"deleted": true}, err)
}
