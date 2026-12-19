package admin

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/logic/loyalty"
	"github.com/EbadiDev/anahix-server/internal/logic/notification"
	"github.com/EbadiDev/anahix-server/internal/logic/pricing"
	"github.com/EbadiDev/anahix-server/internal/logic/provider/fulfillment"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type OrderDeskLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOrderDeskLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OrderDeskLogic {
	return &OrderDeskLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

type AdminQueueOrderItem struct {
	ID                   uuid.UUID             `json:"id"`
	OrderID              string                `json:"order_id"`
	OrderNumber          string                `json:"order_number"`
	CustomerPhone        string                `json:"customer_phone"`
	CustomerEmail        string                `json:"customer_email"`
	Status               model.OrderStatus     `json:"status"`
	DeliveryType         model.DeliveryType    `json:"delivery_type"`
	TotalAmountToman     int64                 `json:"total_amount_toman"`
	LoyaltyDiscountToman int64                 `json:"loyalty_discount_toman"`
	CustomerTier         string                `json:"customer_tier"`
	PriorityScore        int                   `json:"priority_score"`
	PaymentMethod        model.PaymentMethod   `json:"payment_method"`
	ProductTitle         string                `json:"product_title"`
	CustomerCredentials  string                `json:"customer_credentials,omitempty"`
	AccountEmail         string                `json:"account_email,omitempty"`
	AccountPassword      string                `json:"account_password,omitempty"`
	TwoFactorPrompt      string                `json:"two_factor_prompt,omitempty"`
	TwoFactorCode        string                `json:"two_factor_code,omitempty"`
	TwoFactorStatus      model.TwoFactorStatus `json:"two_factor_status"`
	TwoFactorRequestedAt *time.Time            `json:"two_factor_requested_at,omitempty"`
	ExternalProvider     string                `json:"external_provider,omitempty"`
	ExternalProductID    string                `json:"external_product_id,omitempty"`
	CanRetryFulfillment  bool                  `json:"can_retry_fulfillment"`
	DeliveredPayload     string                `json:"delivered_payload,omitempty"`
	CreatedAt            time.Time             `json:"created_at"`
	UpdatedAt            time.Time             `json:"updated_at"`
}

type AdminOrderDetailResponse struct {
	Order               model.Order `json:"order"`
	CustomerCredentials string      `json:"customer_credentials,omitempty"`
}

func (l *OrderDeskLogic) ListQueueOrders(status string, deliveryType string) ([]AdminQueueOrderItem, error) {
	query := l.svcCtx.DB.WithContext(l.ctx).Preload("Items").Order("priority_score desc, created_at asc")

	if status != "" {
		query = query.Where("status = ?", status)
	} else {
		// Default to orders needing operator attention
		query = query.Where("status IN ?", []model.OrderStatus{
			model.OrderPaid,
			model.OrderInQueue,
			model.OrderProcessing,
			model.OrderAwaitingCustomerAction,
		})
	}

	if deliveryType != "" {
		query = query.Where("delivery_type = ?", deliveryType)
	}

	var orders []model.Order
	if err := query.Find(&orders).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	resultList := make([]AdminQueueOrderItem, 0, len(orders))
	for _, o := range orders {
		item := AdminQueueOrderItem{
			ID:                   o.ID,
			OrderID:              o.ID.String(),
			OrderNumber:          o.OrderNumber,
			CustomerPhone:        o.CustomerPhone,
			CustomerEmail:        o.CustomerEmail,
			Status:               o.Status,
			DeliveryType:         o.DeliveryType,
			TotalAmountToman:     o.TotalAmountToman,
			LoyaltyDiscountToman: o.LoyaltyDiscountToman,
			CustomerTier:         o.CustomerTier,
			PriorityScore:        o.PriorityScore,
			PaymentMethod:        o.PaymentMethod,
			TwoFactorPrompt:      o.TwoFactorPrompt,
			TwoFactorCode:        o.TwoFactorCode,
			TwoFactorStatus:      o.TwoFactorStatus,
			TwoFactorRequestedAt: o.TwoFactorRequestedAt,
			CreatedAt:            o.CreatedAt,
			UpdatedAt:            o.UpdatedAt,
		}

		if len(o.Items) > 0 {
			item.ProductTitle = o.Items[0].ProductTitle
			item.ExternalProvider = o.Items[0].ExternalProvider
			item.ExternalProductID = o.Items[0].ExternalOrderID
			item.DeliveredPayload = o.Items[0].DeliveredPayload
			if item.DeliveredPayload == "" && (o.Items[0].ExternalProvider != "" && o.Items[0].ExternalProvider != "manual_vault") {
				item.CanRetryFulfillment = true
			}
		}

		if o.CustomerCredentialsEncrypted != "" && l.svcCtx.Vault != nil {
			dec, decErr := l.svcCtx.Vault.Decrypt(o.CustomerCredentialsEncrypted)
			if decErr == nil && dec != "" {
				item.CustomerCredentials = dec
				// Parse "Email: ... | Pass: ... | Notes: ..."
				parts := strings.Split(dec, " | ")
				for _, part := range parts {
					if strings.HasPrefix(part, "Email: ") {
						item.AccountEmail = strings.TrimPrefix(part, "Email: ")
					} else if strings.HasPrefix(part, "Pass: ") {
						item.AccountPassword = strings.TrimPrefix(part, "Pass: ")
					}
				}
			}
		}

		resultList = append(resultList, item)
	}

	return resultList, nil
}

func (l *OrderDeskLogic) GetOrderDetail(orderIDStr string) (*AdminOrderDetailResponse, error) {
	var order model.Order
	orderUUID, err := uuid.Parse(orderIDStr)
	if err == nil {
		if err := l.svcCtx.DB.WithContext(l.ctx).Preload("Items").Where("id = ?", orderUUID).First(&order).Error; err != nil {
			return nil, xerr.NewErrCode(xerr.OrderNotFound)
		}
	} else {
		if err := l.svcCtx.DB.WithContext(l.ctx).Preload("Items").Where("order_number = ?", orderIDStr).First(&order).Error; err != nil {
			return nil, xerr.NewErrCode(xerr.OrderNotFound)
		}
	}

	plainCreds := ""
	if order.CustomerCredentialsEncrypted != "" && l.svcCtx.Vault != nil {
		dec, decErr := l.svcCtx.Vault.Decrypt(order.CustomerCredentialsEncrypted)
		if decErr == nil {
			plainCreds = dec
		}
	}

	return &AdminOrderDetailResponse{
		Order:               order,
		CustomerCredentials: plainCreds,
	}, nil
}

func (l *OrderDeskLogic) RequestTwoFactor(orderIDStr string, req *types.RequestTwoFactorRequest) error {
	var order model.Order
	orderUUID, err := uuid.Parse(orderIDStr)
	if err == nil {
		if err := l.svcCtx.DB.WithContext(l.ctx).Where("id = ?", orderUUID).First(&order).Error; err != nil {
			return xerr.NewErrCode(xerr.OrderNotFound)
		}
	} else {
		if err := l.svcCtx.DB.WithContext(l.ctx).Where("order_number = ?", orderIDStr).First(&order).Error; err != nil {
			return xerr.NewErrCode(xerr.OrderNotFound)
		}
	}

	now := time.Now()
	order.Status = model.OrderAwaitingCustomerAction
	order.TwoFactorStatus = model.TwoFactorRequested
	order.TwoFactorPrompt = req.PromptMessage
	order.TwoFactorRequestedAt = &now

	if err := l.svcCtx.DB.WithContext(l.ctx).Save(&order).Error; err != nil {
		return xerr.NewErrCode(xerr.DatabaseError)
	}

	// Dispatch Pattern SMS to customer alerting them of 2FA request (bypasses blacklist)
	if order.CustomerPhone != "" {
		notifier := notification.NewSMSPatternNotifier(l.svcCtx)
		notifier.SendTwoFactorRequestAsync(order.CustomerPhone, order.OrderNumber, req.PromptMessage)
	}

	return nil
}

func (l *OrderDeskLogic) CompleteOrder(orderIDStr string, req *types.CompleteOrderRequest) error {
	var order model.Order
	orderUUID, err := uuid.Parse(orderIDStr)
	if err == nil {
		if err := l.svcCtx.DB.WithContext(l.ctx).Where("id = ?", orderUUID).First(&order).Error; err != nil {
			return xerr.NewErrCode(xerr.OrderNotFound)
		}
	} else {
		if err := l.svcCtx.DB.WithContext(l.ctx).Where("order_number = ?", orderIDStr).First(&order).Error; err != nil {
			return xerr.NewErrCode(xerr.OrderNotFound)
		}
	}

	now := time.Now()
	order.Status = model.OrderCompleted
	order.CompletedAt = &now
	order.TwoFactorStatus = model.TwoFactorVerified
	if req.OperatorNotes != "" {
		order.OperatorNotes = req.OperatorNotes
	}

	// Clear temporary customer credentials after completion
	order.CustomerCredentialsEncrypted = ""

	if err := l.svcCtx.DB.WithContext(l.ctx).Save(&order).Error; err != nil {
		return xerr.NewErrCode(xerr.DatabaseError)
	}

	// Dispatch Pattern SMS upon completion and license delivery
	if order.CustomerPhone != "" {
		// Recalculate customer tier and lifetime spend asynchronously
		go func(phone string) {
			_ = loyalty.RecalculateByPhone(context.Background(), l.svcCtx.DB, phone)
		}(order.CustomerPhone)

		var item model.OrderItem
		_ = l.svcCtx.DB.WithContext(l.ctx).Where("order_id = ?", order.ID).First(&item).Error
		payload := item.DeliveredPayload
		if payload == "" {
			payload = item.ProductTitle
		}
		notifier := notification.NewSMSPatternNotifier(l.svcCtx)
		notifier.SendOrderCompletedAsync(order.CustomerPhone, order.OrderNumber, payload)
	}

	return nil
}

type AdminOrderListResult struct {
	Orders   []AdminQueueOrderItem `json:"orders"`
	Total    int64                 `json:"total"`
	Page     int                   `json:"page"`
	PageSize int                   `json:"page_size"`
}

// ListAllOrders lists all orders with advanced search and status/payment filters
func (l *OrderDeskLogic) ListAllOrders(status string, deliveryType string, paymentMethod string, search string, page int, pageSize int) (*AdminOrderListResult, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}

	query := l.svcCtx.DB.WithContext(l.ctx).Model(&model.Order{}).Preload("Items")

	if status != "" && status != "all" {
		query = query.Where("status = ?", status)
	}

	if deliveryType != "" && deliveryType != "all" {
		query = query.Where("delivery_type = ?", deliveryType)
	}

	if paymentMethod != "" && paymentMethod != "all" {
		query = query.Where("payment_method = ?", paymentMethod)
	}

	if term := strings.TrimSpace(search); term != "" {
		sLike := "%" + term + "%"
		query = query.Where("order_number LIKE ? OR customer_phone LIKE ? OR customer_email LIKE ?", sLike, sLike, sLike)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	var orders []model.Order
	offset := (page - 1) * pageSize
	if err := query.Order("created_at DESC").Limit(pageSize).Offset(offset).Find(&orders).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	resultList := make([]AdminQueueOrderItem, 0, len(orders))
	for _, o := range orders {
		item := AdminQueueOrderItem{
			ID:                   o.ID,
			OrderID:              o.ID.String(),
			OrderNumber:          o.OrderNumber,
			CustomerPhone:        o.CustomerPhone,
			CustomerEmail:        o.CustomerEmail,
			Status:               o.Status,
			DeliveryType:         o.DeliveryType,
			TotalAmountToman:     o.TotalAmountToman,
			LoyaltyDiscountToman: o.LoyaltyDiscountToman,
			CustomerTier:         o.CustomerTier,
			PriorityScore:        o.PriorityScore,
			PaymentMethod:        o.PaymentMethod,
			TwoFactorPrompt:      o.TwoFactorPrompt,
			TwoFactorCode:        o.TwoFactorCode,
			TwoFactorStatus:      o.TwoFactorStatus,
			TwoFactorRequestedAt: o.TwoFactorRequestedAt,
			CreatedAt:            o.CreatedAt,
			UpdatedAt:            o.UpdatedAt,
		}

		if len(o.Items) > 0 {
			item.ProductTitle = o.Items[0].ProductTitle
			item.ExternalProvider = o.Items[0].ExternalProvider
			item.ExternalProductID = o.Items[0].ExternalOrderID
			item.DeliveredPayload = o.Items[0].DeliveredPayload
			if item.DeliveredPayload == "" && (o.Items[0].ExternalProvider != "" && o.Items[0].ExternalProvider != "manual_vault") {
				item.CanRetryFulfillment = true
			}
		}

		if o.CustomerCredentialsEncrypted != "" && l.svcCtx.Vault != nil {
			dec, decErr := l.svcCtx.Vault.Decrypt(o.CustomerCredentialsEncrypted)
			if decErr == nil && dec != "" {
				item.CustomerCredentials = dec
				parts := strings.Split(dec, " | ")
				for _, part := range parts {
					if strings.HasPrefix(part, "Email: ") {
						item.AccountEmail = strings.TrimPrefix(part, "Email: ")
					} else if strings.HasPrefix(part, "Pass: ") {
						item.AccountPassword = strings.TrimPrefix(part, "Pass: ")
					}
				}
			}
		}

		resultList = append(resultList, item)
	}

	return &AdminOrderListResult{
		Orders:   resultList,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

// UpdateOrderStatus modifies order status and optionally triggers automated wallet refunds
func (l *OrderDeskLogic) UpdateOrderStatus(orderIDStr string, req *types.AdminUpdateOrderStatusRequest, adminUsername string) error {
	validStatuses := map[model.OrderStatus]bool{
		model.OrderPendingPayment:         true,
		model.OrderPaid:                   true,
		model.OrderInQueue:                true,
		model.OrderProcessing:             true,
		model.OrderAwaitingCustomerAction: true,
		model.OrderCompleted:              true,
		model.OrderCancelled:              true,
		model.OrderRefunded:               true,
		model.OrderExpired:                true,
	}
	newStatus := req.Status
	if !validStatuses[newStatus] {
		return xerr.NewErrCodeMsg(xerr.OrderInvalidStatus, "وضعیت سفارش نامعتبر است")
	}

	now := time.Now()
	var oldStatus model.OrderStatus
	var orderID uuid.UUID
	var orderNumber string
	var orderTotal int64
	var orderPhone string
	var orderEmail string
	var customerID *uuid.UUID

	txErr := l.svcCtx.DB.WithContext(l.ctx).Transaction(func(tx *gorm.DB) error {
		var order model.Order
		query := tx.Clauses(clause.Locking{Strength: "UPDATE"})
		if orderUUID, err := uuid.Parse(orderIDStr); err == nil {
			query = query.Where("id = ?", orderUUID)
		} else {
			query = query.Where("order_number = ?", orderIDStr)
		}
		if err := query.Preload("Items").First(&order).Error; err != nil {
			return xerr.NewErrCode(xerr.OrderNotFound)
		}

		oldStatus = order.Status
		orderID = order.ID
		orderNumber = order.OrderNumber
		orderTotal = order.TotalAmountToman
		orderPhone = order.CustomerPhone
		orderEmail = order.CustomerEmail
		customerID = order.CustomerID

		if (newStatus == model.OrderCancelled || newStatus == model.OrderRefunded) &&
			(oldStatus == model.OrderCancelled || oldStatus == model.OrderRefunded || oldStatus == model.OrderExpired) {
			return xerr.NewErrCodeMsg(xerr.OrderInvalidStatus, "سفارش قبلاً لغو یا مسترد شده است")
		}
		if oldStatus == newStatus {
			return nil
		}

		paidLike := func(s model.OrderStatus) bool {
			switch s {
			case model.OrderPaid, model.OrderInQueue, model.OrderProcessing, model.OrderAwaitingCustomerAction, model.OrderCompleted, model.OrderRefunded:
				return true
			}
			return false
		}

		// Manual stock adjustments with row locks.
		adjustStock := func(deltaFor func(current int) int) error {
			for _, oi := range order.Items {
				var prod model.Product
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", oi.ProductID).First(&prod).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						continue
					}
					return err
				}
				if prod.StockMode != "manual" {
					continue
				}
				next := deltaFor(prod.ManualStock)
				if next < 0 {
					next = 0
				}
				if err := tx.Model(&model.Product{}).Where("id = ?", prod.ID).UpdateColumn("manual_stock", next).Error; err != nil {
					return err
				}
			}
			return nil
		}

		// Decrement manual stock when unpaid order becomes paid/completed.
		if (newStatus == model.OrderPaid || newStatus == model.OrderCompleted) &&
			(oldStatus == model.OrderPendingPayment || oldStatus == "") {
			if err := adjustStock(func(current int) int {
				total := 0
				for _, oi := range order.Items {
					total += oi.Quantity
				}
				return current - total
			}); err != nil {
				return err
			}
		}

		// Restore manual stock when a paid order is cancelled/refunded.
		if (newStatus == model.OrderCancelled || newStatus == model.OrderRefunded) && paidLike(oldStatus) {
			if err := adjustStock(func(current int) int {
				total := 0
				for _, oi := range order.Items {
					total += oi.Quantity
				}
				return current + total
			}); err != nil {
				return err
			}
		}

		// Release inventory reservations for cancelled/refunded/expired orders.
		if newStatus == model.OrderCancelled || newStatus == model.OrderRefunded || newStatus == model.OrderExpired {
			if err := tx.Model(&model.InventoryItem{}).
				Where("reserved_order_id = ? AND status = ?", order.ID, model.InventoryReserved).
				Updates(map[string]interface{}{
					"status":            model.InventoryAvailable,
					"reserved_order_id": nil,
					"reserved_until":    nil,
				}).Error; err != nil {
				return err
			}
		}

		// Optional wallet refund, strictly once and only for paid orders.
		if req.RefundToWallet && (newStatus == model.OrderCancelled || newStatus == model.OrderRefunded) {
			if !paidLike(oldStatus) {
				return xerr.NewErrCodeMsg(xerr.OrderInvalidStatus, "امکان استرداد وجه سفارش پرداخت‌نشده وجود ندارد")
			}
			var customer model.Customer
			foundCust := false
			if order.CustomerID != nil {
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", *order.CustomerID).First(&customer).Error; err == nil {
					foundCust = true
				}
			}
			if !foundCust && order.CustomerPhone != "" {
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("phone = ?", order.CustomerPhone).First(&customer).Error; err == nil {
					foundCust = true
				}
			}
			if !foundCust {
				return xerr.NewErrCodeMsg(xerr.NotFound, "حساب کاربری برای استرداد وجه یافت نشد")
			}

			if order.TotalAmountToman > 0 {
				if err := tx.Model(&model.Customer{}).Where("id = ?", customer.ID).
					UpdateColumn("balance_toman", gorm.Expr("balance_toman + ?", order.TotalAmountToman)).Error; err != nil {
					return err
				}
				refundTx := model.Transaction{
					ID:                uuid.New(),
					TransactionNumber: fmt.Sprintf("TX-REF-%d-%s", time.Now().UnixNano(), uuid.New().String()[:6]),
					CustomerID:        &customer.ID,
					OrderID:           &order.ID,
					CustomerPhone:     customer.Phone,
					CustomerEmail:     customer.Email,
					AmountToman:       order.TotalAmountToman,
					OrderType:         model.TxTypeRefund,
					PaymentPlatform:   model.PlatformBalance,
					Status:            model.TxStatusSuccess,
					Description:       fmt.Sprintf("استرداد وجه سفارش %s به کیف پول توسط مدیر %s", order.OrderNumber, adminUsername),
				}
				if err := tx.Create(&refundTx).Error; err != nil {
					return err
				}
			}
		}

		updates := map[string]interface{}{
			"status":     newStatus,
			"updated_at": now,
		}
		if req.OperatorNotes != "" {
			updates["operator_notes"] = req.OperatorNotes
		}
		if newStatus == model.OrderCompleted {
			updates["completed_at"] = &now
			updates["customer_credentials_encrypted"] = ""
		} else if newStatus == model.OrderPaid && order.PaidAt == nil {
			updates["paid_at"] = &now
		}
		if err := tx.Model(&model.Order{}).Where("id = ?", order.ID).Updates(updates).Error; err != nil {
			return err
		}
		return nil
	})
	if txErr != nil {
		return txErr
	}

	auditLog := model.AdminActionLog{
		AdminUsername: adminUsername,
		Action:        "update_order_status",
		Resource:      "order",
		ResourceID:    orderID.String(),
		Description:   fmt.Sprintf("تغییر وضعیت سفارش %s از %s به %s توسط مدیر %s (استرداد به کیف: %v)", orderNumber, oldStatus, newStatus, adminUsername, req.RefundToWallet),
	}
	_ = l.svcCtx.DB.WithContext(l.ctx).Create(&auditLog).Error
	_ = orderTotal
	_ = orderPhone
	_ = orderEmail
	_ = customerID
	return nil
}

func (l *OrderDeskLogic) RetryOrderBotFulfillment(orderIDOrNo string) (*types.RetryBotFulfillmentResponse, error) {
	var order model.Order
	query := l.svcCtx.DB.WithContext(l.ctx).Preload("Items")
	if u, err := uuid.Parse(orderIDOrNo); err == nil {
		query = query.Where("id = ?", u)
	} else {
		query = query.Where("order_number = ?", orderIDOrNo)
	}
	if err := query.First(&order).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.OrderNotFound)
	}

	var unfulfilledItem *model.OrderItem
	for i := range order.Items {
		if order.Items[i].DeliveredPayload == "" {
			unfulfilledItem = &order.Items[i]
			break
		}
	}

	if unfulfilledItem == nil {
		return &types.RetryBotFulfillmentResponse{
			Success: true,
			Message: "تمامی آیتم‌های این سفارش قبلاً تحویل داده شده‌اند",
			Status:  string(order.Status),
		}, nil
	}

	// Lookup product to find external provider & ID
	var prod model.Product
	if err := l.svcCtx.DB.WithContext(l.ctx).Where("id = ?", unfulfilledItem.ProductID).First(&prod).Error; err != nil {
		return nil, xerr.NewErrMsg("محصول مرتبط با سفارش یافت نشد")
	}

	itemQty := unfulfilledItem.Quantity
	if itemQty <= 0 {
		itemQty = 1
	}
	botReq := fulfillment.ProviderOrderRequest{
		Quantity:       itemQty,
		IdempotencyKey: fmt.Sprintf("%s_%s", order.ID.String(), unfulfilledItem.ID.String()),
		OrderID:        order.ID.String(),
		OrderItemID:    unfulfilledItem.ID.String(),
		CustomerEmail:  order.CustomerEmail,
	}
	orderRes, usedSource, oErr := l.svcCtx.FulfillmentManager.FulfillWithRouting(
		l.svcCtx.DB.WithContext(l.ctx), prod, "", "", 0, botReq,
	)
	if oErr != nil || orderRes == nil || !orderRes.Success {
		errMsg := "خطا در صدور از ربات (احتمالاً موجودی ربات یا کیف پول ناکافی است)"
		if oErr != nil {
			errMsg = oErr.Error()
		}
		return nil, fmt.Errorf("تلاش مجدد ناموفق: %s", errMsg)
	}
	if orderRes.DeliveredPayload == "" {
		unfulfilledItem.ExternalOrderID = orderRes.OrderID
		unfulfilledItem.ExternalProvider = usedSource
		unfulfilledItem.SourceKey = usedSource
		if orderRes.Instructions != "" {
			unfulfilledItem.Instructions = orderRes.Instructions
		}
		_ = l.svcCtx.DB.WithContext(l.ctx).Save(unfulfilledItem)
		msg := orderRes.Instructions
		if msg == "" {
			msg = "سفارش در حال پردازش توسط تامین‌کننده است؛ کمی بعد دوباره تلاش کنید."
		}
		return nil, fmt.Errorf("%s", msg)
	}

	// Save delivered payload, source and cost snapshot
	unfulfilledItem.DeliveredPayload = orderRes.DeliveredPayload
	if orderRes.PayloadType != "" {
		unfulfilledItem.DeliveredPayloadType = orderRes.PayloadType
	}
	unfulfilledItem.ExternalOrderID = orderRes.OrderID
	unfulfilledItem.ExternalProvider = usedSource
	unfulfilledItem.SourceKey = usedSource
	unfulfilledItem.CostUSD = orderRes.TotalCostUSD
	unfulfilledItem.CostToman = int64(orderRes.TotalCostUSD * float64(pricing.EffectiveUSDRate(l.svcCtx.DB.WithContext(l.ctx))))
	if orderRes.Instructions != "" {
		unfulfilledItem.Instructions = orderRes.Instructions
	}
	_ = l.svcCtx.DB.WithContext(l.ctx).Save(unfulfilledItem)

	// Check if all items are completed
	allDone := true
	for _, it := range order.Items {
		if it.ID == unfulfilledItem.ID {
			continue
		}
		if it.DeliveredPayload == "" {
			allDone = false
			break
		}
	}

	now := time.Now()
	if allDone {
		order.Status = model.OrderCompleted
		order.CompletedAt = &now
		_ = l.svcCtx.DB.WithContext(l.ctx).Save(&order)

		// Send completion pattern SMS
		if order.CustomerPhone != "" {
			notifier := notification.NewSMSPatternNotifier(l.svcCtx)
			notifier.SendOrderCompletedAsync(order.CustomerPhone, order.OrderNumber, orderRes.DeliveredPayload)
		}
		go func(phone string) {
			_ = loyalty.RecalculateByPhone(context.Background(), l.svcCtx.DB, phone)
		}(order.CustomerPhone)
	}

	return &types.RetryBotFulfillmentResponse{
		Success:          true,
		Message:          "تحویل آنی از ربات با موفقیت انجام شد و سفارش تکمیل گردید",
		Status:           string(order.Status),
		DeliveredPayload: orderRes.DeliveredPayload,
	}, nil
}
