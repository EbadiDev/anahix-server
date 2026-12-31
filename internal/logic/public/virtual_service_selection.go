package public

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
)

const VirtualServiceSelectionKey = "vn_service_selection"
const VirtualRuleCategory = "vn_country_rules"
const VirtualRulePrefix = "vn_rule_"

func normalizedSlug(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// Keep temporarily unavailable countries/operators, but reject malformed rules
// rather than accidentally turning an invalid selection into unrestricted access.
func normalizeRules(raw types.VirtualServiceRules) (types.VirtualServiceRules, error) {
	invalid := xerr.NewErrCode(xerr.VNInvalidSelection)
	rules := make(types.VirtualServiceRules, len(raw))
	for key, countries := range raw {
		service := normalizedSlug(key)
		if !isSafeUpstreamSlug(service) || countries == nil || rules[service] != nil {
			return nil, invalid
		}
		normalized := make(types.VirtualCountryRules, len(countries))
		for name, operators := range countries {
			country := normalizedSlug(name)
			if !isSafeUpstreamSlug(country) || country == "any" || operators == nil || normalized[country] != nil {
				return nil, invalid
			}
			list := make([]string, 0, len(operators))
			seen := make(map[string]bool, len(operators))
			for _, operator := range operators {
				op := normalizedSlug(operator)
				if !isSafeUpstreamSlug(op) || op == "any" {
					return nil, invalid
				}
				if !seen[op] {
					list = append(list, op)
					seen[op] = true
				}
			}
			normalized[country] = list
		}
		rules[service] = normalized
	}
	return rules, nil
}

func allowsOperator(countries types.VirtualCountryRules, country, operator string) bool {
	if countries == nil {
		return true
	}
	ops, ok := countries[country]
	return ok && (len(ops) == 0 || slices.Contains(ops, operator))
}

// Preserve the selection if an upstream service is temporarily absent.
func NormalizeVirtualSelection(req types.VirtualServiceSelectionRequest) (types.VirtualServiceSelection, error) {
	if req.ShowAll == nil || req.Selected == nil {
		return types.VirtualServiceSelection{}, xerr.NewErrCode(xerr.VNInvalidSelection)
	}
	for key, value := range req.Margins {
		if !isSafeUpstreamSlug(key) || value < 0 || value > 1000 {
			return types.VirtualServiceSelection{}, xerr.NewErrCode(xerr.VNInvalidSelection)
		}
	}
	slugs := make([]string, 0, len(req.Selected))
	seen := make(map[string]bool)
	for _, raw := range req.Selected {
		slug := strings.ToLower(strings.TrimSpace(raw))
		if !isSafeUpstreamSlug(slug) {
			return types.VirtualServiceSelection{}, xerr.NewErrCode(xerr.VNInvalidSelection)
		}
		if !seen[slug] {
			slugs = append(slugs, slug)
			seen[slug] = true
		}
	}
	rules, err := normalizeRules(req.Rules)
	if err != nil {
		return types.VirtualServiceSelection{}, err
	}
	return types.VirtualServiceSelection{Margins: req.Margins, ShowAll: *req.ShowAll, Selected: slugs, Rules: rules}, nil
}

func (l *VirtualNumberLogic) ServiceSelection() (types.VirtualServiceSelection, error) {
	return l.serviceSelection("")
}

// Read service and country policy in one statement so concurrent admin updates
// cannot mix versions. Price and purchase lookups only need one country row.
func (l *VirtualNumberLogic) serviceSelection(service string) (types.VirtualServiceSelection, error) {
	var rows []model.SystemSetting
	db := l.svcCtx.DB.WithContext(l.ctx)
	query := db.Where(map[string]any{"key": VirtualServiceSelectionKey})
	if service == "" {
		query = query.Or("category = ?", VirtualRuleCategory)
	} else {
		query = query.Or(map[string]any{"key": VirtualRulePrefix + service})
	}
	if err := query.Find(&rows).Error; err != nil {
		return types.VirtualServiceSelection{}, xerr.NewErrCode(xerr.DatabaseError)
	}
	policy := types.VirtualServiceSelection{ShowAll: true, Selected: []string{}}
	rules := types.VirtualServiceRules{}
	for _, row := range rows {
		if row.Key == VirtualServiceSelectionKey {
			var req types.VirtualServiceSelectionRequest
			if err := json.Unmarshal([]byte(row.Value), &req); err != nil {
				return types.VirtualServiceSelection{}, xerr.NewErrCode(xerr.VNProviderUnavailable)
			}
			selection, err := NormalizeVirtualSelection(req)
			if err != nil {
				return types.VirtualServiceSelection{}, err
			}
			policy = selection
			continue
		}
		slug, ok := strings.CutPrefix(row.Key, VirtualRulePrefix)
		var countries types.VirtualCountryRules
		if !ok || json.Unmarshal([]byte(row.Value), &countries) != nil {
			return types.VirtualServiceSelection{}, xerr.NewErrCode(xerr.VNProviderUnavailable)
		}
		rules[slug] = countries
	}
	normalized, err := normalizeRules(rules)
	policy.Rules = normalized
	return policy, err
}

func (l *VirtualNumberLogic) visibleCountries(slug string) (types.VirtualCountryRules, error) {
	selection, err := l.serviceSelection(slug)
	if err != nil {
		return nil, err
	}
	countries, restricted := selection.Rules[slug]
	if (!selection.ShowAll && !slices.Contains(selection.Selected, slug)) || (restricted && len(countries) == 0) {
		return nil, xerr.NewErrCodeMsg(xerr.VNInvalidSelection, "این سرویس در حال حاضر برای فروش ارائه نمی‌شود")
	}
	return countries, nil
}
