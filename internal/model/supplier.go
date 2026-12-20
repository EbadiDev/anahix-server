package model

import (
	"time"

	"github.com/EbadiDev/anahix-server/pkg/secretstore"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// SupplierSource is the database-backed registry of upstream product suppliers.
// API keys are encrypted at rest with the vault.
type SupplierSource struct {
	ID              uuid.UUID      `gorm:"type:varchar(36);primaryKey" json:"id"`
	Key             string         `gorm:"size:50;uniqueIndex;not null" json:"key"`
	Name            string         `gorm:"size:120" json:"name"`
	NameFA          string         `gorm:"size:160" json:"name_fa"`
	Adapter         string         `gorm:"size:50;not null" json:"adapter"`
	BaseURL         string         `gorm:"size:255" json:"base_url"`
	APIKey          string         `gorm:"type:text" json:"-"`
	HasAPIKey       bool           `gorm:"-" json:"has_api_key"`
	ProxyURL        string         `gorm:"size:255" json:"proxy_url,omitempty"`
	Currency        string         `gorm:"size:10;default:'USD'" json:"currency"`
	MarginPercent   float64        `gorm:"type:decimal(6,2);default:25" json:"margin_percent"`
	Priority        int            `gorm:"default:100" json:"priority"`
	Enabled         bool           `gorm:"default:false" json:"enabled"`
	DocsURL         string         `gorm:"size:255" json:"docs_url"`
	HelpText        string         `gorm:"type:text" json:"help_text"`
	KeyPrefix       string         `gorm:"size:120" json:"key_prefix"`
	BalanceUSD      float64        `gorm:"type:decimal(14,4);default:0" json:"balance_usd"`
	BalanceIDR      float64        `gorm:"column:balance_idr;type:decimal(16,2);default:0" json:"balance_idr"`
	RateLimitPerMin int            `gorm:"default:60" json:"rate_limit_per_min"`
	Status          string         `gorm:"size:40" json:"status"`
	LastError       string         `gorm:"type:text" json:"last_error"`
	LastSyncAt      *time.Time     `json:"last_sync_at,omitempty"`
	LastBalanceAt   *time.Time     `json:"last_balance_at,omitempty"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	DeletedAt       gorm.DeletedAt `gorm:"index" json:"-"`
}

func (s *SupplierSource) BeforeCreate(tx *gorm.DB) error {
	if s.ID == uuid.Nil {
		s.ID = uuid.New()
	}
	return nil
}

func (s *SupplierSource) BeforeSave(tx *gorm.DB) error {
	if s.APIKey != "" && !secretstore.IsEncrypted(s.APIKey) {
		enc, err := secretstore.Encrypt(s.APIKey)
		if err != nil {
			return err
		}
		s.APIKey = enc
	}
	return nil
}

func (s *SupplierSource) AfterFind(tx *gorm.DB) error {
	if secretstore.IsEncrypted(s.APIKey) {
		dec, err := secretstore.Decrypt(s.APIKey)
		if err == nil {
			s.APIKey = dec
		}
	}
	s.HasAPIKey = s.APIKey != ""
	return nil
}

// SupplierProduct is the persisted catalog snapshot for a supplier source.
type SupplierProduct struct {
	ID           uuid.UUID `gorm:"type:varchar(36);primaryKey" json:"id"`
	SourceKey    string    `gorm:"size:50;not null;uniqueIndex:idx_supplier_product_identity" json:"source_key"`
	ExternalID   string    `gorm:"size:190;not null;uniqueIndex:idx_supplier_product_identity" json:"external_id"`
	Name         string    `gorm:"size:255" json:"name"`
	Description  string    `gorm:"type:text" json:"description"`
	DeliveryKind string    `gorm:"size:40" json:"delivery_kind"`
	Warranty     string    `gorm:"size:80" json:"warranty"`
	Stock        int64     `json:"stock"`
	ShopStock    int64     `json:"shop_stock"`
	CanBuyIDR    int64     `json:"can_buy_idr"`
	CanBuyUSD    int64     `json:"can_buy_usd"`
	CostCurrency string    `gorm:"size:10" json:"cost_currency"`
	CostAmount   float64   `gorm:"type:decimal(16,4)" json:"cost_amount"`
	CostUSD      float64   `gorm:"type:decimal(16,4)" json:"cost_usd"`
	ShopPriceUSD float64   `gorm:"type:decimal(16,4)" json:"shop_price_usd"`
	ShopPriceIDR float64   `gorm:"type:decimal(16,2)" json:"shop_price_idr"`
	TiersJSON    string    `gorm:"type:text" json:"tiers_json"`
	RawJSON      string    `gorm:"type:text" json:"raw_json,omitempty"`
	IsActive     bool      `gorm:"default:true" json:"is_active"`
	PriceToman   int64     `gorm:"default:0" json:"price_toman"`
	LastSeenAt   time.Time `json:"last_seen_at"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (p *SupplierProduct) BeforeCreate(tx *gorm.DB) error {
	if p.ID == uuid.Nil {
		p.ID = uuid.New()
	}
	return nil
}

// PricingRule defines reusable margin/markup/rounding overrides by scope.
type PricingRule struct {
	ID               uuid.UUID `gorm:"type:varchar(36);primaryKey" json:"id"`
	Name             string    `gorm:"size:120;not null" json:"name"`
	ScopeType        string    `gorm:"size:20;not null;index" json:"scope_type"` // global, source, group, product
	ScopeKey         string    `gorm:"size:190;not null;index" json:"scope_key"`
	MarginPercent    *float64  `json:"margin_percent,omitempty"`
	FixedMarkupToman *int64    `json:"fixed_markup_toman,omitempty"`
	MinPriceToman    *int64    `json:"min_price_toman,omitempty"`
	MaxPriceToman    *int64    `json:"max_price_toman,omitempty"`
	RoundingStep     *int      `json:"rounding_step,omitempty"`
	Priority         int       `gorm:"default:0" json:"priority"`
	Enabled          bool      `gorm:"default:true" json:"enabled"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

func (r *PricingRule) BeforeCreate(tx *gorm.DB) error {
	if r.ID == uuid.Nil {
		r.ID = uuid.New()
	}
	return nil
}
