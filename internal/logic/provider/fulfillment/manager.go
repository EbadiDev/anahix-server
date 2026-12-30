package fulfillment

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

type Manager struct {
	httpClient *http.Client
	adapters   map[string]FulfillmentAdapter

	mu           sync.RWMutex
	catalogCache map[string]CachedCatalog
}

func NewManager() *Manager {
	m := &Manager{
		httpClient: &http.Client{
			Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		adapters:     make(map[string]FulfillmentAdapter),
		catalogCache: make(map[string]CachedCatalog),
	}

	// Built-in supplier integrations.
	m.RegisterAdapter(&InsightXAdapter{})
	m.RegisterAdapter(&StackVaultAdapter{})
	m.RegisterAdapter(&LootPagluAdapter{})
	m.RegisterAdapter(&JeroAccountsAdapter{})
	m.RegisterAdapter(&SupremeLeaderAdapter{})
	m.RegisterAdapter(&AISUBSAdapter{})
	m.RegisterAdapter(&PixVerifyAdapter{})
	m.RegisterAdapter(&GeminiProSubAdapter{})
	m.RegisterAdapter(&ZentivoAdapter{})
	m.RegisterAdapter(&GeminiAiSubAdapter{})
	m.RegisterAdapter(&LynsocialAdapter{})
	m.RegisterAdapter(&NexoraAdapter{})

	return m
}

func (m *Manager) RegisterAdapter(a FulfillmentAdapter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.adapters[a.GetProviderKey()] = a
}

func (m *Manager) GetAdapter(providerKey string) (FulfillmentAdapter, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if providerKey == "" || providerKey == "third_party_api" {
		providerKey = ProviderInsightX
	}
	adapter, exists := m.adapters[providerKey]
	if !exists {
		return nil, fmt.Errorf("تامین‌کننده ربات با شناسه %s یافت نشد", providerKey)
	}
	return adapter, nil
}

func (m *Manager) ListAdapters() []FulfillmentAdapter {
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := make([]FulfillmentAdapter, 0, len(m.adapters))
	// Return in consistent order
	for _, def := range ProviderDefinitions() {
		k := def.Key
		if a, ok := m.adapters[k]; ok {
			list = append(list, a)
		}
	}
	return list
}

func (m *Manager) GetBalance(providerKey string, cfg ProviderConfig) (*ProviderBalanceDTO, error) {
	adapter, err := m.GetAdapter(providerKey)
	if err != nil {
		return nil, err
	}
	return adapter.GetBalance(m.httpClient, cfg)
}

func (m *Manager) GetCatalog(providerKey string, cfg ProviderConfig, forceRefresh bool) ([]ProviderProductDTO, error) {
	adapter, err := m.GetAdapter(providerKey)
	if err != nil {
		return nil, err
	}

	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	cacheKey := fmt.Sprintf("%s:%s:%s:%x", providerKey, cfg.BaseURL, cfg.Currency, sha256.Sum256([]byte(cfg.APIKey)))
	if !forceRefresh {
		m.mu.RLock()
		cached, exists := m.catalogCache[cacheKey]
		if exists && time.Since(cached.UpdatedAt) < 3*time.Minute {
			items := slices.Clone(cached.Items)
			m.mu.RUnlock()
			return items, nil
		}
		m.mu.RUnlock()
	}

	items, err := adapter.GetCatalog(m.httpClient, cfg)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	m.catalogCache[cacheKey] = CachedCatalog{
		Items:     slices.Clone(items),
		UpdatedAt: time.Now(),
	}
	m.mu.Unlock()

	return items, nil
}

func (m *Manager) CreateOrder(providerKey string, cfg ProviderConfig, req ProviderOrderRequest) (*ProviderOrderResultDTO, error) {
	adapter, err := m.GetAdapter(providerKey)
	if err != nil {
		return nil, err
	}
	return adapter.CreateOrder(m.httpClient, cfg, req)
}

// Backward-compatibility methods for legacy Client interface
func (m *Manager) GetHealth() (*HealthResponse, error) {
	return &HealthResponse{
		OK:      true,
		Service: "fulfillment-manager",
		Version: "3.0.0",
	}, nil
}

func (m *Manager) GetLegacyBalance(apiKey string) (*BalanceResponse, error) {
	cfg := ProviderConfig{
		Key:    ProviderInsightX,
		APIKey: apiKey,
	}
	dto, err := m.GetBalance(ProviderInsightX, cfg)
	if err != nil {
		return nil, err
	}
	return &BalanceResponse{
		BalanceUSDT:     dto.BalanceUSD,
		Status:          dto.Status,
		RateLimitPerMin: dto.RateLimitPerMin,
	}, nil
}
