package pricing

import (
	"strconv"

	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/pkg/exchangerate"
	"gorm.io/gorm"
)

// EffectiveUSDRate resolves the current USD->IRT rate using the same
// dual-priority engine used by the storefront.
func EffectiveUSDRate(db *gorm.DB) int64 {
	ratePriority := "manual"
	var vnSetting model.SystemSetting
	if err := db.Where("`key` IN (?, ?)", "vn_rate_priority", "fivesim_rate_priority").First(&vnSetting).Error; err == nil {
		ratePriority = vnSetting.Value
	}
	usdRate := int64(95000)
	var usdRateSetting model.SystemSetting
	if err := db.Where("`key` IN (?, ?)", "vn_usd_rate", "fivesim_usd_rate").First(&usdRateSetting).Error; err == nil {
		if val, err := strconv.ParseInt(usdRateSetting.Value, 10, 64); err == nil && val > 0 {
			usdRate = val
		}
	}
	rate, _, _ := exchangerate.GetDefaultClient().ResolveRate(ratePriority, usdRate)
	return rate
}
