package public

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// SiteLogic contains public storefront queries (categories, announcements,
// stock alerts, favorites) and auth-customer lookups used by thin handlers.
type SiteLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSiteLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SiteLogic {
	return &SiteLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *SiteLogic) ListStoreCategories() ([]model.StoreCategory, error) {
	var categories []model.StoreCategory
	if err := l.svcCtx.DB.WithContext(l.ctx).
		Preload("Children").
		Where("parent_id IS NULL AND is_active = ?", true).
		Order("sort_order asc, created_at asc").
		Find(&categories).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	return categories, nil
}

func (l *SiteLogic) ListAnnouncements() ([]model.SystemAnnouncement, error) {
	var list []model.SystemAnnouncement
	if err := l.svcCtx.DB.WithContext(l.ctx).
		Where("is_active = ? AND (expires_at IS NULL OR expires_at > ?)", true, time.Now()).
		Order("created_at desc").
		Find(&list).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	return list, nil
}

func (l *SiteLogic) CreateStockAlert(productID, mobile, email string) error {
	productID = strings.TrimSpace(productID)
	mobile = strings.TrimSpace(mobile)
	email = strings.TrimSpace(email)
	if productID == "" {
		return xerr.NewErrCodeMsg(xerr.InvalidParams, "شناسه محصول الزامی است")
	}
	if mobile == "" && email == "" {
		return xerr.NewErrCodeMsg(xerr.InvalidParams, "شماره موبایل یا ایمیل الزامی است")
	}
	alert := model.StockAlert{
		ID:        uuid.New(),
		ProductID: productID,
		Mobile:    mobile,
		Email:     email,
		Notified:  false,
	}
	if err := l.svcCtx.DB.WithContext(l.ctx).Create(&alert).Error; err != nil {
		return xerr.NewErrCode(xerr.DatabaseError)
	}
	return nil
}

// ToggleFavorite adds or removes a favorite for the authenticated customer.
func (l *SiteLogic) ToggleFavorite(customerID uuid.UUID, targetType, targetID, title string) (bool, error) {
	if strings.TrimSpace(targetType) == "" || strings.TrimSpace(targetID) == "" {
		return false, xerr.NewErrCodeMsg(xerr.InvalidParams, "اطلاعات هدف نامعتبر است")
	}
	var existing model.UserFavorite
	db := l.svcCtx.DB.WithContext(l.ctx)
	err := db.Where("customer_id = ? AND target_type = ? AND target_id = ?", customerID, targetType, targetID).First(&existing).Error
	if err == nil {
		if delErr := db.Delete(&existing).Error; delErr != nil {
			return false, xerr.NewErrCode(xerr.DatabaseError)
		}
		return false, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, xerr.NewErrCode(xerr.DatabaseError)
	}

	fav := model.UserFavorite{
		ID:         uuid.New(),
		CustomerID: customerID,
		TargetType: targetType,
		TargetID:   targetID,
		Title:      title,
	}
	if err := db.Create(&fav).Error; err != nil {
		return false, xerr.NewErrCode(xerr.DatabaseError)
	}
	return true, nil
}

func (l *SiteLogic) ListFavorites(customerID uuid.UUID) ([]model.UserFavorite, error) {
	var list []model.UserFavorite
	if err := l.svcCtx.DB.WithContext(l.ctx).
		Where("customer_id = ? AND target_type IN ('article', 'guide')", customerID).
		Order("created_at desc").
		Find(&list).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	return list, nil
}

// CustomerPhoneByID resolves the authenticated customer's phone.
func (l *SiteLogic) CustomerPhoneByID(customerID string) (string, error) {
	var cust model.Customer
	if err := l.svcCtx.DB.WithContext(l.ctx).
		Where("id = ? AND is_active = ?", customerID, true).First(&cust).Error; err != nil {
		return "", xerr.NewErrCodeMsg(xerr.Unauthorized, "حساب کاربری یافت نشد")
	}
	return cust.Phone, nil
}
