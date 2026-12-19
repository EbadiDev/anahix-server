package public

import (
	"fmt"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/logic/pricing"
	"github.com/EbadiDev/anahix-server/internal/logic/provider/fulfillment"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ReconcilePendingSupplierOrders polls async supplier orders (e.g. AISUBS
// processing) for items that have an external_order_id but no delivered payload
// yet. Delivered items are completed automatically; failed supplier orders
// raise an alert and refund wallet-paid orders once.
func (l *OrderLogic) ReconcilePendingSupplierOrders(limit int) (int, error) {
	if limit <= 0 {
		limit = 50
	}
	var items []model.OrderItem
	if err := l.svcCtx.DB.WithContext(l.ctx).
		Where("delivered_payload = ? AND external_order_id <> ? AND external_provider <> ?", "", "", "").
		Limit(limit).Find(&items).Error; err != nil {
		return 0, err
	}
	if len(items) == 0 {
		return 0, nil
	}

	reconciled := 0
	for _, item := range items {
		var order model.Order
		if err := l.svcCtx.DB.WithContext(l.ctx).First(&order, "id = ?", item.OrderID).Error; err != nil {
			continue
		}
		switch order.Status {
		case model.OrderPaid, model.OrderInQueue, model.OrderProcessing, model.OrderAwaitingCustomerAction:
		default:
			continue
		}
		cfg, err := fulfillment.LoadProviderConfig(l.svcCtx.DB.WithContext(l.ctx), item.ExternalProvider)
		if err != nil || strings.TrimSpace(cfg.APIKey) == "" {
			continue
		}
		if cfg.Key == "" {
			cfg.Key = item.ExternalProvider
		}
		res, err := l.svcCtx.FulfillmentManager.PollOrderStatus(item.ExternalProvider, cfg, item.ExternalOrderID)
		if err != nil || res == nil {
			continue
		}

		if res.Success {
			if res.DeliveredPayload == "" {
				continue
			}
			rate := pricing.EffectiveUSDRate(l.svcCtx.DB.WithContext(l.ctx))
			updates := map[string]interface{}{
				"delivered_payload": res.DeliveredPayload,
				"external_provider": item.ExternalProvider,
				"source_key":        item.ExternalProvider,
				"updated_at":        time.Now(),
			}
			if res.PayloadType != "" {
				updates["delivered_payload_type"] = res.PayloadType
			}
			if res.TotalCostUSD > 0 {
				updates["cost_usd"] = res.TotalCostUSD
				updates["cost_toman"] = int64(res.TotalCostUSD * float64(rate))
			}
			if res.Instructions != "" {
				updates["instructions"] = res.Instructions
			}
			if err := l.svcCtx.DB.WithContext(l.ctx).Model(&model.OrderItem{}).Where("id = ?", item.ID).Updates(updates).Error; err != nil {
				continue
			}
			reconciled++
			l.archiveAttempt(&order, &item, "reconciled", res, nil)

			var allItems []model.OrderItem
			_ = l.svcCtx.DB.WithContext(l.ctx).Where("order_id = ?", order.ID).Find(&allItems).Error
			allDelivered := len(allItems) > 0
			for _, it := range allItems {
				if it.DeliveredPayload == "" {
					allDelivered = false
					break
				}
			}
			if allDelivered {
				now := time.Now()
				_ = l.svcCtx.DB.WithContext(l.ctx).Model(&model.Order{}).
					Where("id = ? AND status IN ?", order.ID, []model.OrderStatus{
						model.OrderPaid, model.OrderInQueue, model.OrderProcessing, model.OrderAwaitingCustomerAction,
					}).
					Updates(map[string]interface{}{"status": model.OrderCompleted, "completed_at": &now, "updated_at": now}).Error
			}
		} else if res.Error != "" {
			_ = l.svcCtx.DB.WithContext(l.ctx).Model(&model.OrderItem{}).Where("id = ?", item.ID).
				Update("instructions", "خطا در تحویل تامین‌کننده: "+res.Error).Error
			l.archiveAttempt(&order, &item, "failed_reconcile", res, nil)
			l.recordFulfillmentAlert(item.ExternalProvider, fmt.Sprintf("سفارش %s آیتم %s: %s", order.OrderNumber, item.ID, res.Error))
			if order.PaymentMethod == model.PaymentMethodBalance && order.CustomerID != nil {
				l.refundFailedOrder(&order, res.Error)
			}
		}
	}
	return reconciled, nil
}

func (l *OrderLogic) archiveAttempt(order *model.Order, item *model.OrderItem, status string, res *fulfillment.ProviderOrderResultDTO, err error) {
	if !l.svcCtx.DB.WithContext(l.ctx).Migrator().HasTable(&model.SupplierOrderAttempt{}) {
		return
	}
	attempt := model.SupplierOrderAttempt{
		SourceKey:       item.ExternalProvider,
		OrderID:         &order.ID,
		OrderItemID:     &item.ID,
		ClientOrderID:   fmt.Sprintf("%s_%s", order.ID.String(), item.ID.String()),
		ExternalOrderID: item.ExternalOrderID,
		Status:          status,
	}
	if res != nil {
		attempt.CostUSD = res.TotalCostUSD
		attempt.ErrorMessage = res.Error
	}
	if err != nil {
		attempt.ErrorMessage = err.Error()
	}
	_ = l.svcCtx.DB.WithContext(l.ctx).Create(&attempt).Error
}

func (l *OrderLogic) recordFulfillmentAlert(sourceKey, message string) {
	if !l.svcCtx.DB.WithContext(l.ctx).Migrator().HasTable(&model.SupplierAlert{}) {
		return
	}
	var existing model.SupplierAlert
	if err := l.svcCtx.DB.WithContext(l.ctx).
		Where("source_key = ? AND alert_type = ? AND resolved = ?", sourceKey, "fulfillment_failed", false).
		First(&existing).Error; err == nil {
		_ = l.svcCtx.DB.WithContext(l.ctx).Model(&model.SupplierAlert{}).Where("id = ?", existing.ID).
			Update("message", message).Error
		return
	}
	_ = l.svcCtx.DB.WithContext(l.ctx).Create(&model.SupplierAlert{
		SourceKey: sourceKey, AlertType: "fulfillment_failed", Severity: "error", Message: message,
	}).Error
}

func (l *OrderLogic) refundFailedOrder(order *model.Order, reason string) {
	if order.CustomerID == nil || order.TotalAmountToman <= 0 {
		return
	}
	now := time.Now()
	_ = l.svcCtx.DB.WithContext(l.ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.Order{}).
			Where("id = ? AND status IN ?", order.ID, []model.OrderStatus{
				model.OrderPaid, model.OrderInQueue, model.OrderProcessing, model.OrderAwaitingCustomerAction,
			}).
			Updates(map[string]interface{}{"status": model.OrderRefunded, "updated_at": now})
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		if err := tx.Model(&model.Customer{}).Where("id = ?", *order.CustomerID).
			UpdateColumn("balance_toman", gorm.Expr("balance_toman + ?", order.TotalAmountToman)).Error; err != nil {
			return err
		}
		ledger := model.Transaction{
			ID:                uuid.New(),
			TransactionNumber: fmt.Sprintf("TX-RFD-%d-%s", now.UnixNano(), uuid.New().String()[:6]),
			OrderID:           &order.ID,
			CustomerID:        order.CustomerID,
			CustomerPhone:     order.CustomerPhone,
			CustomerEmail:     order.CustomerEmail,
			AmountToman:       order.TotalAmountToman,
			OrderType:         model.TxTypeRefund,
			PaymentPlatform:   model.PlatformBalance,
			Status:            model.TxStatusRefunded,
			Description:       fmt.Sprintf("استرداد خودکار وجه سفارش #%s به علت خطای تامین‌کننده: %s", order.OrderNumber, reason),
			CreatedAt:         now,
		}
		return tx.Create(&ledger).Error
	})
}
