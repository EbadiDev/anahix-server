package notification

import (
	"context"
	"encoding/json"

	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"gorm.io/gorm/clause"
)

const inboxKey = "customer_inbox_policy"

type InboxLogic struct {
	ctx context.Context
	svc *svc.ServiceContext
}

func NewInboxLogic(ctx context.Context, svcCtx *svc.ServiceContext) *InboxLogic {
	return &InboxLogic{ctx: ctx, svc: svcCtx}
}

func (l *InboxLogic) Policy() (types.InboxPolicy, error) {
	var setting model.SystemSetting
	q := l.svc.DB.WithContext(l.ctx).Where(map[string]any{"key": inboxKey}).Limit(1).Find(&setting)
	var p types.InboxPolicy
	if q.Error != nil {
		return p, xerr.NewErrCode(xerr.DatabaseError)
	}
	if q.RowsAffected == 0 {
		return types.InboxPolicy{Enabled: true, Automatic: true, System: true, Security: true, Loyalty: true, Order: true}, nil
	}
	if err := json.Unmarshal([]byte(setting.Value), &p); err != nil {
		return types.InboxPolicy{}, xerr.NewErrCode(xerr.DatabaseError)
	}
	return p, nil
}

func (l *InboxLogic) Save(p types.InboxPolicy) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	setting := model.SystemSetting{Key: inboxKey, Category: "notifications", Value: string(raw), Type: "json"}
	err = l.svc.DB.WithContext(l.ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at", "deleted_at"})}).Create(&setting).Error
	if err != nil {
		return xerr.NewErrCode(xerr.DatabaseError)
	}
	return nil
}

func Allows(p types.InboxPolicy, kind string) bool {
	if !p.Enabled {
		return false
	}
	switch kind {
	case "system":
		return p.System
	case "security":
		return p.Security
	case "loyalty":
		return p.Loyalty
	case "order":
		return p.Order
	}
	return false
}
