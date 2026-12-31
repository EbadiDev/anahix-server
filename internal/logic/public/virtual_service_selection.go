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

// Preserve the selection if an upstream service is temporarily absent.
func NormalizeVirtualSelection(req types.VirtualServiceSelectionRequest) (types.VirtualServiceSelection, error) {
	if req.ShowAll == nil || req.Selected == nil {
		return types.VirtualServiceSelection{}, xerr.NewErrCode(xerr.VNInvalidSelection)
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
	return types.VirtualServiceSelection{ShowAll: *req.ShowAll, Selected: slugs}, nil
}

func (l *VirtualNumberLogic) ServiceSelection() (types.VirtualServiceSelection, error) {
	var setting model.SystemSetting
	query := l.svcCtx.DB.WithContext(l.ctx).Where(map[string]any{"key": VirtualServiceSelectionKey}).Limit(1).Find(&setting)
	if query.Error != nil {
		return types.VirtualServiceSelection{}, query.Error
	}
	if query.RowsAffected == 0 {
		return types.VirtualServiceSelection{ShowAll: true, Selected: []string{}}, nil
	}
	var req types.VirtualServiceSelectionRequest
	if err := json.Unmarshal([]byte(setting.Value), &req); err != nil {
		return types.VirtualServiceSelection{}, xerr.NewErrCode(xerr.VNProviderUnavailable)
	}
	return NormalizeVirtualSelection(req)
}

func (l *VirtualNumberLogic) requireVisibleService(slug string) error {
	selection, err := l.ServiceSelection()
	if err != nil {
		return err
	}
	if !selection.ShowAll && !slices.Contains(selection.Selected, slug) {
		return xerr.NewErrCodeMsg(xerr.VNInvalidSelection, "این سرویس در حال حاضر برای فروش ارائه نمی‌شود")
	}
	return nil
}
