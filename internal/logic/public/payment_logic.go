package public

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
)

type PaymentLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPaymentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PaymentLogic {
	return &PaymentLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PaymentLogic) ListPaymentMethods() ([]types.PaymentMethodItem, error) {
	var payments []model.Payment
	err := l.svcCtx.DB.WithContext(l.ctx).
		Where("display_mode != ? AND (enable = ? OR display_mode = ?)", "hidden", true, "disabled_visible").
		Order("sort asc, id asc").
		Find(&payments).Error
	if err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	result := make([]types.PaymentMethodItem, 0, len(payments))
	for _, p := range payments {
		// Only implemented storefront payment methods are exposed.
		switch p.Platform {
		case model.PlatformBalance:
			// always supported (wallet)
		case model.PlatformPayPing:
			if !payPingConfigured(p.Config) {
				continue
			}
		default:
			// ZarinPal/CardToCard/Crypto are not implemented yet; never show broken methods.
			continue
		}
		mode := p.DisplayMode
		if mode == "" {
			if p.Enable {
				mode = "active"
			} else {
				mode = "hidden"
			}
		}
		result = append(result, types.PaymentMethodItem{
			ID:          p.Id,
			Name:        p.Name,
			NameFA:      p.NameFA,
			Platform:    string(p.Platform),
			Icon:        p.Icon,
			Description: p.Description,
			Enable:      mode == "active",
			DisplayMode: mode,
		})
	}

	return result, nil
}

func payPingConfigured(configJSON string) bool {
	var cfg map[string]interface{}
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return false
	}
	token, _ := cfg["token"].(string)
	return strings.TrimSpace(token) != ""
}

func (l *PaymentLogic) walletAvailable() bool {
	var count int64
	err := l.svcCtx.DB.WithContext(l.ctx).Model(&model.Payment{}).Where("platform = ? AND enable = ? AND display_mode NOT IN ?", model.PlatformBalance, true, []string{"hidden", "disabled_visible"}).Count(&count).Error
	return err == nil && count > 0
}
