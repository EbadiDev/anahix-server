package public

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func couponLimitMessage(db *gorm.DB, coupon *model.Coupon, customerID *uuid.UUID) (string, error) {
	if coupon.PerUserLimit <= 0 {
		return "", nil
	}
	if customerID == nil {
		return "برای استفاده از این کد تخفیف وارد حساب خود شوید", nil
	}
	orders := db.Model(&model.Order{}).Select("id").Where("customer_id = ?", *customerID)
	var used int64
	if err := db.Model(&model.CouponUsage{}).Where("coupon_id = ? AND order_id IN (?)", coupon.ID, orders).Count(&used).Error; err != nil {
		return "", xerr.NewErrCode(xerr.DatabaseError)
	}
	if used >= int64(coupon.PerUserLimit) {
		return "سقف استفاده از این کد تخفیف برای حساب شما تکمیل شده است", nil
	}
	return "", nil
}

type CouponLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCouponLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CouponLogic {
	return &CouponLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *CouponLogic) ValidateCoupon(req *types.ValidateCouponRequest) (*types.ValidateCouponResponse, error) {
	code := strings.ToUpper(strings.TrimSpace(req.Code))
	if code == "" {
		return nil, xerr.NewErrMsg("کد تخفیف معتبر نیست")
	}

	var coupon model.Coupon
	err := l.svcCtx.DB.WithContext(l.ctx).Where("code = ? AND is_active = ?", code, true).First(&coupon).Error
	if err != nil {
		return &types.ValidateCouponResponse{
			Valid:   false,
			Code:    code,
			Message: "کد تخفیف وارد شده نامعتبر یا منقضی شده است",
		}, nil
	}

	// 1. Expiration & Start date check
	now := time.Now()
	if coupon.StartsAt != nil && now.Before(*coupon.StartsAt) {
		return &types.ValidateCouponResponse{
			Valid:   false,
			Code:    code,
			Message: "مهلت استفاده از این کد تخفیف هنوز آغاز نشده است",
		}, nil
	}
	if coupon.ExpiresAt != nil && now.After(*coupon.ExpiresAt) {
		return &types.ValidateCouponResponse{
			Valid:   false,
			Code:    code,
			Message: "مهلت استفاده از این کد تخفیف به پایان رسیده است",
		}, nil
	}

	// 2. Global Max Usage check
	if coupon.MaxUsage > 0 && coupon.CurrentUsage >= coupon.MaxUsage {
		return &types.ValidateCouponResponse{
			Valid:   false,
			Code:    code,
			Message: "سقف استفاده سراسری از این کد تخفیف تکمیل شده است",
		}, nil
	}

	// 3. Minimum Order Amount check
	if coupon.MinOrderAmountToman > 0 && req.SubtotalToman < coupon.MinOrderAmountToman {
		return &types.ValidateCouponResponse{
			Valid:   false,
			Code:    code,
			Message: "حداقل مبلغ سفارش برای استفاده از این کد تخفیف رعایت نشده است",
		}, nil
	}

	// 4. Category check (if coupon is restricted to a category)
	if coupon.Category != "" && coupon.Category != "all" && req.Category != "" && req.Category != coupon.Category {
		return &types.ValidateCouponResponse{
			Valid:   false,
			Code:    code,
			Message: "این کد تخفیف برای دسته‌بندی محصول انتخابی قابل استفاده نیست",
		}, nil
	}

	// 5. Per-User Usage check
	if message, err := couponLimitMessage(l.svcCtx.DB.WithContext(l.ctx), &coupon, req.AuthCustomerID); err != nil {
		return nil, err
	} else if message != "" {
		return &types.ValidateCouponResponse{Code: code, Message: message}, nil
	}

	// Calculate discount
	var discountToman int64
	if coupon.DiscountType == model.DiscountTypePercentage {
		discountToman = (req.SubtotalToman * coupon.DiscountValue) / 100
		if coupon.MaxDiscountToman > 0 && discountToman > coupon.MaxDiscountToman {
			discountToman = coupon.MaxDiscountToman
		}
	} else {
		discountToman = coupon.DiscountValue
	}

	if discountToman > req.SubtotalToman {
		discountToman = req.SubtotalToman
	}

	finalAmount := req.SubtotalToman - discountToman

	return &types.ValidateCouponResponse{
		Valid:            true,
		Code:             coupon.Code,
		DiscountType:     string(coupon.DiscountType),
		DiscountValue:    coupon.DiscountValue,
		DiscountToman:    discountToman,
		FinalAmountToman: finalAmount,
		Message:          "کد تخفیف با موفقیت اعمال شد",
	}, nil
}

// ListPublicPromotions returns active, non-expired coupons to show as ready chips in storefront
func (l *CouponLogic) ListPublicPromotions() ([]types.PublicPromotionCoupon, error) {
	var coupons []model.Coupon
	now := time.Now()
	err := l.svcCtx.DB.WithContext(l.ctx).
		Where("is_active = ? AND show_in_cart = ? AND (expires_at IS NULL OR expires_at > ?) AND (starts_at IS NULL OR starts_at <= ?)", true, true, now, now).
		Order("discount_value desc").
		Find(&coupons).Error
	if err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	result := make([]types.PublicPromotionCoupon, 0, len(coupons))
	for _, c := range coupons {
		label := strings.TrimSpace(c.Label)
		if label == "" {
			if c.DiscountType == model.DiscountTypePercentage {
				label = fmt.Sprintf("%d%% تخفیف", c.DiscountValue)
			} else {
				if c.DiscountValue >= 1000 {
					label = fmt.Sprintf("%d هزار تومان تخفیف", c.DiscountValue/1000)
				} else {
					label = fmt.Sprintf("%d تومان تخفیف", c.DiscountValue)
				}
			}
		}
		result = append(result, types.PublicPromotionCoupon{
			Code:          c.Code,
			Label:         label,
			DiscountType:  string(c.DiscountType),
			DiscountValue: c.DiscountValue,
		})
	}

	return result, nil
}
