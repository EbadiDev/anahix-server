package model

import (
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type AdminRole string

const (
	RoleSuperAdmin AdminRole = "superadmin"
	RoleOperator   AdminRole = "operator"
	RoleSupport    AdminRole = "support"
)

type AdminUser struct {
	ID             uuid.UUID      `gorm:"type:varchar(36);primaryKey" json:"id"`
	Username       string         `gorm:"size:60;uniqueIndex;not null" json:"username"`
	PasswordHash   string         `gorm:"size:255;not null" json:"-"`
	FullName       string         `gorm:"size:120" json:"full_name"`
	Role           AdminRole      `gorm:"size:30;not null;default:'operator'" json:"role"`
	IsActive       bool           `gorm:"default:true;index" json:"is_active"`
	BlockReason    string         `gorm:"size:255" json:"block_reason,omitempty"`
	FailedAttempts int            `gorm:"default:0" json:"failed_attempts"`
	LastLoginAt    *time.Time     `json:"last_login_at,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
	DeletedAt      gorm.DeletedAt `gorm:"index" json:"-"`
}

func (a *AdminUser) BeforeCreate(tx *gorm.DB) error {
	if a.ID == uuid.Nil {
		a.ID = uuid.New()
	}
	return nil
}

func (a *AdminUser) SetPassword(plain string) error {
	bytes, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	a.PasswordHash = string(bytes)
	return nil
}

func (a *AdminUser) CheckPassword(plain string) bool {
	err := bcrypt.CompareHashAndPassword([]byte(a.PasswordHash), []byte(plain))
	return err == nil
}

type BannedIP struct {
	ID         uuid.UUID      `gorm:"type:varchar(36);primaryKey" json:"id"`
	IPAddress  string         `gorm:"size:64;uniqueIndex;not null" json:"ip_address"`
	Reason     string         `gorm:"size:255;not null" json:"reason"`
	Username   string         `gorm:"size:120" json:"username,omitempty"`
	IsSiteUser bool           `gorm:"default:true" json:"is_site_user"`
	CreatedAt  time.Time      `json:"created_at"`
	DeletedAt  gorm.DeletedAt `gorm:"index" json:"-"`
}

func (b *BannedIP) BeforeCreate(tx *gorm.DB) error {
	if b.ID == uuid.Nil {
		b.ID = uuid.New()
	}
	return nil
}

// LoginAttempt stores persistent failed-login counters and temporary lockouts.
// Scopes are namespaced (e.g. admin_account, admin_ip) so the same table can be
// reused by other login surfaces without key collisions.
type LoginAttempt struct {
	ID             uuid.UUID  `gorm:"type:varchar(36);primaryKey" json:"id"`
	Scope          string     `gorm:"size:40;not null;uniqueIndex:idx_login_attempt_scope_identifier" json:"scope"`
	Identifier     string     `gorm:"size:190;not null;uniqueIndex:idx_login_attempt_scope_identifier" json:"identifier"`
	FailedAttempts int        `gorm:"not null;default:0" json:"failed_attempts"`
	LockedUntil    *time.Time `json:"locked_until,omitempty"`
	LastFailedAt   *time.Time `json:"last_failed_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

func (l *LoginAttempt) BeforeCreate(tx *gorm.DB) error {
	if l.ID == uuid.Nil {
		l.ID = uuid.New()
	}
	return nil
}

func (*LoginAttempt) TableName() string {
	return "login_attempts"
}
