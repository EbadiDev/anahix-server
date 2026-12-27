package admin

import (
	"errors"
	"github.com/EbadiDev/anahix-server/internal/logic/provider/payment"
	"github.com/EbadiDev/anahix-server/internal/model"
)

func (l *SiteAdminLogic) LookupPayPing(kind, code string) (*payment.Report, error) {
	var gateway model.Payment
	if l.svcCtx.DB.WithContext(l.ctx).Where("platform = ?", model.PlatformPayPing).First(&gateway).Error != nil {
		return nil, errors.New("درگاه در دسترس نیست")
	}
	cfg := payment.ParsePayPingConfig(gateway.Config)
	if cfg.Sandbox || (cfg.Endpoint != "" && cfg.Endpoint != payment.DefaultPayPingEndpoint) {
		return nil, errors.New("استعلام فقط برای نشانی رسمی پی‌پینگ فعال است")
	}
	return payment.NewPayPingClient().Lookup(l.ctx, cfg.Token, kind, code)
}
