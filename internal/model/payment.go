package model

import (
	"time"

	"github.com/EbadiDev/anahix-server/pkg/secretstore"
	"gorm.io/gorm"
)

type PaymentPlatform string

const (
	PlatformBalance    PaymentPlatform = "balance"      // Default wallet balance payment
	PlatformZarinpal   PaymentPlatform = "zarinpal"     // ZarinPal Iranian PSP
	PlatformPayPing    PaymentPlatform = "payping"      // PayPing official payment gateway
	PlatformCardToCard PaymentPlatform = "card_to_card" // Manual bank transfer with receipt
	PlatformCrypto     PaymentPlatform = "crypto"       // USDT / TRX / TON
)

type Payment struct {
	Id          int64           `gorm:"primaryKey" json:"id"`
	Name        string          `gorm:"size:100;not null" json:"name"`
	NameFA      string          `gorm:"size:100;not null" json:"name_fa"`
	Platform    PaymentPlatform `gorm:"size:50;not null;index" json:"platform"`
	Icon        string          `gorm:"size:255" json:"icon"`
	Config      string          `gorm:"type:text;not null;default:'{}'" json:"config"` // JSON configuration (merchant_id, card_number, etc.)
	Description string          `gorm:"type:text" json:"description"`
	Enable      bool            `gorm:"not null;default:false;index" json:"enable"`
	DisplayMode string          `gorm:"size:30;not null;default:'active'" json:"display_mode"` // "active", "disabled_visible", "hidden"
	Sort        int             `gorm:"default:0" json:"sort"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
	DeletedAt   gorm.DeletedAt  `gorm:"index" json:"-"`
}

func (*Payment) TableName() string {
	return "payment"
}

// BeforeSave encrypts payment gateway configuration JSON at rest.
func (p *Payment) BeforeSave(tx *gorm.DB) error {
	if p.Config != "" && p.Config != "{}" && !secretstore.IsEncrypted(p.Config) {
		enc, err := secretstore.Encrypt(p.Config)
		if err != nil {
			return err
		}
		p.Config = enc
	}
	return nil
}

// AfterFind decrypts payment gateway configuration for application use.
func (p *Payment) AfterFind(tx *gorm.DB) error {
	if secretstore.IsEncrypted(p.Config) {
		dec, err := secretstore.Decrypt(p.Config)
		if err == nil {
			p.Config = dec
		}
	}
	return nil
}
