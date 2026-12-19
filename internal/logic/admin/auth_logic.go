package admin

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/logic/audit"
	"github.com/EbadiDev/anahix-server/internal/middleware"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	AdminLoginMaxAttempts  = 3
	AdminLoginLockDuration = 15 * time.Minute

	loginAttemptScopeAccount = "admin_account"
	loginAttemptScopeIP      = "admin_ip"
)

// AuthLogic implements database-backed admin authentication, login attempt
// tracking/lockout, IP ban checks, and customer-admin token exchange.
type AuthLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAuthLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AuthLogic {
	return &AuthLogic{ctx: ctx, svcCtx: svcCtx}
}

// adminIdentity is the resolved admin principal (either an AdminUser row or a
// Customer row flagged as is_admin).
type adminIdentity struct {
	Kind         string
	ID           uuid.UUID
	Username     string
	FullName     string
	Role         string
	IsActive     bool
	BlockReason  string
	PasswordHash string
}

func (i *adminIdentity) checkPassword(password string) bool {
	if i == nil || i.PasswordHash == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(i.PasswordHash), []byte(password)) == nil
}

func normalizeIdentifier(identifier string) string {
	return strings.ToLower(strings.TrimSpace(identifier))
}

func toPersianDigits(n int) string {
	s := strconv.Itoa(n)
	replacer := strings.NewReplacer(
		"0", "۰", "1", "۱", "2", "۲", "3", "۳", "4", "۴",
		"5", "۵", "6", "۶", "7", "۷", "8", "۸", "9", "۹",
	)
	return replacer.Replace(s)
}

func adminRoleForToken(role model.AdminRole) string {
	switch strings.ToLower(strings.TrimSpace(string(role))) {
	case "", "superadmin", "super_admin":
		return "super_admin"
	case "operator":
		return "operator"
	case "support":
		return "support"
	default:
		return string(role)
	}
}

// CheckIPStatus reports whether the caller IP is explicitly banned or
// temporarily locked out by failed login attempts.
func (l *AuthLogic) CheckIPStatus(clientIP string) (*types.AdminIPStatusResponse, error) {
	var banned model.BannedIP
	err := l.svcCtx.DB.WithContext(l.ctx).Where("ip_address = ?", clientIP).First(&banned).Error
	if err == nil {
		return &types.AdminIPStatusResponse{
			IsBanned:   true,
			Reason:     banned.Reason,
			IsSiteUser: banned.IsSiteUser,
			KickOut:    !banned.IsSiteUser,
			IP:         clientIP,
		}, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	now := time.Now()
	if lockedUntil := l.lockedUntil(loginAttemptScopeIP, normalizeIdentifier(clientIP), now); lockedUntil != nil {
		return &types.AdminIPStatusResponse{
			IsBanned:    true,
			Reason:      "ورود غیرمجاز",
			IsSiteUser:  true,
			KickOut:     false,
			IP:          clientIP,
			LockedUntil: lockedUntil,
		}, nil
	}

	return &types.AdminIPStatusResponse{IsBanned: false, IP: clientIP}, nil
}

// Login authenticates an admin identity against the database.
//
// Security invariants:
//   - No hardcoded or fallback passwords; only bcrypt hashes stored on
//     AdminUser/Customer rows are accepted.
//   - Failed attempts and temporary lockouts are persisted in login_attempts,
//     so they survive restarts and work across multiple instances.
//   - Failed logins never mutate account IsActive flags (prevents lockout DoS).
//   - Unknown identities and wrong passwords return the same generic message
//     (no account-existence oracle).
func (l *AuthLogic) Login(req *types.AdminLoginRequest, clientIP, userAgent string) (*types.AdminLoginResponse, *types.AdminLoginFailureData, error) {
	username := strings.TrimSpace(req.Username)
	if username == "" || req.Password == "" {
		return nil, nil, xerr.NewErrCodeMsg(xerr.InvalidParams, "نام کاربری و کلمه عبور الزامی است")
	}

	now := time.Now()
	accountKey := normalizeIdentifier(username)
	ipKey := normalizeIdentifier(clientIP)

	// 1. Explicit IP ban.
	var bannedIP model.BannedIP
	if err := l.svcCtx.DB.WithContext(l.ctx).Where("ip_address = ?", clientIP).First(&bannedIP).Error; err == nil {
		reason := bannedIP.Reason
		if reason == "" {
			reason = "ورود غیرمجاز"
		}
		return nil, &types.AdminLoginFailureData{
			IsBanned:   true,
			IsSiteUser: bannedIP.IsSiteUser,
			KickOut:    !bannedIP.IsSiteUser,
		}, xerr.NewErrCodeMsg(xerr.Forbidden, fmt.Sprintf("دسترسی این آدرس IP مسدود است. علت: %s", reason))
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	// 2. Temporary lockout (account or IP scope).
	if lockedUntil := l.firstActiveLock(accountKey, ipKey, now); lockedUntil != nil {
		return nil, &types.AdminLoginFailureData{
			IsBanned:    true,
			IsSiteUser:  l.identityExists(username),
			KickOut:     false,
			LockedUntil: lockedUntil,
		}, xerr.NewErrCodeMsg(xerr.Forbidden, lockoutMessage())
	}

	// 3. Resolve admin identity from database.
	identity, found, err := l.resolveAdminIdentity(username)
	if err != nil {
		return nil, nil, err
	}

	if !found {
		// Do not create per-username rows for arbitrary probes; throttle by IP only.
		attempt, recErr := l.recordFailedAttempt(loginAttemptScopeIP, ipKey, now)
		if recErr != nil {
			return nil, nil, xerr.NewErrCode(xerr.DatabaseError)
		}
		audit.LogAdminActionAsync(l.svcCtx.DB, nil, username, "AUTH_LOGIN_FAILED", "auth", "", "تلاش ناموفق برای ورود به پنل مدیریت (شناسه ناشناس)", nil, clientIP, userAgent)
		return nil, l.failureData(nil, attempt, now), l.failedLoginError(nil, attempt, now)
	}

	if !identity.IsActive {
		reason := identity.BlockReason
		if reason == "" {
			reason = "ورود غیرمجاز"
		}
		audit.LogAdminActionAsync(l.svcCtx.DB, &identity.ID, identity.Username, "AUTH_LOGIN_BLOCKED", "auth", identity.ID.String(), fmt.Sprintf("تلاش ورود برای حساب مسدودشده (علت: %s)", reason), nil, clientIP, userAgent)
		return nil, &types.AdminLoginFailureData{
			IsBanned:   true,
			IsSiteUser: true,
			KickOut:    false,
		}, xerr.NewErrCodeMsg(xerr.Forbidden, fmt.Sprintf("حساب کاربری شما غیرفعال و مسدود شده است. علت: %s", reason))
	}

	// 4. Verify password against stored bcrypt hash.
	if !identity.checkPassword(req.Password) {
		accountAttempt, recErr := l.recordFailedAttempt(loginAttemptScopeAccount, accountKey, now)
		if recErr != nil {
			return nil, nil, xerr.NewErrCode(xerr.DatabaseError)
		}
		ipAttempt, recErr := l.recordFailedAttempt(loginAttemptScopeIP, ipKey, now)
		if recErr != nil {
			return nil, nil, xerr.NewErrCode(xerr.DatabaseError)
		}
		audit.LogAdminActionAsync(l.svcCtx.DB, &identity.ID, identity.Username, "AUTH_LOGIN_FAILED", "auth", identity.ID.String(), "تلاش ناموفق برای ورود به پنل مدیریت", nil, clientIP, userAgent)

		effective := mergeAttempts(accountAttempt, ipAttempt)
		return nil, l.failureData(identity, effective, now), l.failedLoginError(identity, effective, now)
	}

	// 5. Success: clear attempts, reset legacy counters, record last login.
	if err := l.clearAttempts(accountKey, ipKey); err != nil {
		return nil, nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	loginUpdates := map[string]interface{}{
		"failed_attempts": 0,
		"last_login_at":   &now,
	}
	if identity.Kind == "admin_user" {
		if err := l.svcCtx.DB.WithContext(l.ctx).Model(&model.AdminUser{}).Where("id = ?", identity.ID).Updates(loginUpdates).Error; err != nil {
			return nil, nil, xerr.NewErrCode(xerr.DatabaseError)
		}
	} else {
		if err := l.svcCtx.DB.WithContext(l.ctx).Model(&model.Customer{}).Where("id = ?", identity.ID).Updates(loginUpdates).Error; err != nil {
			return nil, nil, xerr.NewErrCode(xerr.DatabaseError)
		}
	}

	token, err := middleware.GenerateAdminToken(
		l.svcCtx.Config.JWT.AccessSecret,
		identity.ID.String(),
		identity.Username,
		identity.Role,
		l.svcCtx.Config.JWT.AccessExpireHours,
	)
	if err != nil {
		return nil, nil, xerr.NewErrCode(xerr.ERROR)
	}

	audit.LogAdminActionAsync(l.svcCtx.DB, &identity.ID, identity.Username, "AUTH_LOGIN", "auth", identity.ID.String(), "ورود موفقیت‌آمیز به پنل مدیریت آناهیکس", nil, clientIP, userAgent)

	return &types.AdminLoginResponse{
		Token:    token,
		Username: identity.Username,
		FullName: identity.FullName,
		Role:     identity.Role,
	}, nil, nil
}

// ExchangeCustomerToken upgrades an authenticated, active, is_admin customer token
// into an admin JWT. All checks are performed against the database.
func (l *AuthLogic) ExchangeCustomerToken(customerIDStr, clientIP, userAgent string) (*types.AdminLoginResponse, error) {
	custUUID, err := uuid.Parse(customerIDStr)
	if err != nil {
		return nil, xerr.NewErrCodeMsg(xerr.Unauthorized, "شناسه کاربر نامعتبر است")
	}

	var cust model.Customer
	if err := l.svcCtx.DB.WithContext(l.ctx).Where("id = ? AND is_active = ?", custUUID, true).First(&cust).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, xerr.NewErrCodeMsg(xerr.Unauthorized, "کاربر یافت نشد")
		}
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	if !cust.IsAdmin {
		return nil, xerr.NewErrCodeMsg(xerr.Forbidden, "این حساب کاربری دسترسی مدیریت ندارد")
	}

	username := cust.Email
	if username == "" {
		username = cust.Phone
	}
	fullName := cust.FullName
	if fullName == "" {
		fullName = "مدیر سیستم"
	}
	role := adminRoleForToken(model.RoleSuperAdmin)

	token, err := middleware.GenerateAdminToken(
		l.svcCtx.Config.JWT.AccessSecret,
		cust.ID.String(),
		username,
		role,
		l.svcCtx.Config.JWT.AccessExpireHours,
	)
	if err != nil {
		return nil, xerr.NewErrCode(xerr.ERROR)
	}

	audit.LogAdminActionAsync(l.svcCtx.DB, &cust.ID, username, "AUTH_EXCHANGE", "auth", cust.ID.String(), "ورود خودکار مدیر از طریق حساب کاربری تاییدشده", nil, clientIP, userAgent)

	return &types.AdminLoginResponse{
		Token:    token,
		Username: username,
		FullName: fullName,
		Role:     role,
	}, nil
}

func (l *AuthLogic) resolveAdminIdentity(username string) (*adminIdentity, bool, error) {
	lower := strings.ToLower(strings.TrimSpace(username))

	// AdminUser by username (case-insensitive).
	var adminUser model.AdminUser
	err := l.svcCtx.DB.WithContext(l.ctx).
		Where("LOWER(username) = ?", lower).
		First(&adminUser).Error
	if err == nil {
		return &adminIdentity{
			Kind:         "admin_user",
			ID:           adminUser.ID,
			Username:     adminUser.Username,
			FullName:     adminUser.FullName,
			Role:         adminRoleForToken(adminUser.Role),
			IsActive:     adminUser.IsActive,
			BlockReason:  adminUser.BlockReason,
			PasswordHash: adminUser.PasswordHash,
		}, true, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, xerr.NewErrCode(xerr.DatabaseError)
	}

	// Admin-enabled Customer by phone or email.
	var cust model.Customer
	err = l.svcCtx.DB.WithContext(l.ctx).
		Where("is_admin = ? AND (phone = ? OR LOWER(email) = ?)", true, strings.TrimSpace(username), lower).
		First(&cust).Error
	if err == nil {
		name := cust.FullName
		if name == "" {
			name = "مدیر سیستم"
		}
		uname := cust.Email
		if uname == "" {
			uname = cust.Phone
		}
		return &adminIdentity{
			Kind:         "customer",
			ID:           cust.ID,
			Username:     uname,
			FullName:     name,
			Role:         adminRoleForToken(model.RoleSuperAdmin),
			IsActive:     cust.IsActive,
			BlockReason:  cust.BlockReason,
			PasswordHash: cust.PasswordHash,
		}, true, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, xerr.NewErrCode(xerr.DatabaseError)
	}

	return nil, false, nil
}

func (l *AuthLogic) identityExists(username string) bool {
	_, found, err := l.resolveAdminIdentity(username)
	return err == nil && found
}

func (l *AuthLogic) lockedUntil(scope, identifier string, now time.Time) *time.Time {
	var attempt model.LoginAttempt
	err := l.svcCtx.DB.WithContext(l.ctx).
		Where("scope = ? AND identifier = ?", scope, identifier).
		First(&attempt).Error
	if err != nil || attempt.LockedUntil == nil {
		return nil
	}
	if now.Before(*attempt.LockedUntil) {
		return attempt.LockedUntil
	}
	return nil
}

func (l *AuthLogic) firstActiveLock(accountKey, ipKey string, now time.Time) *time.Time {
	if until := l.lockedUntil(loginAttemptScopeAccount, accountKey, now); until != nil {
		return until
	}
	if until := l.lockedUntil(loginAttemptScopeIP, ipKey, now); until != nil {
		return until
	}
	return nil
}

func lockoutMessage() string {
	return "دسترسی به علت بیش از ۳ بار تلاش ناموفق موقتاً مسدود شده است. علت: ورود غیرمجاز"
}

// recordFailedAttempt atomically increments the failure counter for (scope, identifier)
// and sets LockedUntil once the threshold is reached.
func (l *AuthLogic) recordFailedAttempt(scope, identifier string, now time.Time) (*model.LoginAttempt, error) {
	identifier = strings.TrimSpace(strings.ToLower(identifier))
	var attempt model.LoginAttempt

	err := l.svcCtx.DB.WithContext(l.ctx).Transaction(func(tx *gorm.DB) error {
		row := model.LoginAttempt{
			ID:             uuid.New(),
			Scope:          scope,
			Identifier:     identifier,
			FailedAttempts: 1,
			LastFailedAt:   &now,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "scope"}, {Name: "identifier"}},
			DoUpdates: clause.Assignments(map[string]interface{}{
				"failed_attempts": gorm.Expr("failed_attempts + 1"),
				"last_failed_at":  now,
				"updated_at":      now,
			}),
		}).Create(&row).Error; err != nil {
			return err
		}

		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("scope = ? AND identifier = ?", scope, identifier).
			First(&attempt).Error; err != nil {
			return err
		}

		if attempt.FailedAttempts >= AdminLoginMaxAttempts {
			lockedUntil := now.Add(AdminLoginLockDuration)
			if err := tx.Model(&model.LoginAttempt{}).Where("id = ?", attempt.ID).
				Updates(map[string]interface{}{
					"locked_until":    &lockedUntil,
					"failed_attempts": 0,
					"updated_at":      now,
				}).Error; err != nil {
				return err
			}
			attempt.LockedUntil = &lockedUntil
			attempt.FailedAttempts = 0
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &attempt, nil
}

func (l *AuthLogic) clearAttempts(accountKey, ipKey string) error {
	return l.svcCtx.DB.WithContext(l.ctx).
		Where("(scope = ? AND identifier = ?) OR (scope = ? AND identifier = ?)",
			loginAttemptScopeAccount, strings.ToLower(accountKey),
			loginAttemptScopeIP, strings.ToLower(ipKey)).
		Delete(&model.LoginAttempt{}).Error
}

func mergeAttempts(accountAttempt, ipAttempt *model.LoginAttempt) *model.LoginAttempt {
	if accountAttempt != nil && accountAttempt.LockedUntil != nil {
		return accountAttempt
	}
	if ipAttempt != nil && ipAttempt.LockedUntil != nil {
		return ipAttempt
	}
	// Prefer whichever has the higher active failure count so the remaining
	// attempts message reflects the stricter of the two scopes.
	if accountAttempt != nil && ipAttempt != nil {
		if ipAttempt.FailedAttempts > accountAttempt.FailedAttempts {
			return ipAttempt
		}
		return accountAttempt
	}
	if accountAttempt != nil {
		return accountAttempt
	}
	return ipAttempt
}

func (l *AuthLogic) failureData(identity *adminIdentity, attempt *model.LoginAttempt, now time.Time) *types.AdminLoginFailureData {
	data := &types.AdminLoginFailureData{
		IsBanned:   false,
		IsSiteUser: false, // never leak account existence through login errors
		KickOut:    false,
	}
	if attempt != nil && attempt.LockedUntil != nil && now.Before(*attempt.LockedUntil) {
		data.IsBanned = true
		data.LockedUntil = attempt.LockedUntil
		return data
	}
	used := 0
	if attempt != nil {
		used = attempt.FailedAttempts
	}
	remaining := AdminLoginMaxAttempts - used
	if remaining < 0 {
		remaining = 0
	}
	data.Remaining = remaining
	return data
}

func (l *AuthLogic) failedLoginError(_ *adminIdentity, attempt *model.LoginAttempt, now time.Time) error {
	if attempt != nil && attempt.LockedUntil != nil && now.Before(*attempt.LockedUntil) {
		return xerr.NewErrCodeMsg(xerr.Forbidden, lockoutMessage())
	}
	remaining := AdminLoginMaxAttempts
	if attempt != nil {
		remaining = AdminLoginMaxAttempts - attempt.FailedAttempts
		if remaining < 0 {
			remaining = 0
		}
	}
	return xerr.NewErrCodeMsg(xerr.Unauthorized, fmt.Sprintf("نام کاربری یا رمز عبور اشتباه است (%s تلاش باقی‌مانده تا مسدودسازی حساب)", toPersianDigits(remaining)))
}
