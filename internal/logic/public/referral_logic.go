package public

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ReferralLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReferralLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReferralLogic {
	return &ReferralLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ReferralLogic) GetReferralStats(customerPhone string) (*types.ReferralStatsResponse, error) {
	// 1. Check referral system status
	systemStatus := "active"
	var refSetting model.SystemSetting
	if err := l.svcCtx.DB.WithContext(l.ctx).Where("category = ? AND `key` = ?", "loyalty", "referral_enabled").First(&refSetting).Error; err == nil {
		val := strings.ToLower(strings.TrimSpace(refSetting.Value))
		if val == "false" || val == "disabled" {
			systemStatus = "disabled"
		} else if val == "coming_soon" {
			systemStatus = "coming_soon"
		} else {
			systemStatus = "active"
		}
	}

	// 2. Dynamic commission rate
	commissionRate := 10.0
	var rateSetting model.SystemSetting
	if err := l.svcCtx.DB.WithContext(l.ctx).Where("category = ? AND `key` = ?", "loyalty", "referral_commission_rate").First(&rateSetting).Error; err == nil {
		if rateVal, err := strconv.ParseFloat(strings.TrimSpace(rateSetting.Value), 64); err == nil && rateVal > 0 {
			commissionRate = rateVal
		}
	}

	// 3. Dynamic bonus and min withdraw
	var bonusAmount int64 = 20000
	var bonusSetting model.SystemSetting
	if err := l.svcCtx.DB.WithContext(l.ctx).Where("category = ? AND `key` = ?", "loyalty", "referral_bonus_amount").First(&bonusSetting).Error; err == nil {
		if bVal, err := strconv.ParseInt(strings.TrimSpace(bonusSetting.Value), 10, 64); err == nil && bVal >= 0 {
			bonusAmount = bVal
		}
	}

	var minWithdraw int64 = 50000
	var minWithdrawSetting model.SystemSetting
	if err := l.svcCtx.DB.WithContext(l.ctx).Where("category = ? AND `key` = ?", "loyalty", "referral_min_withdraw").First(&minWithdrawSetting).Error; err == nil {
		if mwVal, err := strconv.ParseInt(strings.TrimSpace(minWithdrawSetting.Value), 10, 64); err == nil && mwVal >= 0 {
			minWithdraw = mwVal
		}
	}

	if systemStatus == "disabled" {
		return &types.ReferralStatsResponse{
			SystemStatus:          "disabled",
			CommissionRatePercent: commissionRate,
			BonusAmountToman:      bonusAmount,
			MinWithdrawToman:      minWithdraw,
		}, nil
	}

	if customerPhone == "" {
		return &types.ReferralStatsResponse{
			SystemStatus:          systemStatus,
			CommissionRatePercent: commissionRate,
			BonusAmountToman:      bonusAmount,
			MinWithdrawToman:      minWithdraw,
		}, nil
	}

	var customer model.Customer
	if err := l.svcCtx.DB.WithContext(l.ctx).Where("phone = ?", customerPhone).First(&customer).Error; err != nil {
		return &types.ReferralStatsResponse{
			SystemStatus:          systemStatus,
			CommissionRatePercent: commissionRate,
			BonusAmountToman:      bonusAmount,
			MinWithdrawToman:      minWithdraw,
		}, nil
	}

	// Count total referred users
	var totalReferrals int64
	l.svcCtx.DB.WithContext(l.ctx).Model(&model.Referral{}).
		Where("referrer_customer_id = ?", customer.ID).
		Count(&totalReferrals)

	// Count successful orders made by referred customers
	var successfulOrders int64
	l.svcCtx.DB.WithContext(l.ctx).Model(&model.ReferralCommission{}).
		Where("referrer_customer_id = ?", customer.ID).
		Count(&successfulOrders)

	// Sum total lifetime commission
	var totalCommissionToman int64
	l.svcCtx.DB.WithContext(l.ctx).Model(&model.ReferralCommission{}).
		Where("referrer_customer_id = ?", customer.ID).
		Select("COALESCE(SUM(commission_toman), 0)").
		Scan(&totalCommissionToman)

	referralCode := customer.ReferralCode
	if referralCode == "" {
		referralCode = fmt.Sprintf("ANX-%s", customer.Phone[len(customer.Phone)-4:])
	}

	return &types.ReferralStatsResponse{
		SystemStatus:                systemStatus,
		ReferralCode:                referralCode,
		ReferralURL:                 fmt.Sprintf("https://anahix.com/?ref=%s", referralCode),
		CommissionRatePercent:       commissionRate,
		TotalReferrals:              int(totalReferrals),
		SuccessfulOrders:            int(successfulOrders),
		TotalCommissionToman:        totalCommissionToman,
		WithdrawableCommissionToman: customer.ReferralBalanceToman,
		BonusAmountToman:            bonusAmount,
		MinWithdrawToman:            minWithdraw,
	}, nil
}

func (l *ReferralLogic) TransferToWallet(customerPhone string) (*types.TransferCommissionResponse, error) {
	var result *types.TransferCommissionResponse
	err := l.svcCtx.DB.WithContext(l.ctx).Transaction(func(tx *gorm.DB) error {
		var customer model.Customer
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("phone = ? AND is_active = ?", customerPhone, true).First(&customer).Error; err != nil {
			return xerr.NewErrMsg("کاربر یافت نشد")
		}

		if customer.ReferralBalanceToman <= 0 {
			return xerr.NewErrMsg("موجودی کمیسیون قابل انتقال صفر است")
		}
		transferAmount := customer.ReferralBalanceToman

		res := tx.Model(&model.Customer{}).
			Where("id = ? AND referral_balance_toman >= ?", customer.ID, transferAmount).
			Updates(map[string]interface{}{
				"balance_toman":          gorm.Expr("balance_toman + ?", transferAmount),
				"referral_balance_toman": gorm.Expr("referral_balance_toman - ?", transferAmount),
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return xerr.NewErrMsg("انتقال کمیسیون هم‌زمان انجام شد؛ لطفاً مجدداً تلاش کنید")
		}

		if err := tx.Model(&model.ReferralCommission{}).
			Where("referrer_customer_id = ? AND status = ?", customer.ID, model.CommissionConfirmed).
			Update("status", model.CommissionTransferredToWallet).Error; err != nil {
			return err
		}

		txNum := fmt.Sprintf("TX-REF-%d-%s", time.Now().UnixNano(), uuid.New().String()[:6])
		ledgerTx := model.Transaction{
			ID:                uuid.New(),
			TransactionNumber: txNum,
			OrderType:         model.TxTypeDeposit,
			CustomerPhone:     customer.Phone,
			CustomerEmail:     customer.Email,
			AmountToman:       transferAmount,
			PaymentPlatform:   model.PlatformBalance,
			PaymentRefID:      "REFERRAL_TRANSFER",
			Status:            model.TxStatusSuccess,
			Description:       fmt.Sprintf("انتقال کمیسیون معرف به موجودی کیف پول (%d تومان)", transferAmount),
			CreatedAt:         time.Now(),
		}
		if err := tx.Create(&ledgerTx).Error; err != nil {
			return err
		}

		result = &types.TransferCommissionResponse{
			TransferredToman: transferAmount,
			NewBalanceToman:  customer.BalanceToman + transferAmount,
			Message:          fmt.Sprintf("مبلغ %d تومان کمیسیون با موفقیت به کیف پول منتقل گردید", transferAmount),
		}
		return nil
	})
	if err != nil {
		if codeErr, ok := err.(*xerr.CodeError); ok {
			return nil, codeErr
		}
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	return result, nil
}
