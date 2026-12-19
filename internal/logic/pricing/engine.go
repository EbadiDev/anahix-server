package pricing

import (
	"math"

	"github.com/EbadiDev/anahix-server/internal/model"
	"gorm.io/gorm"
)

type Effective struct {
	MarginPercent    float64
	FixedMarkupToman int64
	MinPriceToman    int64
	MaxPriceToman    int64
	RoundingStep     int
}

// Resolve merges enabled pricing rules matching source/group/product scopes
// (ordered by priority ascending) over the provided defaults.
func Resolve(db *gorm.DB, sourceKey, groupTag, productID string, defaults Effective) Effective {
	eff := defaults
	if eff.RoundingStep <= 0 {
		eff.RoundingStep = 500
	}
	if db == nil || !db.Migrator().HasTable(&model.PricingRule{}) {
		return eff
	}

	var rules []model.PricingRule
	query := db.Where("enabled = ?", true).
		Where("(scope_type = ?) OR (scope_type = ? AND scope_key = ?) OR (scope_type = ? AND scope_key = ?) OR (scope_type = ? AND scope_key = ?)",
			"global",
			"source", sourceKey,
			"group", groupTag,
			"product", productID)
	if err := query.Order("priority asc, created_at asc").Find(&rules).Error; err != nil {
		return eff
	}
	for _, r := range rules {
		if r.MarginPercent != nil {
			eff.MarginPercent = *r.MarginPercent
		}
		if r.FixedMarkupToman != nil {
			eff.FixedMarkupToman = *r.FixedMarkupToman
		}
		if r.MinPriceToman != nil {
			eff.MinPriceToman = *r.MinPriceToman
		}
		if r.MaxPriceToman != nil {
			eff.MaxPriceToman = *r.MaxPriceToman
		}
		if r.RoundingStep != nil && *r.RoundingStep > 0 {
			eff.RoundingStep = *r.RoundingStep
		}
	}
	if eff.RoundingStep <= 0 {
		eff.RoundingStep = 500
	}
	return eff
}

// Calculate computes the suggested Toman selling price from a USD cost.
func Calculate(costUSD float64, usdRate int64, eff Effective) (costToman int64, priceToman int64) {
	if costUSD <= 0 || usdRate <= 0 {
		return 0, 0
	}
	costToman = int64(math.Round(costUSD * float64(usdRate)))
	raw := float64(costToman)*(1.0+eff.MarginPercent/100.0) + float64(eff.FixedMarkupToman)
	step := eff.RoundingStep
	if step <= 0 {
		step = 500
	}
	priceToman = int64(math.Ceil(raw/float64(step))) * int64(step)
	if eff.MinPriceToman > 0 && priceToman < eff.MinPriceToman {
		priceToman = eff.MinPriceToman
	}
	if eff.MaxPriceToman > 0 && priceToman > eff.MaxPriceToman {
		priceToman = eff.MaxPriceToman
	}
	if priceToman < 0 {
		priceToman = 0
	}
	return costToman, priceToman
}
