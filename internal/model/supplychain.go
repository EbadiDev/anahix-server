package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ProductSourceBinding maps a local product to a supplier product; multiple
// bindings allow primary + fallback routing across supplier sources.
type ProductSourceBinding struct {
	ID             uuid.UUID  `gorm:"type:varchar(36);primaryKey" json:"id"`
	ProductID      uuid.UUID  `gorm:"type:varchar(36);not null;index;uniqueIndex:idx_product_source_binding" json:"product_id"`
	SourceKey      string     `gorm:"size:50;not null;uniqueIndex:idx_product_source_binding" json:"source_key"`
	ExternalID     string     `gorm:"size:190;not null" json:"external_id"`
	Priority       int        `gorm:"default:100" json:"priority"`
	Enabled        bool       `gorm:"default:true" json:"enabled"`
	LastCostUSD    float64    `gorm:"type:decimal(16,4);default:0" json:"last_cost_usd"`
	LastPriceToman int64      `gorm:"default:0" json:"last_price_toman"`
	LastStock      int64      `gorm:"default:0" json:"last_stock"`
	LastCheckedAt  *time.Time `json:"last_checked_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

func (b *ProductSourceBinding) BeforeCreate(tx *gorm.DB) error {
	if b.ID == uuid.Nil {
		b.ID = uuid.New()
	}
	return nil
}

// SupplierOrderAttempt archives every upstream purchase attempt for auditing,
// failover diagnostics, and cost tracking.
type SupplierOrderAttempt struct {
	ID              uuid.UUID  `gorm:"type:varchar(36);primaryKey" json:"id"`
	OrderID         *uuid.UUID `gorm:"type:varchar(36);index" json:"order_id,omitempty"`
	OrderItemID     *uuid.UUID `gorm:"type:varchar(36);index" json:"order_item_id,omitempty"`
	SourceKey       string     `gorm:"size:50;not null;index" json:"source_key"`
	ClientOrderID   string     `gorm:"size:120;index" json:"client_order_id"`
	ExternalOrderID string     `gorm:"size:160;index" json:"external_order_id"`
	Status          string     `gorm:"size:40;index" json:"status"` // success, processing, failed, failed_over
	CostUSD         float64    `gorm:"type:decimal(16,4);default:0" json:"cost_usd"`
	Currency        string     `gorm:"size:10" json:"currency"`
	RequestJSON     string     `gorm:"type:text" json:"request_json,omitempty"`
	ResponseJSON    string     `gorm:"type:text" json:"response_json,omitempty"`
	ErrorMessage    string     `gorm:"type:text" json:"error_message,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

func (a *SupplierOrderAttempt) BeforeCreate(tx *gorm.DB) error {
	if a.ID == uuid.Nil {
		a.ID = uuid.New()
	}
	return nil
}

// SupplierAlert stores operational alerts (low balance, sync errors, out of stock).
type SupplierAlert struct {
	ID         uuid.UUID  `gorm:"type:varchar(36);primaryKey" json:"id"`
	SourceKey  string     `gorm:"size:50;not null;index" json:"source_key"`
	AlertType  string     `gorm:"size:50;not null;index" json:"alert_type"` // low_balance, out_of_stock, sync_error, fulfillment_failed
	Severity   string     `gorm:"size:20;default:'warning'" json:"severity"`
	Message    string     `gorm:"type:text" json:"message"`
	Resolved   bool       `gorm:"default:false;index" json:"resolved"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

func (a *SupplierAlert) BeforeCreate(tx *gorm.DB) error {
	if a.ID == uuid.Nil {
		a.ID = uuid.New()
	}
	return nil
}

// SupplierTopup records manual top-ups made to a supplier balance.
type SupplierTopup struct {
	ID        uuid.UUID `gorm:"type:varchar(36);primaryKey" json:"id"`
	SourceKey string    `gorm:"size:50;not null;index" json:"source_key"`
	Currency  string    `gorm:"size:10;not null" json:"currency"`
	Amount    float64   `gorm:"type:decimal(16,4);not null" json:"amount"`
	Reference string    `gorm:"size:190" json:"reference"`
	Note      string    `gorm:"type:text" json:"note"`
	CreatedBy string    `gorm:"size:120" json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

func (t *SupplierTopup) BeforeCreate(tx *gorm.DB) error {
	if t.ID == uuid.Nil {
		t.ID = uuid.New()
	}
	return nil
}

// FulfillmentJob tracks async batch jobs such as AISUBS autoreg/codex tools.
type FulfillmentJob struct {
	ID           uuid.UUID `gorm:"type:varchar(36);primaryKey" json:"id"`
	SourceKey    string    `gorm:"size:50;not null;index" json:"source_key"`
	ToolType     string    `gorm:"size:50;not null;index" json:"tool_type"` // autoreg, codex, mailbox_otp
	BatchID      string    `gorm:"size:120;index" json:"batch_id"`
	ClientRef    string    `gorm:"size:120;index" json:"client_ref"`
	Status       string    `gorm:"size:40;index" json:"status"` // queued, running, done, failed
	RequestJSON  string    `gorm:"type:text" json:"request_json,omitempty"`
	ResultJSON   string    `gorm:"type:text" json:"result_json,omitempty"`
	CostUSD      float64   `gorm:"type:decimal(16,4);default:0" json:"cost_usd"`
	ErrorMessage string    `gorm:"type:text" json:"error_message,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (j *FulfillmentJob) BeforeCreate(tx *gorm.DB) error {
	if j.ID == uuid.Nil {
		j.ID = uuid.New()
	}
	return nil
}

// Add cost-source metadata helpers to OrderItem via extension fields below
// (stored in the same table; see OrderItem struct additions).
var _ = time.Now
