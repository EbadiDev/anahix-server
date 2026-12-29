package public

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// applyCouponUsage increments a coupon's usage counter and records the
// coupon_usages row idempotently (at most once per order).
func (l *OrderLogic) applyCouponUsage(tx *gorm.DB, coupon *model.Coupon, customerPhone string, orderID uuid.UUID, discountToman int64, now time.Time) error {
	if coupon == nil {
		return nil
	}

	var existing int64
	if err := tx.Model(&model.CouponUsage{}).
		Where("order_id = ? AND coupon_id = ?", orderID, coupon.ID).
		Count(&existing).Error; err != nil {
		return err
	}
	if existing > 0 {
		return nil
	}

	if err := tx.Model(&model.Coupon{}).
		Where("id = ?", coupon.ID).
		UpdateColumn("current_usage", gorm.Expr("current_usage + 1")).Error; err != nil {
		return err
	}

	return tx.Create(&model.CouponUsage{
		ID:            uuid.New(),
		CouponID:      coupon.ID,
		CustomerPhone: customerPhone,
		OrderID:       orderID,
		DiscountToman: discountToman,
		CreatedAt:     now,
	}).Error
}

func (l *OrderLogic) applyCouponUsageByCode(tx *gorm.DB, code, customerPhone string, orderID uuid.UUID, discountToman int64, now time.Time) error {
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" {
		return nil
	}
	var coupon model.Coupon
	if err := tx.Where("code = ?", code).First(&coupon).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	return l.applyCouponUsage(tx, &coupon, customerPhone, orderID, discountToman, now)
}

// applyReferralCommission records a referral link/commission once per order and
// credits the referrer using an atomic SQL increment.
func (l *OrderLogic) applyReferralCommission(tx *gorm.DB, referralCode string, orderID uuid.UUID, customerPhone string, customerID *uuid.UUID, amountToman int64, now time.Time) error {
	code := strings.TrimSpace(referralCode)
	if code == "" || amountToman <= 0 {
		return nil
	}

	var refSetting model.SystemSetting
	isRefActive := true
	if err := tx.Where("category = ? AND `key` = ?", "loyalty", "referral_enabled").First(&refSetting).Error; err == nil {
		val := strings.ToLower(strings.TrimSpace(refSetting.Value))
		if val == "false" || val == "disabled" || val == "coming_soon" {
			isRefActive = false
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if !isRefActive {
		return nil
	}

	var referrer model.Customer
	if err := tx.Where("referral_code = ?", code).First(&referrer).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}

	if customerID == nil && customerPhone != "" {
		var cust model.Customer
		if err := tx.Where("phone = ?", customerPhone).First(&cust).Error; err == nil {
			customerID = &cust.ID
		}
	}
	if customerID == nil {
		return nil
	}
	if referrer.ID == *customerID || (customerPhone != "" && referrer.Phone == customerPhone) {
		return nil
	}

	commissionPct := 10.0
	var commSetting model.SystemSetting
	if err := tx.Where("category = ? AND `key` = ?", "loyalty", "referral_commission_rate").First(&commSetting).Error; err == nil {
		if parsedRate, err := strconv.ParseFloat(strings.TrimSpace(commSetting.Value), 64); err == nil && parsedRate > 0 {
			commissionPct = parsedRate
		}
	}
	commissionRate := commissionPct / 100.0
	commissionToman := int64(float64(amountToman) * commissionRate)
	if commissionToman <= 0 {
		return nil
	}

	var existingComm int64
	if err := tx.Model(&model.ReferralCommission{}).Where("order_id = ?", orderID).Count(&existingComm).Error; err != nil {
		return err
	}
	if existingComm > 0 {
		return nil
	}

	var existingRef model.Referral
	if err := tx.Where("referred_customer_id = ?", *customerID).First(&existingRef).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if err := tx.Create(&model.Referral{
				ID:                 uuid.New(),
				ReferrerCustomerID: referrer.ID,
				ReferredCustomerID: *customerID,
				ReferralCode:       code,
				CreatedAt:          now,
			}).Error; err != nil {
				return err
			}
		} else {
			return err
		}
	}

	if err := tx.Create(&model.ReferralCommission{
		ID:                 uuid.New(),
		ReferrerCustomerID: referrer.ID,
		ReferredCustomerID: *customerID,
		OrderID:            orderID,
		OrderAmountToman:   amountToman,
		CommissionToman:    commissionToman,
		CommissionRate:     commissionRate,
		Status:             model.CommissionConfirmed,
		CreatedAt:          now,
	}).Error; err != nil {
		return err
	}

	return tx.Model(&model.Customer{}).
		Where("id = ?", referrer.ID).
		UpdateColumn("referral_balance_toman", gorm.Expr("referral_balance_toman + ?", commissionToman)).Error
}

// settleReservedInventory converts inventory items reserved for this order into
// sold/delivered rows and copies the decrypted payload into the order item.
func (l *OrderLogic) settleReservedInventory(tx *gorm.DB, order *model.Order, now time.Time) error {
	for i := range order.Items {
		item := &order.Items[i]
		if item.InventoryItemID == nil || item.DeliveredPayload != "" {
			continue
		}

		var inv model.InventoryItem
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", *item.InventoryItemID).First(&inv).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				continue
			}
			return err
		}
		if inv.ReservedOrderID != nil && *inv.ReservedOrderID != order.ID {
			continue
		}

		inv.Status = model.InventorySold
		inv.SoldAt = &now
		inv.DeliveredAt = &now
		inv.ReservedOrderID = &order.ID
		if err := tx.Save(&inv).Error; err != nil {
			return err
		}

		if l.svcCtx.Vault == nil {
			continue
		}
		dec, err := l.svcCtx.Vault.Decrypt(inv.PayloadEncrypted)
		if err != nil {
			return fmt.Errorf("failed to decrypt inventory payload: %w", err)
		}
		item.DeliveredPayload = dec
		if err := tx.Model(&model.OrderItem{}).
			Where("id = ?", item.ID).
			UpdateColumn("delivered_payload", dec).Error; err != nil {
			return err
		}
	}
	return nil
}

// decrementManualStock decrements manual stock for paid orders using row locks.
func (l *OrderLogic) decrementManualStock(tx *gorm.DB, order *model.Order) error {
	for _, item := range order.Items {
		var prod model.Product
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", item.ProductID).First(&prod).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				continue
			}
			return err
		}
		if prod.StockMode != "manual" {
			continue
		}
		newStock := prod.ManualStock - item.Quantity
		if newStock < 0 {
			newStock = 0
		}
		if err := tx.Model(&model.Product{}).
			Where("id = ?", prod.ID).
			UpdateColumn("manual_stock", newStock).Error; err != nil {
			return err
		}
	}
	return nil
}

// releaseOrderReservations returns reserved inventory items to available stock
// when an unpaid order is cancelled or expires.
func (l *OrderLogic) releaseOrderReservations(tx *gorm.DB, orderID uuid.UUID) error {
	return tx.Model(&model.InventoryItem{}).
		Where("reserved_order_id = ? AND status = ?", orderID, model.InventoryReserved).
		Updates(map[string]interface{}{
			"status":            model.InventoryAvailable,
			"reserved_order_id": nil,
			"reserved_until":    nil,
		}).Error
}
