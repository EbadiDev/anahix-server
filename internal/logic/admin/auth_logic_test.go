package admin

import (
	"context"
	"testing"
	"time"

	"github.com/EbadiDev/anahix-server/internal/config"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func setupAuthTest(t *testing.T) (*svc.ServiceContext, *gorm.DB) {
	t.Helper()
	dsn := "file:" + t.Name() + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite memory db: %v", err)
	}
	if err := db.AutoMigrate(
		&model.AdminUser{},
		&model.Customer{},
		&model.BannedIP{},
		&model.LoginAttempt{},
		&model.AdminActionLog{},
	); err != nil {
		t.Fatalf("failed to migrate auth tables: %v", err)
	}

	cfg := &config.Config{
		JWT: config.JWTConfig{
			AccessSecret:      "test-admin-auth-secret",
			AccessExpireHours: 72,
		},
	}
	return &svc.ServiceContext{DB: db, Config: cfg}, db
}

func createTestAdminUser(t *testing.T, db *gorm.DB, username, password string, role model.AdminRole) model.AdminUser {
	t.Helper()
	u := model.AdminUser{
		ID:       uuid.New(),
		Username: username,
		FullName: "Test Admin",
		Role:     role,
		IsActive: true,
	}
	if err := u.SetPassword(password); err != nil {
		t.Fatalf("set password: %v", err)
	}
	if err := db.Create(&u).Error; err != nil {
		t.Fatalf("create admin: %v", err)
	}
	return u
}

func TestAdminLogin_SuccessUsesDBRoleAndClearsAttempts(t *testing.T) {
	svcCtx, db := setupAuthTest(t)
	createTestAdminUser(t, db, "operator1", "CorrectPass#1", model.RoleOperator)
	l := NewAuthLogic(context.Background(), svcCtx)

	resp, failure, err := l.Login(&types.AdminLoginRequest{Username: "operator1", Password: "CorrectPass#1"}, "10.0.0.1", "test-agent")
	if err != nil {
		t.Fatalf("expected login success, got %v", err)
	}
	if failure != nil {
		t.Fatalf("expected no failure data, got %+v", failure)
	}
	if resp.Token == "" || resp.Role != "operator" || resp.Username != "operator1" {
		t.Fatalf("unexpected login response: %+v", resp)
	}

	var u model.AdminUser
	if err := db.Where("username = ?", "operator1").First(&u).Error; err != nil {
		t.Fatalf("reload admin: %v", err)
	}
	if u.LastLoginAt == nil || u.FailedAttempts != 0 {
		t.Fatalf("expected last_login_at set and failed_attempts reset, got %+v", u)
	}
	var attempts int64
	db.Model(&model.LoginAttempt{}).Where("identifier IN ?", []string{"operator1", "10.0.0.1"}).Count(&attempts)
	if attempts != 0 {
		t.Fatalf("expected attempts cleared, found %d", attempts)
	}
}

func TestAdminLogin_NoHardcodedFallbackPassword(t *testing.T) {
	svcCtx, db := setupAuthTest(t)
	createTestAdminUser(t, db, "admin", "SomeOtherPassword#9", model.RoleSuperAdmin)
	l := NewAuthLogic(context.Background(), svcCtx)

	for _, legacy := range []string{"legacy-wrong-pass-1", "legacy-wrong-pass-2"} {
		_, _, err := l.Login(&types.AdminLoginRequest{Username: "admin", Password: legacy}, "10.0.0."+legacy[:2], "test")
		if err == nil {
			t.Fatalf("hardcoded legacy password %q must not authenticate", legacy)
		}
	}

	var u model.AdminUser
	db.Where("username = ?", "admin").First(&u)
	if !u.IsActive {
		t.Fatalf("failed login must not deactivate the admin account")
	}
}

func TestAdminLogin_LocksInDatabaseAfterThresholdAndRecovers(t *testing.T) {
	svcCtx, db := setupAuthTest(t)
	u := createTestAdminUser(t, db, "admin", "CorrectPass#1", model.RoleSuperAdmin)
	l := NewAuthLogic(context.Background(), svcCtx)

	var lastFailure *types.AdminLoginFailureData
	for i := 1; i <= AdminLoginMaxAttempts; i++ {
		resp, failure, err := l.Login(&types.AdminLoginRequest{Username: "admin", Password: "wrong"}, "10.0.0.2", "test")
		if err == nil || resp != nil {
			t.Fatalf("attempt %d should fail", i)
		}
		lastFailure = failure
		if i < AdminLoginMaxAttempts && failure.IsBanned {
			t.Fatalf("attempt %d should not be locked yet", i)
		}
	}
	if lastFailure == nil || !lastFailure.IsBanned || lastFailure.LockedUntil == nil {
		t.Fatalf("expected locked failure data on threshold, got %+v", lastFailure)
	}

	var att model.LoginAttempt
	if err := db.Where("scope = ? AND identifier = ?", loginAttemptScopeAccount, "admin").First(&att).Error; err != nil {
		t.Fatalf("expected persisted login attempt: %v", err)
	}
	if att.LockedUntil == nil || !time.Now().Before(*att.LockedUntil) {
		t.Fatalf("expected future locked_until, got %+v", att.LockedUntil)
	}

	// Account must not be deactivated in DB.
	var reloaded model.AdminUser
	db.First(&reloaded, "id = ?", u.ID)
	if !reloaded.IsActive {
		t.Fatalf("lockout must not mutate is_active")
	}

	// Correct password is rejected while locked.
	if _, _, err := l.Login(&types.AdminLoginRequest{Username: "admin", Password: "CorrectPass#1"}, "10.0.0.2", "test"); err == nil {
		t.Fatalf("login must be rejected while locked")
	}

	// Simulate lock expiry (account and IP rows): login succeeds and clears attempts.
	past := time.Now().Add(-time.Minute)
	db.Model(&model.LoginAttempt{}).
		Where("identifier IN ?", []string{"admin", "10.0.0.2"}).
		Update("locked_until", &past)

	resp, _, err := l.Login(&types.AdminLoginRequest{Username: "admin", Password: "CorrectPass#1"}, "10.0.0.2", "test")
	if err != nil || resp == nil || resp.Token == "" {
		t.Fatalf("expected login to succeed after lock expiry, got resp=%+v err=%v", resp, err)
	}
}

func TestAdminLogin_NonAdminCustomerCannotLoginAndIsNotDeactivated(t *testing.T) {
	svcCtx, db := setupAuthTest(t)
	cust := model.Customer{
		ID:       uuid.New(),
		Phone:    "09120000001",
		Email:    "plain@example.com",
		FullName: "Plain Customer",
		IsActive: true,
	}
	if err := cust.SetPassword("CustomerPass#1"); err != nil {
		t.Fatalf("set password: %v", err)
	}
	if err := db.Create(&cust).Error; err != nil {
		t.Fatalf("create customer: %v", err)
	}
	l := NewAuthLogic(context.Background(), svcCtx)

	for i := 0; i < AdminLoginMaxAttempts+1; i++ {
		_, failure, err := l.Login(&types.AdminLoginRequest{Username: cust.Phone, Password: "wrong"}, "10.0.0.3", "test")
		if err == nil {
			t.Fatalf("non-admin customer must not authenticate")
		}
		if failure != nil && failure.IsSiteUser {
			t.Fatalf("login failure must not reveal account existence")
		}
	}

	var reloaded model.Customer
	if err := db.First(&reloaded, "id = ?", cust.ID).Error; err != nil {
		t.Fatalf("reload customer: %v", err)
	}
	if !reloaded.IsActive {
		t.Fatalf("failed admin login must never deactivate a customer account")
	}
}

func TestAdminLogin_AdminCustomerAuthenticates(t *testing.T) {
	svcCtx, db := setupAuthTest(t)
	cust := model.Customer{
		ID:       uuid.New(),
		Phone:    "09120000002",
		Email:    "admin@example.com",
		FullName: "Admin Customer",
		IsAdmin:  true,
		IsActive: true,
	}
	if err := cust.SetPassword("AdminCustomer#1"); err != nil {
		t.Fatalf("set password: %v", err)
	}
	db.Create(&cust)

	l := NewAuthLogic(context.Background(), svcCtx)
	resp, _, err := l.Login(&types.AdminLoginRequest{Username: "admin@example.com", Password: "AdminCustomer#1"}, "10.0.0.4", "test")
	if err != nil {
		t.Fatalf("expected admin customer login success: %v", err)
	}
	if resp.Role != "super_admin" || resp.Username != "admin@example.com" {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func TestExchangeCustomerToken_RequiresAdminFlag(t *testing.T) {
	svcCtx, db := setupAuthTest(t)
	plain := model.Customer{ID: uuid.New(), Phone: "09120000003", IsActive: true}
	adminCust := model.Customer{ID: uuid.New(), Phone: "09120000004", Email: "adm@example.com", FullName: "Adm", IsAdmin: true, IsActive: true}
	db.Create(&plain)
	db.Create(&adminCust)

	l := NewAuthLogic(context.Background(), svcCtx)
	if _, err := l.ExchangeCustomerToken(plain.ID.String(), "10.0.0.5", "test"); err == nil {
		t.Fatalf("expected forbidden for non-admin customer")
	}
	resp, err := l.ExchangeCustomerToken(adminCust.ID.String(), "10.0.0.5", "test")
	if err != nil || resp == nil || resp.Token == "" || resp.Role != "super_admin" {
		t.Fatalf("expected exchange success, got resp=%+v err=%v", resp, err)
	}
}

func TestCheckIPStatus_ReportsExplicitBanAndTemporaryLock(t *testing.T) {
	svcCtx, db := setupAuthTest(t)
	l := NewAuthLogic(context.Background(), svcCtx)

	db.Create(&model.BannedIP{ID: uuid.New(), IPAddress: "10.0.0.9", Reason: "آزمایش", IsSiteUser: true})
	resp, err := l.CheckIPStatus("10.0.0.9")
	if err != nil || !resp.IsBanned || resp.Reason != "آزمایش" || resp.KickOut {
		t.Fatalf("unexpected banned IP status: %+v err=%v", resp, err)
	}

	// Three failed attempts lock the IP temporarily.
	createTestAdminUser(t, db, "admin2", "CorrectPass#1", model.RoleSuperAdmin)
	for i := 0; i < AdminLoginMaxAttempts; i++ {
		_, _, err := l.Login(&types.AdminLoginRequest{Username: "admin2", Password: "wrong"}, "10.0.0.10", "test")
		if err == nil {
			t.Fatalf("expected failure")
		}
	}
	status, err := l.CheckIPStatus("10.0.0.10")
	if err != nil || !status.IsBanned || status.LockedUntil == nil {
		t.Fatalf("expected temporary IP lock, got %+v err=%v", status, err)
	}
}

func TestAdminLoginErrorCodeIsStructured(t *testing.T) {
	svcCtx, db := setupAuthTest(t)
	createTestAdminUser(t, db, "admin3", "CorrectPass#1", model.RoleSuperAdmin)
	l := NewAuthLogic(context.Background(), svcCtx)

	_, _, err := l.Login(&types.AdminLoginRequest{Username: "admin3", Password: "wrong"}, "10.0.0.11", "test")
	if err == nil {
		t.Fatalf("expected error")
	}
	codeErr, ok := err.(*xerr.CodeError)
	if !ok || codeErr.GetErrCode() != xerr.Unauthorized {
		t.Fatalf("expected Unauthorized CodeError, got %T %v", err, err)
	}
}
