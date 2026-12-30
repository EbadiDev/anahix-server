package model

import (
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type Customer struct {
	ID                   uuid.UUID  `gorm:"type:varchar(36);primaryKey" json:"id"`
	Phone                string     `gorm:"size:30;uniqueIndex;not null" json:"phone"`
	FirstName            string     `gorm:"size:60" json:"first_name,omitempty"`
	LastName             string     `gorm:"size:60" json:"last_name,omitempty"`
	FullName             string     `gorm:"size:120" json:"full_name"`
	Email                string     `gorm:"size:120" json:"email"`
	AvatarURL            string     `gorm:"size:512" json:"avatar_url,omitempty"`
	PasswordHash         string     `gorm:"size:255" json:"-"`
	GoogleID             string     `gorm:"size:120;index" json:"google_id,omitempty"`
	GithubID             string     `gorm:"size:120;index" json:"github_id,omitempty"`
	EmailVerified        bool       `gorm:"default:false;index" json:"email_verified"`
	PhoneVerified        bool       `gorm:"default:false;index" json:"phone_verified"`
	AuthProvider         string     `gorm:"size:40;default:'manual'" json:"auth_provider"`
	BalanceToman         int64      `gorm:"not null;default:0" json:"balance_toman"`
	ReferralCode         string     `gorm:"size:32;uniqueIndex" json:"referral_code"`
	ReferralBalanceToman int64      `gorm:"not null;default:0" json:"referral_balance_toman"`
	IsActive             bool       `gorm:"default:true;index" json:"is_active"`
	IsAdmin              bool       `gorm:"default:false;index" json:"is_admin"`
	Tier                 string     `gorm:"size:40;default:'bronze';index" json:"tier"` // bronze, silver, gold, diamond, etc.
	TotalSpentToman      int64      `gorm:"not null;default:0" json:"total_spent_toman"`
	MonthlySpentToman    int64      `gorm:"not null;default:0" json:"monthly_spent_toman"`
	TierUpdatedAt        *time.Time `json:"tier_updated_at,omitempty"`
	BlockReason          string     `gorm:"size:255" json:"block_reason,omitempty"`
	InternalNotes        string     `gorm:"type:text" json:"internal_notes,omitempty"`
	FailedAttempts       int        `gorm:"default:0" json:"failed_attempts"`
	LastLoginAt          *time.Time `json:"last_login_at,omitempty"`

	// Corporate / Legal Entity fields for official tax invoices
	IsCorporate    bool   `gorm:"default:false" json:"is_corporate"`
	CompanyName    string `gorm:"size:200" json:"company_name,omitempty"`
	NationalID     string `gorm:"size:30" json:"national_id,omitempty"`
	EconomicCode   string `gorm:"size:30" json:"economic_code,omitempty"`
	RegistrationNo string `gorm:"size:30" json:"registration_no,omitempty"`
	PostalCode     string `gorm:"size:20" json:"postal_code,omitempty"`
	CompanyAddress string `gorm:"size:300" json:"company_address,omitempty"`
	CompanyPhone   string `gorm:"size:30" json:"company_phone,omitempty"`

	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}

func (c *Customer) SetPassword(password string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	c.PasswordHash = string(hash)
	return nil
}

func (c *Customer) CheckPassword(password string) bool {
	if c.PasswordHash == "" {
		return false
	}
	err := bcrypt.CompareHashAndPassword([]byte(c.PasswordHash), []byte(password))
	return err == nil
}

func (c *Customer) BeforeCreate(tx *gorm.DB) error {
	if c.ID == uuid.Nil {
		c.ID = uuid.New()
	}
	if c.ReferralCode == "" {
		// Generate clean referral code e.g. ANX-A8F2
		u := uuid.New().String()
		c.ReferralCode = "ANX-" + u[:4]
	}
	return nil
}

type OTPVerification struct {
	// Empty for sign-in. Profile codes belong only to the requesting customer.
	CustomerID string    `gorm:"size:36;not null;default:''" json:"-"`
	ID         uuid.UUID `gorm:"type:varchar(36);primaryKey" json:"id"`
	Phone      string    `gorm:"size:30;index;not null" json:"phone"`
	Code       string    `gorm:"size:10;not null" json:"code"`
	ExpiresAt  time.Time `gorm:"index;not null" json:"expires_at"`
	Attempts   int       `gorm:"default:0" json:"attempts"`
	Used       bool      `gorm:"default:false;index" json:"used"`
	CreatedAt  time.Time `json:"created_at"`
}

func (o *OTPVerification) BeforeCreate(tx *gorm.DB) error {
	if o.ID == uuid.Nil {
		o.ID = uuid.New()
	}
	return nil
}
