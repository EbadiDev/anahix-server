package public

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/EbadiDev/anahix-server/internal/logic/public"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/result"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type PublicHandler struct {
	svcCtx *svc.ServiceContext
}

func NewPublicHandler(svcCtx *svc.ServiceContext) *PublicHandler {
	return &PublicHandler{svcCtx: svcCtx}
}

func (h *PublicHandler) ListProducts(c *gin.Context) {
	q := c.Query("search")
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "500"))
	l := public.NewCatalogLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ListProducts(q, page, pageSize)
	result.HttpResult(c, resp, err)
}

func (h *PublicHandler) GetProductDetail(c *gin.Context) {
	slug := c.Param("slug")
	if slug == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	l := public.NewCatalogLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetProductDetail(slug)
	result.HttpResult(c, resp, err)
}

func (h *PublicHandler) CreateOrder(c *gin.Context) {
	var req types.CreateOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	custIDVal, hasAuth := c.Get("customer_id")
	if req.PaymentMethod == "balance" {
		if !hasAuth {
			result.HttpResult(c, nil, xerr.NewErrMsg("جهت پرداخت از موجودی کیف پول، ورود به حساب کاربری الزامی است"))
			return
		}
		if uid, err := uuid.Parse(custIDVal.(string)); err == nil {
			req.AuthCustomerID = &uid
		}
	} else if hasAuth {
		if uid, err := uuid.Parse(custIDVal.(string)); err == nil {
			req.AuthCustomerID = &uid
		}
	}

	l := public.NewOrderLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.CreateOrder(&req)
	result.HttpResult(c, resp, err)
}

func (h *PublicHandler) CheckCartStock(c *gin.Context) {
	var req types.CheckCartStockRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := public.NewOrderLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.CheckCartStock(&req)
	result.HttpResult(c, resp, err)
}

func (h *PublicHandler) VerifyPayPingCallback(c *gin.Context) {
	var req types.PayPingCallbackRequest

	// Params we place on PayPing's ReturnUrl (query is preserved on POST too)
	req.ClientRefID = c.Query("order_no")
	req.Token = c.Query("token")

	type payPingReturnData struct {
		ClientRefId   string `json:"clientRefId"`
		PaymentCode   string `json:"paymentCode"`
		PaymentRefId  int64  `json:"paymentRefId"`
		Amount        int64  `json:"amount"`
		GatewayAmount int64  `json:"gatewayAmount"`
		CardNumber    string `json:"cardNumber"`
		CardHashPan   string `json:"cardHashPan"`
	}
	type payPingReturnBody struct {
		Status    int               `json:"status"`
		ErrorCode int               `json:"errorCode"`
		Data      payPingReturnData `json:"data"`
	}

	applyData := func(status int, errorCode int, data payPingReturnData) {
		if status != 0 || strings.TrimSpace(c.Query("status")) != "" {
			req.Status = strconv.Itoa(status)
		}
		req.ErrorCode = errorCode
		if data.ClientRefId != "" {
			req.ClientRefID = data.ClientRefId
		}
		if data.PaymentCode != "" {
			req.PaymentCode = data.PaymentCode
			req.Code = data.PaymentCode
		}
		if data.PaymentRefId > 0 {
			req.PaymentRefID = data.PaymentRefId
			req.RefID = strconv.FormatInt(data.PaymentRefId, 10)
		}
		if data.Amount > 0 {
			req.Amount = data.Amount
		}
		if data.CardNumber != "" {
			req.CardNumber = data.CardNumber
		}
		if data.CardHashPan != "" {
			req.CardHashPan = data.CardHashPan
		}
	}

	if c.Request.Method == http.MethodPost {
		contentType := strings.ToLower(c.ContentType())
		if strings.Contains(contentType, "application/json") {
			var body payPingReturnBody
			if err := c.ShouldBindJSON(&body); err == nil {
				applyData(body.Status, body.ErrorCode, body.Data)
				if body.Status == 0 {
					req.Status = "0"
				}
			}
		} else {
			// Actual PayPing behavior: form-urlencoded with status/errorCode and JSON data field
			statusStr := c.PostForm("status")
			status, _ := strconv.Atoi(statusStr)
			errorCode, _ := strconv.Atoi(c.PostForm("errorCode"))
			var data payPingReturnData
			if dataStr := c.PostForm("data"); dataStr != "" {
				_ = json.Unmarshal([]byte(dataStr), &data)
			}
			// Some variants send flat form fields instead of nested data
			if data.ClientRefId == "" {
				data.ClientRefId = c.PostForm("clientRefId")
			}
			if data.PaymentCode == "" {
				data.PaymentCode = c.PostForm("paymentCode")
			}
			if data.PaymentRefId == 0 {
				data.PaymentRefId, _ = strconv.ParseInt(c.PostForm("paymentRefId"), 10, 64)
			}
			if data.Amount == 0 {
				data.Amount, _ = strconv.ParseInt(c.PostForm("amount"), 10, 64)
			}
			if data.CardNumber == "" {
				data.CardNumber = c.PostForm("cardNumber")
			}
			if data.CardHashPan == "" {
				data.CardHashPan = c.PostForm("cardHashPan")
			}
			if statusStr != "" {
				req.Status = statusStr
			} else if data.PaymentRefId > 0 || data.PaymentCode != "" {
				req.Status = "1"
			}
			applyData(status, errorCode, data)
			if statusStr != "" {
				req.Status = statusStr
			}
		}
	} else {
		// GET callback (v3 camelCase query params or legacy flat params)
		statusStr := c.Query("status")
		if statusStr != "" {
			req.Status = statusStr
		}
		data := payPingReturnData{
			ClientRefId: firstNonEmpty(c.Query("clientRefId"), c.Query("clientrefid")),
			PaymentCode: firstNonEmpty(c.Query("paymentCode"), c.Query("code")),
			CardNumber:  firstNonEmpty(c.Query("cardNumber"), c.Query("cardnumber")),
			CardHashPan: firstNonEmpty(c.Query("cardHashPan"), c.Query("cardhashpan")),
		}
		detailStr := firstNonEmpty(c.Query("paymentRefId"), c.Query("refid"))
		if detailStr != "" {
			data.PaymentRefId, _ = strconv.ParseInt(detailStr, 10, 64)
		}
		if amtStr := c.Query("amount"); amtStr != "" {
			data.Amount, _ = strconv.ParseInt(amtStr, 10, 64)
		}
		applyData(0, 0, data)
		if statusStr != "" {
			req.Status = statusStr
		}
	}
	if req.ClientRefID == "" {
		req.ClientRefID = c.Query("clientrefid")
	}
	if req.PaymentCode == "" {
		req.PaymentCode = c.Query("paymentCode")
	}
	if req.PaymentCode == "" {
		req.PaymentCode = c.Query("code")
	}
	if req.Code == "" {
		req.Code = req.PaymentCode
	}
	if req.PaymentRefID == 0 {
		refStr := firstNonEmpty(c.Query("paymentRefId"), c.Query("refid"))
		if refStr != "" {
			req.PaymentRefID, _ = strconv.ParseInt(refStr, 10, 64)
		}
	}
	if req.RefID == "" && req.PaymentRefID > 0 {
		req.RefID = strconv.FormatInt(req.PaymentRefID, 10)
	}
	if req.Amount == 0 {
		if amtStr := c.Query("amount"); amtStr != "" {
			req.Amount, _ = strconv.ParseInt(amtStr, 10, 64)
		}
	}
	if req.Token == "" {
		req.Token = c.GetHeader("X-Order-Token")
	}

	l := public.NewOrderLogic(c.Request.Context(), h.svcCtx)
	detail, orderNo, err := l.VerifyPayPingCallback(&req)

	// If browser redirect request, send directly to /track page
	isJSON := strings.Contains(c.GetHeader("Accept"), "application/json") || c.Query("format") == "json"
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	if err == public.ErrPaymentReview {
		if isJSON {
			c.JSON(http.StatusAccepted, gin.H{"code": 202, "msg": err.Error()})
		} else {
			c.Redirect(http.StatusFound, "/track?payment_status=pending&order_no="+url.QueryEscape(orderNo))
		}
		return
	}
	if !isJSON {
		if err != nil {
			c.Redirect(http.StatusFound, fmt.Sprintf("/track?order_no=%s&payment_status=failed&msg=%s", orderNo, url.QueryEscape(err.Error())))
			return
		}
		c.Redirect(http.StatusFound, fmt.Sprintf("/track?order_no=%s&payment_status=success", orderNo))
		return
	}

	result.HttpResult(c, detail, err)
}

func (h *PublicHandler) GetOrderDetail(c *gin.Context) {
	orderID := c.Param("order_id")
	token := c.Query("token")
	if token == "" {
		token = c.GetHeader("X-Order-Token")
	}

	if orderID == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	l := public.NewOrderLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetOrderDetail(orderID, token)
	result.HttpResult(c, resp, err)
}

func (h *PublicHandler) SubmitTwoFactor(c *gin.Context) {
	orderID := c.Param("order_id")
	token := c.Query("token")
	if token == "" {
		token = c.GetHeader("X-Order-Token")
	}

	var req types.SubmitTwoFactorRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	code := req.TwoFactorCode
	if code == "" {
		code = req.Code
	}

	l := public.NewOrderLogic(c.Request.Context(), h.svcCtx)
	err := l.SubmitTwoFactor(orderID, token, code)
	result.HttpResult(c, gin.H{"status": "submitted"}, err)
}

func (h *PublicHandler) ListPaymentMethods(c *gin.Context) {
	l := public.NewPaymentLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ListPaymentMethods()
	result.HttpResult(c, resp, err)
}

func (h *PublicHandler) ValidateCoupon(c *gin.Context) {
	var req types.ValidateCouponRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	if id, err := uuid.Parse(c.GetString("customer_id")); err == nil {
		req.AuthCustomerID = &id
	}
	l := public.NewCouponLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ValidateCoupon(&req)
	result.HttpResult(c, resp, err)
}

func (h *PublicHandler) ListPublicCoupons(c *gin.Context) {
	l := public.NewCouponLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ListPublicPromotions()
	result.HttpResult(c, resp, err)
}

func (h *PublicHandler) customerPhoneFromAuth(c *gin.Context) (string, bool) {
	customerID := c.GetString("customer_id")
	if customerID == "" {
		result.ParamErrorResult(c, xerr.NewErrMsg("احراز هویت الزامی است"))
		return "", false
	}
	phone, err := public.NewSiteLogic(c.Request.Context(), h.svcCtx).CustomerPhoneByID(customerID)
	if err != nil {
		result.ParamErrorResult(c, err)
		return "", false
	}
	return phone, true
}

func (h *PublicHandler) GetReferralStats(c *gin.Context) {
	phone, ok := h.customerPhoneFromAuth(c)
	if !ok {
		return
	}

	l := public.NewReferralLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetReferralStats(phone)
	result.HttpResult(c, resp, err)
}

func (h *PublicHandler) TransferReferralCommission(c *gin.Context) {
	phone, ok := h.customerPhoneFromAuth(c)
	if !ok {
		return
	}

	l := public.NewReferralLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.TransferToWallet(phone)
	result.HttpResult(c, resp, err)
}

func (h *PublicHandler) GetWalletLedger(c *gin.Context) {
	phone, ok := h.customerPhoneFromAuth(c)
	if !ok {
		return
	}

	l := public.NewWalletLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetCustomerLedger(phone)
	result.HttpResult(c, resp, err)
}

// Review Endpoints

func (h *PublicHandler) GetProductReviews(c *gin.Context) {
	slug := c.Param("slug")
	if slug == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	ratingFilter := 0
	if rStr := c.Query("rating"); rStr != "" {
		if r, err := strconv.Atoi(rStr); err == nil {
			ratingFilter = r
		}
	}

	sortOrder := c.DefaultQuery("sort", "newest")
	onlyWithComments := c.Query("has_comment") == "true"
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))

	l := public.NewReviewLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetProductReviews(slug, ratingFilter, sortOrder, onlyWithComments, page, pageSize)
	result.HttpResult(c, resp, err)
}

func (h *PublicHandler) SubmitReview(c *gin.Context) {
	var req types.SubmitReviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	customerID := c.GetString("customer_id")
	customerMobile := c.GetString("mobile")
	if customerMobile == "" {
		customerMobile = c.GetString("phone")
	}
	clientIP := c.ClientIP()

	l := public.NewReviewLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.SubmitReview(&req, customerID, customerMobile, clientIP)
	result.HttpResult(c, resp, err)
}

func (h *PublicHandler) VoteReviewHelpful(c *gin.Context) {
	reviewID := c.Param("id")
	if reviewID == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	voterKey := c.GetString("customer_id")
	if voterKey == "" {
		voterKey = c.GetString("mobile")
	}
	if voterKey == "" {
		voterKey = c.ClientIP()
	}

	l := public.NewReviewLogic(c.Request.Context(), h.svcCtx)
	newCount, err := l.VoteHelpful(reviewID, voterKey)
	result.HttpResult(c, gin.H{"helpful_count": newCount}, err)
}

func (h *PublicHandler) CheckReviewEligibility(c *gin.Context) {
	slug := c.Param("slug")
	if slug == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.InvalidParams))
		return
	}

	customerID := c.GetString("customer_id")
	customerMobile := c.GetString("mobile")
	if customerMobile == "" {
		customerMobile = c.GetString("phone")
	}

	l := public.NewReviewLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.CheckEligibility(slug, customerID, customerMobile)
	result.HttpResult(c, resp, err)
}

func (h *PublicHandler) GetMyReviews(c *gin.Context) {
	customerID := c.GetString("customer_id")
	customerMobile := c.GetString("mobile")
	if customerMobile == "" {
		customerMobile = c.GetString("phone")
	}

	l := public.NewReviewLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetCustomerReviews(customerID, customerMobile)
	result.HttpResult(c, resp, err)
}

func (h *PublicHandler) GetOrderInvoice(c *gin.Context) {
	orderIDOrNo := c.Param("order_id")
	token := c.Query("token")

	var currentCustUUID *uuid.UUID
	if cidVal, exists := c.Get("customer_id"); exists {
		if cidStr, ok := cidVal.(string); ok && cidStr != "" {
			if u, err := uuid.Parse(cidStr); err == nil {
				currentCustUUID = &u
			}
		}
	}

	l := public.NewInvoiceLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetOrderInvoice(orderIDOrNo, token, currentCustUUID, false)
	result.HttpResult(c, resp, err)
}

func (h *PublicHandler) UpdateOrderBuyerInvoice(c *gin.Context) {
	orderIDOrNo := c.Param("order_id")
	token := c.Query("token")

	var req types.UpdateBuyerInvoiceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	var currentCustUUID *uuid.UUID
	if cidVal, exists := c.Get("customer_id"); exists {
		if cidStr, ok := cidVal.(string); ok && cidStr != "" {
			if u, err := uuid.Parse(cidStr); err == nil {
				currentCustUUID = &u
			}
		}
	}

	l := public.NewInvoiceLogic(c.Request.Context(), h.svcCtx)
	err := l.UpdateOrderBuyerInvoice(orderIDOrNo, token, currentCustUUID, false, &req)
	result.HttpResult(c, gin.H{"status": "ok", "message": "اطلاعات خریدار فاکتور رسمی با موفقیت به‌روزرسانی شد"}, err)
}

func (h *PublicHandler) ListStoreCategories(c *gin.Context) {
	categories, err := public.NewSiteLogic(c.Request.Context(), h.svcCtx).ListStoreCategories()
	result.HttpResult(c, categories, err)
}

func (h *PublicHandler) ListAnnouncements(c *gin.Context) {
	list, err := public.NewSiteLogic(c.Request.Context(), h.svcCtx).ListAnnouncements()
	result.HttpResult(c, list, err)
}

func (h *PublicHandler) CreateStockAlert(c *gin.Context) {
	var req struct {
		ProductID string `json:"product_id" binding:"required"`
		Mobile    string `json:"mobile"`
		Email     string `json:"email"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	err := public.NewSiteLogic(c.Request.Context(), h.svcCtx).CreateStockAlert(req.ProductID, req.Mobile, req.Email)
	if err != nil {
		result.HttpResult(c, nil, err)
		return
	}
	result.HttpResult(c, gin.H{"success": true, "message": "درخواست اطلاع‌رسانی با موفقیت ثبت شد."}, nil)
}

func (h *PublicHandler) ToggleFavorite(c *gin.Context) {
	custID, err := uuid.Parse(c.GetString("customer_id"))
	if err != nil {
		result.ParamErrorResult(c, fmt.Errorf("کاربر احراز هویت نشده است"))
		return
	}
	var req struct {
		TargetType string `json:"target_type" binding:"required"`
		TargetID   string `json:"target_id" binding:"required"`
		Title      string `json:"title"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	isFav, err := public.NewSiteLogic(c.Request.Context(), h.svcCtx).ToggleFavorite(custID, req.TargetType, req.TargetID, req.Title)
	if err != nil {
		result.HttpResult(c, nil, err)
		return
	}
	msg := "به نشان‌شده‌ها اضافه شد"
	if !isFav {
		msg = "از نشان‌شده‌ها حذف شد"
	}
	result.HttpResult(c, gin.H{"is_favorite": isFav, "message": msg}, nil)
}

func (h *PublicHandler) ListFavorites(c *gin.Context) {
	custID, err := uuid.Parse(c.GetString("customer_id"))
	if err != nil {
		result.ParamErrorResult(c, fmt.Errorf("کاربر احراز هویت نشده است"))
		return
	}
	list, err := public.NewSiteLogic(c.Request.Context(), h.svcCtx).ListFavorites(custID)
	result.HttpResult(c, list, err)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
