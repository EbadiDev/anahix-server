package model

import (
	"time"

	"github.com/EbadiDev/anahix-server/pkg/secretstore"
	"gorm.io/gorm"
)

type SystemSetting struct {
	ID        int64          `gorm:"primaryKey" json:"id"`
	Category  string         `gorm:"size:60;not null;index:idx_cat_key" json:"category"`         // e.g. "sms", "site", "telegram"
	Key       string         `gorm:"size:100;not null;uniqueIndex;index:idx_cat_key" json:"key"` // e.g. "sms_provider", "sms_config"
	Value     string         `gorm:"type:text;not null" json:"value"`                            // JSON or plain string
	Type      string         `gorm:"size:30;not null;default:'string'" json:"type"`              // "string", "json", "bool", "number"
	Desc      string         `gorm:"size:255" json:"desc"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}

func (*SystemSetting) TableName() string {
	return "system"
}

// BeforeSave encrypts secret system settings (API keys, tokens, secrets) at rest.
func (s *SystemSetting) BeforeSave(tx *gorm.DB) error {
	if s.Value != "" && !secretstore.IsEncrypted(s.Value) && secretstore.ShouldEncryptKey(s.Key) {
		enc, err := secretstore.Encrypt(s.Value)
		if err != nil {
			return err
		}
		s.Value = enc
	}
	return nil
}

// AfterFind transparently decrypts secret values for application code.
func (s *SystemSetting) AfterFind(tx *gorm.DB) error {
	if secretstore.IsEncrypted(s.Value) {
		dec, err := secretstore.Decrypt(s.Value)
		if err == nil {
			s.Value = dec
		}
	}
	return nil
}
