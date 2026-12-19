package admin

import (
	"context"
	"errors"
	"strings"

	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type PricingAdminLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPricingAdminLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PricingAdminLogic {
	return &PricingAdminLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *PricingAdminLogic) List() ([]model.PricingRule, error) {
	var rules []model.PricingRule
	if err := l.svcCtx.DB.WithContext(l.ctx).Order("priority asc, created_at asc").Find(&rules).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	return rules, nil
}

func validatePricingRule(req *types.UpsertPricingRuleRequest) error {
	req.ScopeType = strings.ToLower(strings.TrimSpace(req.ScopeType))
	req.ScopeKey = strings.TrimSpace(req.ScopeKey)
	switch req.ScopeType {
	case "global":
		req.ScopeKey = "*"
	case "source", "group", "product":
		if req.ScopeKey == "" {
			return xerr.NewErrCodeMsg(xerr.InvalidParams, "scope_key الزامی است")
		}
	default:
		return xerr.NewErrCodeMsg(xerr.InvalidParams, "scope_type باید global، source، group یا product باشد")
	}
	if req.MarginPercent != nil && *req.MarginPercent < 0 {
		return xerr.NewErrCodeMsg(xerr.InvalidParams, "درصد مارجین نمی‌تواند منفی باشد")
	}
	if req.RoundingStep != nil && *req.RoundingStep < 0 {
		return xerr.NewErrCodeMsg(xerr.InvalidParams, "گام رند کردن نامعتبر است")
	}
	if req.MinPriceToman != nil && *req.MinPriceToman < 0 {
		return xerr.NewErrCodeMsg(xerr.InvalidParams, "حداقل قیمت نامعتبر است")
	}
	if req.MaxPriceToman != nil && *req.MaxPriceToman < 0 {
		return xerr.NewErrCodeMsg(xerr.InvalidParams, "حداکثر قیمت نامعتبر است")
	}
	if req.MinPriceToman != nil && req.MaxPriceToman != nil && *req.MaxPriceToman > 0 && *req.MinPriceToman > *req.MaxPriceToman {
		return xerr.NewErrCodeMsg(xerr.InvalidParams, "حداقل قیمت نباید از حداکثر بیشتر باشد")
	}
	return nil
}

func (l *PricingAdminLogic) Create(req *types.UpsertPricingRuleRequest) (*model.PricingRule, error) {
	if err := validatePricingRule(req); err != nil {
		return nil, err
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	rule := model.PricingRule{
		Name:             strings.TrimSpace(req.Name),
		ScopeType:        req.ScopeType,
		ScopeKey:         req.ScopeKey,
		MarginPercent:    req.MarginPercent,
		FixedMarkupToman: req.FixedMarkupToman,
		MinPriceToman:    req.MinPriceToman,
		MaxPriceToman:    req.MaxPriceToman,
		RoundingStep:     req.RoundingStep,
		Priority:         req.Priority,
		Enabled:          enabled,
	}
	if err := l.svcCtx.DB.WithContext(l.ctx).Create(&rule).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	return &rule, nil
}

func (l *PricingAdminLogic) Update(idStr string, req *types.UpsertPricingRuleRequest) (*model.PricingRule, error) {
	id, err := uuid.Parse(idStr)
	if err != nil {
		return nil, xerr.NewErrCode(xerr.InvalidParams)
	}
	if err := validatePricingRule(req); err != nil {
		return nil, err
	}
	var rule model.PricingRule
	if err := l.svcCtx.DB.WithContext(l.ctx).First(&rule, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, xerr.NewErrMsg("قانون قیمت‌گذاری یافت نشد")
		}
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	rule.Name = strings.TrimSpace(req.Name)
	rule.ScopeType = req.ScopeType
	rule.ScopeKey = req.ScopeKey
	rule.MarginPercent = req.MarginPercent
	rule.FixedMarkupToman = req.FixedMarkupToman
	rule.MinPriceToman = req.MinPriceToman
	rule.MaxPriceToman = req.MaxPriceToman
	rule.RoundingStep = req.RoundingStep
	rule.Priority = req.Priority
	if req.Enabled != nil {
		rule.Enabled = *req.Enabled
	}
	if err := l.svcCtx.DB.WithContext(l.ctx).Save(&rule).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	return &rule, nil
}

func (l *PricingAdminLogic) Delete(idStr string) error {
	id, err := uuid.Parse(idStr)
	if err != nil {
		return xerr.NewErrCode(xerr.InvalidParams)
	}
	if err := l.svcCtx.DB.WithContext(l.ctx).Delete(&model.PricingRule{}, "id = ?", id).Error; err != nil {
		return xerr.NewErrCode(xerr.DatabaseError)
	}
	return nil
}
