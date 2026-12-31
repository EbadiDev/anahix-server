package admin

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/logic/notification"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/pkg/secretstore"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SiteAdminLogic handles announcements, customer notifications, and payment
// gateway configuration outside the HTTP handler layer.
type SiteAdminLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSiteAdminLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SiteAdminLogic {
	return &SiteAdminLogic{ctx: ctx, svcCtx: svcCtx}
}

// ---- Announcements ----

func (l *SiteAdminLogic) ListAnnouncements() ([]model.SystemAnnouncement, error) {
	var list []model.SystemAnnouncement
	if err := l.svcCtx.DB.WithContext(l.ctx).Order("created_at desc").Find(&list).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	return list, nil
}

func (l *SiteAdminLogic) CreateAnnouncement(a *model.SystemAnnouncement) error {
	if a.ID == uuid.Nil {
		a.ID = uuid.New()
	}
	if err := l.svcCtx.DB.WithContext(l.ctx).Create(a).Error; err != nil {
		return xerr.NewErrCode(xerr.DatabaseError)
	}
	return nil
}

func (l *SiteAdminLogic) UpdateAnnouncement(idStr string, a *model.SystemAnnouncement) error {
	var existing model.SystemAnnouncement
	if err := l.svcCtx.DB.WithContext(l.ctx).First(&existing, "id = ?", idStr).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return xerr.NewErrMsg("اعلان یافت نشد")
		}
		return xerr.NewErrCode(xerr.DatabaseError)
	}
	a.ID = existing.ID
	a.CreatedAt = existing.CreatedAt
	if err := l.svcCtx.DB.WithContext(l.ctx).Save(a).Error; err != nil {
		return xerr.NewErrCode(xerr.DatabaseError)
	}
	return nil
}

func (l *SiteAdminLogic) DeleteAnnouncement(idStr string) error {
	if err := l.svcCtx.DB.WithContext(l.ctx).Delete(&model.SystemAnnouncement{}, "id = ?", idStr).Error; err != nil {
		return xerr.NewErrCode(xerr.DatabaseError)
	}
	return nil
}

// ---- Customer notifications ----

type AdminNotificationItem struct {
	model.CustomerNotification
	CustomerPhone string `json:"customer_phone"`
	CustomerName  string `json:"customer_name"`
}

func (l *SiteAdminLogic) ListCustomerNotifications() ([]AdminNotificationItem, error) {
	var notifs []model.CustomerNotification
	if err := l.svcCtx.DB.WithContext(l.ctx).
		Order("created_at desc").
		Limit(100).
		Find(&notifs).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	customerIDs := make([]uuid.UUID, 0, len(notifs))
	for _, n := range notifs {
		customerIDs = append(customerIDs, n.CustomerID)
	}
	customerMap := make(map[uuid.UUID]model.Customer)
	if len(customerIDs) > 0 {
		var customers []model.Customer
		if err := l.svcCtx.DB.WithContext(l.ctx).
			Select("id, phone, full_name").
			Where("id IN ?", customerIDs).
			Find(&customers).Error; err == nil {
			for _, c := range customers {
				customerMap[c.ID] = c
			}
		}
	}

	res := make([]AdminNotificationItem, len(notifs))
	for i, n := range notifs {
		c := customerMap[n.CustomerID]
		res[i] = AdminNotificationItem{
			CustomerNotification: n,
			CustomerPhone:        c.Phone,
			CustomerName:         c.FullName,
		}
	}
	return res, nil
}

// SendCustomerNotification sends to all customers when target == "all" or the
// customer ID is empty, otherwise to the specified customer.
func (l *SiteAdminLogic) SendCustomerNotification(target, customerID, title, message, notifType, link string) (*model.CustomerNotification, int, error) {
	if notifType == "" {
		notifType = "system"
	}
	policy, err := notification.NewInboxLogic(l.ctx, l.svcCtx).Policy()
	if err != nil {
		return nil, 0, err
	}
	if !notification.Allows(policy, notifType) {
		return nil, 0, xerr.NewErrCodeMsg(xerr.InvalidParams, "ارسال این نوع پیام غیرفعال است")
	}
	if target == "specific" && strings.TrimSpace(customerID) == "" {
		return nil, 0, xerr.NewErrCodeMsg(xerr.InvalidParams, "شناسه مشتری الزامی است")
	}
	title = strings.TrimSpace(title)
	message = strings.TrimSpace(message)
	if title == "" || message == "" {
		return nil, 0, xerr.NewErrCodeMsg(xerr.InvalidParams, "عنوان و متن پیام الزامی است")
	}

	now := time.Now()
	if target == "all" || strings.TrimSpace(customerID) == "" {
		var customers []model.Customer
		if err := l.svcCtx.DB.WithContext(l.ctx).Select("id").Find(&customers).Error; err != nil {
			return nil, 0, xerr.NewErrCode(xerr.DatabaseError)
		}
		if len(customers) == 0 {
			return nil, 0, nil
		}
		notifs := make([]model.CustomerNotification, 0, len(customers))
		for _, cust := range customers {
			notifs = append(notifs, model.CustomerNotification{
				ID:         uuid.New(),
				CustomerID: cust.ID,
				Title:      title,
				Message:    message,
				Type:       notifType,
				Link:       link,
				IsRead:     false,
				CreatedAt:  now,
			})
		}
		if err := l.svcCtx.DB.WithContext(l.ctx).CreateInBatches(&notifs, 200).Error; err != nil {
			return nil, 0, xerr.NewErrCode(xerr.DatabaseError)
		}
		return nil, len(notifs), nil
	}

	custUUID, err := uuid.Parse(customerID)
	if err != nil {
		return nil, 0, xerr.NewErrMsg("شناسه کاربر نامعتبر است")
	}
	var cust model.Customer
	if err := l.svcCtx.DB.WithContext(l.ctx).Select("id").Where("id = ?", custUUID).First(&cust).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, 0, xerr.NewErrMsg("کاربر یافت نشد")
		}
		return nil, 0, xerr.NewErrCode(xerr.DatabaseError)
	}

	n := model.CustomerNotification{
		ID:         uuid.New(),
		CustomerID: custUUID,
		Title:      title,
		Message:    message,
		Type:       notifType,
		Link:       link,
		IsRead:     false,
		CreatedAt:  now,
	}
	if err := l.svcCtx.DB.WithContext(l.ctx).Create(&n).Error; err != nil {
		return nil, 0, xerr.NewErrCode(xerr.DatabaseError)
	}
	return &n, 0, nil
}

func (l *SiteAdminLogic) DeleteCustomerNotification(idStr string) error {
	if err := l.svcCtx.DB.WithContext(l.ctx).Delete(&model.CustomerNotification{}, "id = ?", idStr).Error; err != nil {
		return xerr.NewErrCode(xerr.DatabaseError)
	}
	return nil
}

// ---- Payment gateways ----

func (l *SiteAdminLogic) ListPaymentGateways() ([]model.Payment, error) {
	var payments []model.Payment
	if err := l.svcCtx.DB.WithContext(l.ctx).Order("sort asc, id asc").Find(&payments).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	for i := range payments {
		payments[i].Config = secretstore.MaskJSON(payments[i].Config)
	}
	return payments, nil
}

type UpdatePaymentGatewayInput struct {
	Name        *string
	NameFA      *string
	Icon        *string
	Description *string
	Config      *string
	Enable      *bool
	DisplayMode *string
	Sort        *int
}

// UpdatePaymentGateway updates a gateway, preserving existing secret fields
// when the client submits masked values and encrypting at rest via model hooks.
func (l *SiteAdminLogic) UpdatePaymentGateway(idStr string, in UpdatePaymentGatewayInput) (*model.Payment, error) {
	var p model.Payment
	if err := l.svcCtx.DB.WithContext(l.ctx).First(&p, "id = ?", idStr).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, xerr.NewErrMsg("درگاه پرداخت یافت نشد")
		}
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	if in.Name != nil {
		p.Name = *in.Name
	}
	if in.NameFA != nil {
		p.NameFA = *in.NameFA
	}
	if in.Icon != nil {
		p.Icon = *in.Icon
	}
	if in.Description != nil {
		p.Description = *in.Description
	}
	if in.Config != nil {
		if strings.TrimSpace(*in.Config) == "" || strings.TrimSpace(*in.Config) == "{}" {
			p.Config = *in.Config
		} else {
			p.Config = secretstore.MergeMaskedJSON(*in.Config, p.Config)
		}
	}
	if in.DisplayMode != nil {
		p.DisplayMode = *in.DisplayMode
		p.Enable = *in.DisplayMode == "active"
	} else if in.Enable != nil {
		p.Enable = *in.Enable
		if *in.Enable {
			p.DisplayMode = "active"
		} else {
			p.DisplayMode = "hidden"
		}
	}
	if in.Sort != nil {
		p.Sort = *in.Sort
	}

	plainConfig := p.Config
	if err := l.svcCtx.DB.WithContext(l.ctx).Save(&p).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	resp := p
	resp.Config = secretstore.MaskJSON(plainConfig)
	return &resp, nil
}

func (l *SiteAdminLogic) CreateGateway(platform, name string) (*model.Payment, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, xerr.NewErrMsg("نام درگاه را وارد کنید")
	}
	p := model.Payment{Platform: model.PaymentPlatform(platform), Name: name, NameFA: name, Config: "{}", DisplayMode: "hidden"}
	switch p.Platform {
	case model.PlatformZarinpal, model.PlatformPayPing, model.PlatformCardToCard, model.PlatformCrypto:
	default:
		return nil, xerr.NewErrMsg("نوع درگاه پشتیبانی نمی‌شود")
	}
	err := l.svcCtx.DB.WithContext(l.ctx).Transaction(func(tx *gorm.DB) error {
		var wallet model.Payment
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("platform = ?", model.PlatformBalance).First(&wallet).Error; err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&model.Payment{}).Where("platform = ?", platform).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return xerr.NewErrMsg("این درگاه قبلاً اضافه شده است")
		}
		return tx.Create(&p).Error
	})
	return &p, err
}
func (l *SiteAdminLogic) RemoveGateway(id string) error {
	return l.svcCtx.DB.WithContext(l.ctx).Transaction(func(tx *gorm.DB) error {
		var p model.Payment
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&p, "id = ?", id).Error; err != nil {
			return xerr.NewErrMsg("درگاه یافت نشد")
		}
		if p.Platform == model.PlatformBalance || p.Id <= 0 {
			return xerr.NewErrMsg("کیف پول اصلی قابل حذف نیست")
		}
		if p.Enable {
			return xerr.NewErrMsg("پیش از حذف درگاه را غیرفعال کنید")
		}
		return tx.Delete(&p).Error
	})
}
