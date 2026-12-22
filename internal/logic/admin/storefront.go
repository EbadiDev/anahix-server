package admin

import (
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/google/uuid"
	"strings"
	"unicode/utf8"
)

func (l *ProductAdminLogic) validateStorefront(id uuid.UUID, options *model.StorefrontOptions) error {
	if options == nil {
		return nil
	}
	if len(options.RelatedIDs) > 12 || len(options.Suppliers) > 12 {
		return xerr.NewErrMsg("حداکثر ۱۲ محصول مشابه و ۱۲ تأمین‌کننده مجاز است.")
	}
	names := map[string]bool{}
	for i, name := range options.Suppliers {
		name = strings.TrimSpace(name)
		key := strings.ToLower(name)
		if name == "" || utf8.RuneCountInString(name) > 64 || names[key] || strings.ContainsAny(name, "\r\n") {
			return xerr.NewErrMsg("نام تأمین‌کننده باید یکتا و بین ۱ تا ۶۴ نویسه باشد.")
		}
		names[key] = true
		options.Suppliers[i] = name
	}
	if len(options.RelatedIDs) == 0 {
		return nil
	}
	seen := map[uuid.UUID]bool{id: true, uuid.Nil: true}
	for _, other := range options.RelatedIDs {
		if seen[other] {
			return xerr.NewErrMsg("محصول مشابه تکراری یا نامعتبر است.")
		}
		seen[other] = true
	}
	var count int64
	if err := l.svcCtx.DB.WithContext(l.ctx).Model(&model.Product{}).Where("id IN ?", options.RelatedIDs).Count(&count).Error; err != nil {
		return xerr.NewErrCode(xerr.DatabaseError)
	}
	if count != int64(len(options.RelatedIDs)) {
		return xerr.NewErrMsg("یکی از محصولات مشابه پیدا نشد.")
	}
	return nil
}
