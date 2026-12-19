package fulfillment

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type supplierCandidate struct {
	SourceKey  string
	ExternalID string
	NumericID  int64
	Priority   int
	CostUSD    float64
	Stock      int64
	Cfg        ProviderConfig
}

func buildCandidateFromProduct(product model.Product) (string, string, int64, bool) {
	sourceKey := strings.TrimSpace(product.ExternalProvider)
	externalID := strings.TrimSpace(product.ExternalProductIDStr)
	numericID := product.ExternalProductID
	if sourceKey == "" || sourceKey == "third_party_api" {
		sourceKey = ProviderInsightX
	}
	if sourceKey == "manual_vault" || sourceKey == "manual_operator" {
		return "", "", 0, false
	}
	if externalID == "" && numericID > 0 {
		externalID = strconv.FormatInt(numericID, 10)
	}
	if externalID == "" && numericID == 0 {
		return "", "", 0, false
	}
	return sourceKey, externalID, numericID, true
}

func (m *Manager) ListSupplierCandidates(db *gorm.DB, product model.Product, overrideSource, overrideExternalID string, overrideNumeric int64) []supplierCandidate {
	raw := make([]supplierCandidate, 0, 4)
	seen := map[string]bool{}

	addCandidate := func(sourceKey, externalID string, numericID int64, priority int, cost float64, stock int64) {
		sourceKey = strings.ToLower(strings.TrimSpace(sourceKey))
		if sourceKey == "" || sourceKey == "third_party_api" {
			sourceKey = ProviderInsightX
		}
		if sourceKey == "manual_vault" || sourceKey == "manual_operator" {
			return
		}
		if externalID == "" && numericID > 0 {
			externalID = strconv.FormatInt(numericID, 10)
		}
		if externalID == "" {
			return
		}
		key := sourceKey + "|" + externalID
		if seen[key] {
			return
		}
		seen[key] = true
		cfg, _ := LoadProviderConfig(db, sourceKey)
		if strings.TrimSpace(cfg.APIKey) == "" {
			return
		}
		if cfg.Key == "" {
			cfg.Key = sourceKey
		}
		raw = append(raw, supplierCandidate{
			SourceKey:  sourceKey,
			ExternalID: externalID,
			NumericID:  numericID,
			Priority:   priority,
			CostUSD:    cost,
			Stock:      stock,
			Cfg:        cfg,
		})
	}

	// Plan-level explicit override always goes first.
	if strings.TrimSpace(overrideExternalID) != "" || overrideNumeric > 0 {
		addCandidate(overrideSource, overrideExternalID, overrideNumeric, -1000, 0, 0)
	}

	if db != nil && db.Migrator().HasTable(&model.ProductSourceBinding{}) {
		var bindings []model.ProductSourceBinding
		_ = db.Where("product_id = ? AND enabled = ?", product.ID, true).
			Order("priority asc, last_cost_usd asc").
			Find(&bindings).Error
		for _, b := range bindings {
			addCandidate(b.SourceKey, b.ExternalID, 0, b.Priority, b.LastCostUSD, b.LastStock)
		}
	}

	// Always keep the product's configured external provider as fallback.
	if src, ext, num, ok := buildCandidateFromProduct(product); ok {
		addCandidate(src, ext, num, 500, product.BaseCostUSD, product.SupplierStock)
	}

	// Prefer in-stock candidates, then lower cost, then source priority.
	sort.SliceStable(raw, func(i, j int) bool {
		iStock := raw[i].Stock > 0
		jStock := raw[j].Stock > 0
		if iStock != jStock {
			return iStock
		}
		if raw[i].CostUSD > 0 && raw[j].CostUSD > 0 && raw[i].CostUSD != raw[j].CostUSD {
			return raw[i].CostUSD < raw[j].CostUSD
		}
		return raw[i].Priority < raw[j].Priority
	})
	return raw
}

func (m *Manager) HasSupplierCandidates(db *gorm.DB, product model.Product) bool {
	if db != nil && db.Migrator().HasTable(&model.ProductSourceBinding{}) {
		var count int64
		_ = db.Model(&model.ProductSourceBinding{}).
			Where("product_id = ? AND enabled = ?", product.ID, true).
			Count(&count).Error
		if count > 0 {
			return true
		}
	}
	_, _, _, ok := buildCandidateFromProduct(product)
	return ok
}

func archiveSupplierAttempt(db *gorm.DB, req ProviderOrderRequest, sourceKey string, res *ProviderOrderResultDTO, err error, status string) {
	if db == nil || !db.Migrator().HasTable(&model.SupplierOrderAttempt{}) {
		return
	}
	attempt := model.SupplierOrderAttempt{
		SourceKey:     sourceKey,
		ClientOrderID: req.IdempotencyKey,
		Status:        status,
	}
	if req.OrderID != "" {
		if id, parseErr := uuid.Parse(req.OrderID); parseErr == nil {
			attempt.OrderID = &id
		}
	}
	if req.OrderItemID != "" {
		if id, parseErr := uuid.Parse(req.OrderItemID); parseErr == nil {
			attempt.OrderItemID = &id
		}
	}
	safeReq := map[string]interface{}{
		"product_id":      req.ProductID,
		"numeric_id":      req.NumericID,
		"quantity":        req.Quantity,
		"idempotency_key": req.IdempotencyKey,
	}
	reqBytes, _ := json.Marshal(safeReq)
	attempt.RequestJSON = string(reqBytes)
	if res != nil {
		attempt.ExternalOrderID = res.OrderID
		attempt.CostUSD = res.TotalCostUSD
		if attempt.CostUSD == 0 {
			attempt.CostUSD = res.UnitCostUSD * float64(maxInt(req.Quantity, 1))
		}
		safeRes := map[string]interface{}{
			"success":  res.Success,
			"order_id": res.OrderID,
			"error":    res.Error,
			"cost_usd": res.TotalCostUSD,
		}
		resBytes, _ := json.Marshal(safeRes)
		attempt.ResponseJSON = string(resBytes)
	}
	if err != nil {
		attempt.ErrorMessage = err.Error()
	} else if res != nil && res.Error != "" {
		attempt.ErrorMessage = res.Error
	}
	_ = db.Create(&attempt).Error
}

func maxInt(v, fallback int) int {
	if v > fallback {
		return v
	}
	return fallback
}

// FulfillWithRouting tries candidate supplier sources in order (in-stock /
// cheapest / priority) and automatically fails over on supplier errors. Every
// attempt is archived in supplier_order_attempts (without sensitive payloads).
func (m *Manager) FulfillWithRouting(db *gorm.DB, product model.Product, overrideSource, overrideExternalID string, overrideNumeric int64, req ProviderOrderRequest) (*ProviderOrderResultDTO, string, error) {
	candidates := m.ListSupplierCandidates(db, product, overrideSource, overrideExternalID, overrideNumeric)
	if len(candidates) == 0 {
		return nil, "", errors.New("هیچ تامین‌کننده پیکربندی‌شده‌ای برای این محصول یافت نشد")
	}
	var lastErr error
	for _, cand := range candidates {
		reqCopy := req
		reqCopy.ProductID = cand.ExternalID
		reqCopy.NumericID = cand.NumericID
		res, err := m.CreateOrder(cand.SourceKey, cand.Cfg, reqCopy)
		status := "failed"
		if err == nil && res != nil && res.Success {
			if res.DeliveredPayload == "" && res.OrderID != "" {
				status = "processing"
			} else {
				status = "success"
			}
		}
		if res == nil {
			res = &ProviderOrderResultDTO{ProviderKey: cand.SourceKey, Success: false}
		}
		if err == nil && res.Success {
			res.ProviderKey = cand.SourceKey
		}
		archiveSupplierAttempt(db, reqCopy, cand.SourceKey, res, err, status)
		if err == nil && res != nil && res.Success {
			return res, cand.SourceKey, nil
		}
		if err != nil {
			lastErr = err
		} else if res != nil && res.Error != "" {
			lastErr = errors.New(res.Error)
		} else {
			lastErr = errors.New("تامین‌کننده پاسخ ناموفق داد")
		}
	}
	if lastErr == nil {
		lastErr = errors.New("همه تامین‌کنندگان ناموفق بودند")
	}
	return nil, "", lastErr
}

// GetOrderStatus delegates async status polling to adapters that implement it.
func (m *Manager) PollOrderStatus(providerKey string, cfg ProviderConfig, externalOrderID string) (*ProviderOrderResultDTO, error) {
	adapter, err := m.GetAdapter(providerKey)
	if err != nil {
		return nil, err
	}
	statusAdapter, ok := adapter.(interface {
		GetOrderStatus(client *http.Client, cfg ProviderConfig, externalOrderID string) (*ProviderOrderResultDTO, error)
	})
	if !ok {
		return nil, errors.New("این تامین‌کننده از استعلام وضعیت پشتیبانی نمی‌کند")
	}
	return statusAdapter.GetOrderStatus(m.httpClient, cfg, externalOrderID)
}

var _ = time.Now
