package notification_test

import (
	"context"
	"github.com/EbadiDev/anahix-server/internal/logic/admin"
	"github.com/EbadiDev/anahix-server/internal/logic/notification"
	"github.com/EbadiDev/anahix-server/internal/logic/public"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"strings"
	"testing"
)

func TestInboxPolicy(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(&model.SystemSetting{}, &model.CustomerNotification{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sc := &svc.ServiceContext{DB: db}
	logic := notification.NewInboxLogic(ctx, sc)
	inbox := public.NewNotificationLogic(ctx, sc)
	a := admin.NewSiteAdminLogic(ctx, sc)
	p, err := logic.Policy()
	if err != nil || !p.Enabled || !p.Automatic {
		t.Fatal(p, err)
	}
	save := func() {
		t.Helper()
		if err := logic.Save(p); err != nil {
			t.Fatal(err)
		}
		if got, err := logic.Policy(); err != nil || got != p {
			t.Fatal(got, err)
		}
	}
	check := func(id string, want int) {
		t.Helper()
		result, err := inbox.ListNotifications(id)
		if err != nil || result.Total != want {
			t.Fatal(result, err)
		}
	}
	id := uuid.NewString()
	p.Automatic = false
	save()
	check(id, 0)
	p.Automatic = true
	p.System = false
	p.Loyalty = false
	save()
	check(id, 1)
	check(id, 1)
	var n model.CustomerNotification
	if err := db.First(&n).Error; err != nil || n.Type != "security" {
		t.Fatal(n, err)
	}
	for _, kind := range []string{"system", "loyalty", "unknown"} {
		if _, _, err := a.SendCustomerNotification("all", "", "title", "body", kind, ""); err == nil || !strings.Contains(err.Error(), "ارسال این نوع پیام غیرفعال است") {
			t.Fatal(kind, err)
		}
	}
	p.Enabled = false
	save()
	check(id, 1)
	check(uuid.NewString(), 0)
	if _, _, err := a.SendCustomerNotification("specific", id, "title", "body", "security", ""); err == nil {
		t.Fatal("global off bypassed")
	}
	if err := db.Delete(&n).Error; err != nil {
		t.Fatal(err)
	}
	p.Enabled = true
	save()
	check(id, 0)
}
