package public

import (
	"fmt"
	"log"
	"time"

	"github.com/EbadiDev/anahix-server/internal/model"
	"gorm.io/gorm"
)

// ExpireStaleOrders expires unpaid orders past their deadline and releases any
// inventory reservations they hold. Safe to run periodically and concurrently.
func (l *OrderLogic) ExpireStaleOrders(limit int) (int, error) {
	if limit <= 0 {
		limit = 100
	}
	now := time.Now()
	var orders []model.Order
	if err := l.svcCtx.DB.WithContext(l.ctx).
		Where("status = ? AND expires_at IS NOT NULL AND expires_at < ?", model.OrderPendingPayment, now).
		Limit(limit).Find(&orders).Error; err != nil {
		return 0, err
	}

	expired := 0
	for _, o := range orders {
		err := l.svcCtx.DB.WithContext(l.ctx).Transaction(func(tx *gorm.DB) error {
			res := tx.Model(&model.Order{}).
				Where("id = ? AND status = ?", o.ID, model.OrderPendingPayment).
				Updates(map[string]interface{}{"status": model.OrderExpired, "updated_at": now})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return nil
			}
			if err := l.releaseOrderReservations(tx, o.ID); err != nil {
				return err
			}
			expired++
			return nil
		})
		if err != nil {
			log.Printf("⚠️ [Reaper] failed to expire order %s: %v", o.OrderNumber, err)
		}
	}

	// Release orphaned inventory reservations whose hold deadline elapsed.
	_ = l.svcCtx.DB.WithContext(l.ctx).Model(&model.InventoryItem{}).
		Where("status = ? AND reserved_until IS NOT NULL AND reserved_until < ?", model.InventoryReserved, now).
		Updates(map[string]interface{}{
			"status":            model.InventoryAvailable,
			"reserved_order_id": nil,
			"reserved_until":    nil,
		}).Error

	return expired, nil
}

// ExpireStaleOrders times out pending virtual-number orders past their deadline
// and refunds them exactly once.
func (l *VirtualNumberLogic) ExpireStaleOrders(limit int) (int, error) {
	if limit <= 0 {
		limit = 100
	}
	var orders []model.VirtualNumberOrder
	if err := l.svcCtx.DB.WithContext(l.ctx).
		Where("status = ? AND expires_at < ?", model.VNumStatusPending, time.Now()).
		Limit(limit).Find(&orders).Error; err != nil {
		return 0, err
	}

	expired := 0
	for i := range orders {
		order := orders[i]
		desc := fmt.Sprintf("استرداد وجه سفارش شماره مجازی #%s به علت انقضای مهلت دریافت پیامک (%s)", order.OrderNo, order.ServiceNameFA)
		if err := l.finalizeOrderAndRefund(&order, model.VNumStatusTimeout, desc); err != nil {
			log.Printf("⚠️ [Reaper] failed to expire virtual-number order %s: %v", order.OrderNo, err)
			continue
		}
		expired++
	}
	return expired, nil
}
