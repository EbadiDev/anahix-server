package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/logic/pricing"
	"github.com/EbadiDev/anahix-server/internal/logic/provider/fulfillment"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/exchangerate"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type DeliveryEngineLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewDeliveryEngineLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DeliveryEngineLogic {
	return &DeliveryEngineLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *DeliveryEngineLogic) getInstantDeliveryConfig() (enabled bool, apiKey string, margin float64) {
	cfg, err := fulfillment.LoadProviderConfig(l.svcCtx.DB.WithContext(l.ctx), fulfillment.ProviderInsightX)
	if err != nil {
		return false, "", 25
	}
	return cfg.Enabled, cfg.APIKey, cfg.MarginPercent
}

func (l *DeliveryEngineLogic) GetInstantDeliverySettings() (*types.InstantDeliverySettingsResponse, error) {
	enabled, apiKey, margin := l.getInstantDeliveryConfig()

	hasKey := apiKey != ""
	maskedKey := ""
	if len(apiKey) > 8 {
		maskedKey = apiKey[:4] + "••••••••" + apiKey[len(apiKey)-4:]
	} else if hasKey {
		maskedKey = "••••••••"
	}

	effectiveRate := l.getEffectiveRate()
	balanceUSDT := 0.0
	rateLimit := 60
	statusMsg := "کلید اتصال مخزن تحویل آنی هنوز تنظیم نشده است"

	if hasKey {
		var source model.SupplierSource
		err := l.svcCtx.DB.WithContext(l.ctx).Where(map[string]any{"key": fulfillment.ProviderInsightX}).First(&source).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, xerr.NewErrCode(xerr.DatabaseError)
		}
		statusMsg = "اتصال بررسی نشده است"
		if source.Status == "error" {
			statusMsg = "آخرین اتصال ناموفق بود"
		} else if source.Status == "connected" {
			statusMsg = "آخرین اتصال موفق بود"
		}
		balanceUSDT = source.BalanceUSD
		if source.RateLimitPerMin > 0 {
			rateLimit = source.RateLimitPerMin
		}
	}

	balanceToman := int64(balanceUSDT * float64(effectiveRate))

	return &types.InstantDeliverySettingsResponse{
		Enabled:          enabled,
		APIKeyMasked:     maskedKey,
		HasAPIKey:        hasKey,
		BalanceUSDT:      balanceUSDT,
		BalanceToman:     balanceToman,
		EffectiveUSDRate: effectiveRate,
		MarginPercent:    margin,
		RateLimit:        rateLimit,
		StatusMessage:    statusMsg,
	}, nil
}

func (l *DeliveryEngineLogic) GetInsightXSettings() (*types.InstantDeliverySettingsResponse, error) {
	return l.GetInstantDeliverySettings()
}

func (l *DeliveryEngineLogic) UpdateInstantDeliverySettings(req *types.UpdateInstantDeliverySettingsRequest) error {
	upd := &types.UpdateBotProviderSettingsRequest{
		Key:           fulfillment.ProviderInsightX,
		Enabled:       req.Enabled,
		APIKey:        req.APIKey,
		MarginPercent: req.MarginPercent,
	}
	return l.UpdateBotProviderSettings(upd)
}

func (l *DeliveryEngineLogic) UpdateInsightXSettings(req *types.UpdateInstantDeliverySettingsRequest) error {
	return l.UpdateInstantDeliverySettings(req)
}

func (l *DeliveryEngineLogic) ListProviderCatalog() ([]types.ProviderCatalogItemDTO, error) {
	_, apiKey, margin := l.getInstantDeliveryConfig()
	if apiKey == "" {
		return []types.ProviderCatalogItemDTO{}, nil
	}

	prods, err := l.svcCtx.FulfillmentProvider.GetProducts(apiKey, false)
	if err != nil {
		return []types.ProviderCatalogItemDTO{}, nil
	}

	effectiveRate := l.getEffectiveRate()
	// Fetch existing linked products
	var existingProds []model.Product
	_ = l.svcCtx.DB.WithContext(l.ctx).Where("external_product_id > 0").Find(&existingProds).Error
	linkedMap := make(map[int64][]string)
	for _, ep := range existingProds {
		linkedMap[ep.ExternalProductID] = append(linkedMap[ep.ExternalProductID], ep.TitleFA)
	}

	var dtoList []types.ProviderCatalogItemDTO
	for _, p := range prods {
		cost := p.PriceUSDT
		toman := int64(math.Ceil((cost*float64(effectiveRate)*(1.0+margin/100.0))/500.0) * 500.0)
		if toman < 5000 {
			toman = 5000
		}

		linkedTitles := linkedMap[p.ID]
		dtoList = append(dtoList, types.ProviderCatalogItemDTO{
			ID:             p.ID,
			Name:           p.Name,
			Emoji:          p.Emoji,
			Description:    p.DescriptionText,
			PriceUSDT:      p.PriceUSDT,
			PriceToman:     toman,
			Stock:          p.Stock,
			Available:      p.Available,
			Unlimited:      p.Unlimited,
			IsLinked:       len(linkedTitles) > 0,
			LinkedProducts: linkedTitles,
		})
	}

	return dtoList, nil
}

func (l *DeliveryEngineLogic) ListInsightXProducts() ([]types.ProviderCatalogItemDTO, error) {
	return l.ListProviderCatalog()
}

func (l *DeliveryEngineLogic) ListProductGroups() ([]types.ProductGroupDTO, error) {
	var products []model.Product
	if err := l.svcCtx.DB.WithContext(l.ctx).Order("group_tag asc, created_at asc").Find(&products).Error; err != nil {
		return nil, err
	}

	// Group by group_tag
	groupMap := make(map[string]*types.ProductGroupDTO)
	var groupOrder []string

	for _, p := range products {
		tag := p.GroupTag
		if tag == "" {
			tag = "general"
		}

		grp, exists := groupMap[tag]
		if !exists {
			titleFA := p.GroupTitleFA
			if titleFA == "" {
				switch tag {
				case "gemini":
					titleFA = "گوگل جمینای (Google Gemini)"
				case "chatgpt":
					titleFA = "اوپن‌ای‌آی و چت‌جی‌پی‌تی (ChatGPT)"
				case "dev_tools":
					titleFA = "دستیارهای برنامه‌نویسی و ابزارهای توسعه"
				case "vpn":
					titleFA = "شبکه و ابزارهای حریم خصوصی"
				default:
					titleFA = "سرویس‌های دیجیتال عمومی"
				}
			}

			strat := p.DeliveryStrategy
			if strat == "" || strat == "auto" {
				strat = "manual_operator"
			}

			grp = &types.ProductGroupDTO{
				GroupTag:                tag,
				GroupTitleFA:            titleFA,
				DeliveryStrategy:        strat,
				LinkedProviderProductID: p.ExternalProductID,
				LinkedProviderName:      p.ExternalProductName,
				Products:                []types.ProductGroupItemDTO{},
			}
			groupMap[tag] = grp
			groupOrder = append(groupOrder, tag)
		}

		if grp.LinkedProviderProductID == 0 && p.ExternalProductID > 0 {
			grp.LinkedProviderProductID = p.ExternalProductID
			grp.LinkedProviderName = p.ExternalProductName
		}

		itemDTO := types.ProductGroupItemDTO{
			ID:                  p.ID.String(),
			Title:               p.Title,
			TitleFA:             p.TitleFA,
			Slug:                p.Slug,
			PriceToman:          p.PriceToman,
			DeliveryType:        string(p.DeliveryType),
			DeliveryStrategy:    p.DeliveryStrategy,
			ExternalProvider:    p.ExternalProvider,
			ExternalProductID:   p.ExternalProductID,
			ExternalProductName: p.ExternalProductName,
			IsActive:            p.IsActive,
		}
		grp.Products = append(grp.Products, itemDTO)
		grp.ProductsCount++
	}

	var result []types.ProductGroupDTO
	for _, tag := range groupOrder {
		result = append(result, *groupMap[tag])
	}
	return result, nil
}

func (l *DeliveryEngineLogic) UpdateGroupDeliveryStrategy(req *types.UpdateGroupStrategyRequest) error {
	if req.GroupTag == "" || req.DeliveryStrategy == "" {
		return xerr.NewErrCode(xerr.InvalidParams)
	}

	// Update all products in this group
	return l.svcCtx.DB.WithContext(l.ctx).Model(&model.Product{}).
		Where("group_tag = ?", req.GroupTag).
		Updates(map[string]interface{}{
			"delivery_strategy": req.DeliveryStrategy,
		}).Error
}

func (l *DeliveryEngineLogic) DeleteProductGroup(groupTag string) error {
	groupTag = strings.TrimSpace(groupTag)
	if groupTag == "" || groupTag == "general" {
		return fmt.Errorf("امکان حذف گروه عمومی سیستم وجود ندارد")
	}

	return l.svcCtx.DB.WithContext(l.ctx).Model(&model.Product{}).
		Where("group_tag = ?", groupTag).
		Updates(map[string]interface{}{
			"group_tag":      "general",
			"group_title_fa": "سرویس‌های دیجیتال عمومی",
		}).Error
}

func (l *DeliveryEngineLogic) LinkProductToProvider(req *types.LinkProductProviderRequest) error {
	prodUUID, err := uuid.Parse(req.ProductID)
	if err != nil {
		return xerr.NewErrCode(xerr.InvalidParams)
	}

	var product model.Product
	if err := l.svcCtx.DB.WithContext(l.ctx).Where("id = ?", prodUUID).First(&product).Error; err != nil {
		return xerr.NewErrCode(xerr.ProductNotFound)
	}

	updates := map[string]interface{}{
		"external_provider":   "third_party_api",
		"external_product_id": req.ExternalProductID,
	}

	if req.ExternalProductID > 0 {
		_, apiKey, _ := l.getInstantDeliveryConfig()
		if apiKey != "" {
			if prods, err := l.svcCtx.FulfillmentProvider.GetProducts(apiKey, false); err == nil {
				for _, ip := range prods {
					if ip.ID == req.ExternalProductID {
						updates["external_product_name"] = ip.Name
						updates["base_cost_usd"] = ip.PriceUSDT
						break
					}
				}
			}
		}
	} else {
		updates["external_product_name"] = ""
	}

	if req.DeliveryStrategy != "" {
		updates["delivery_strategy"] = req.DeliveryStrategy
	}

	if err := l.svcCtx.DB.WithContext(l.ctx).Model(&product).Updates(updates).Error; err != nil {
		return err
	}
	if req.ExternalProductID > 0 {
		upsertSupplierBinding(l.svcCtx.DB.WithContext(l.ctx), product.ID, "insightx", strconv.FormatInt(req.ExternalProductID, 10))
	}
	return nil
}

func (l *DeliveryEngineLogic) LinkProductToInsightX(req *types.LinkProductProviderRequest) error {
	return l.LinkProductToProvider(req)
}

func (l *DeliveryEngineLogic) ListBotProviderSettings() ([]types.BotProviderSettingDTO, error) {
	effectiveRate := l.getEffectiveRate()
	if err := fulfillment.EnsureDefaultSources(l.svcCtx.DB.WithContext(l.ctx)); err != nil {
		return nil, err
	}

	var sources []model.SupplierSource
	if err := l.svcCtx.DB.WithContext(l.ctx).Order("priority asc").Order(clause.OrderByColumn{Column: clause.Column{Name: "key"}}).Find(&sources).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	// Use the last completed snapshot while the explorer refreshes live catalogs.
	var totals []struct {
		SourceKey string
		Total     int64
	}
	if err := l.svcCtx.DB.WithContext(l.ctx).Model(&model.SupplierProduct{}).
		Select("source_key, COUNT(*) AS total").Where("is_active = ?", true).
		Group("source_key").Scan(&totals).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	counts := make(map[string]int64, len(totals))
	for _, row := range totals {
		counts[row.SourceKey] = row.Total
	}
	result := make([]types.BotProviderSettingDTO, 0, len(sources))
	for i := range sources {
		src := &sources[i]
		adapter, err := l.svcCtx.FulfillmentManager.GetAdapter(src.Adapter)
		if err != nil || src.Adapter == "" {
			adapter, _ = l.svcCtx.FulfillmentManager.GetAdapter(src.Key)
		}
		baseURL := src.BaseURL
		if baseURL == "" && adapter != nil {
			baseURL = adapter.GetDefaultBaseURL()
		}
		nameFA := src.NameFA
		if nameFA == "" && adapter != nil {
			nameFA = adapter.GetProviderNameFA()
		}
		hasKey := src.APIKey != ""
		maskedKey := ""
		if len(src.APIKey) > 8 {
			maskedKey = src.APIKey[:4] + "••••••••" + src.APIKey[len(src.APIKey)-4:]
		} else if hasKey {
			maskedKey = "••••••••"
		}

		statusMsg := "کلید اتصال تنظیم نشده است"
		isConnected := hasKey && adapter != nil && src.Status == "connected"
		if hasKey {
			switch {
			case adapter == nil:
				statusMsg = "اتصال این تأمین‌کننده پشتیبانی نمی‌شود"
			case isConnected:
				statusMsg = "آخرین اتصال موفق بود"
			case src.Status == "error":
				statusMsg = "آخرین اتصال ناموفق بود. اتصال را دوباره آزمایش کنید."
			default:
				statusMsg = "اتصال بررسی نشده است"
			}
		}
		balanceUSD := src.BalanceUSD
		balanceIDR := src.BalanceIDR

		balanceToman := int64(balanceUSD * float64(effectiveRate))
		var catalogCount *int64
		if n, ok := counts[src.Key]; hasKey && (ok || src.LastSyncAt != nil) {
			catalogCount = &n
		}
		result = append(result, types.BotProviderSettingDTO{
			CatalogCount:  catalogCount,
			ID:            src.ID.String(),
			Key:           src.Key,
			NameFA:        nameFA,
			Enabled:       src.Enabled,
			HasAPIKey:     hasKey,
			APIKeyMasked:  maskedKey,
			BaseURL:       baseURL,
			ProxyURL:      src.ProxyURL,
			MarginPercent: src.MarginPercent,
			Priority:      src.Priority,
			BalanceUSD:    balanceUSD,
			BalanceIDR:    balanceIDR,
			BalanceToman:  balanceToman,
			StatusMessage: statusMsg,
			IsConnected:   isConnected,
			Currency:      src.Currency,
			DocsURL:       src.DocsURL,
			HelpText:      src.HelpText,
			KeyPrefix:     src.KeyPrefix,
			LastSyncAt:    src.LastSyncAt,
		})
	}

	return result, nil
}

func (l *DeliveryEngineLogic) getEffectiveRate() int64 {
	ratePriority := "manual"
	var vnSetting model.SystemSetting
	if err := l.svcCtx.DB.WithContext(l.ctx).Where(map[string]any{"key": []string{"vn_rate_priority", "fivesim_rate_priority"}}).First(&vnSetting).Error; err == nil {
		ratePriority = vnSetting.Value
	}
	var usdRateSetting model.SystemSetting
	usdRate := int64(95000)
	if err := l.svcCtx.DB.WithContext(l.ctx).Where(map[string]any{"key": []string{"vn_usd_rate", "fivesim_usd_rate"}}).First(&usdRateSetting).Error; err == nil {
		if val, err := strconv.ParseInt(usdRateSetting.Value, 10, 64); err == nil {
			usdRate = val
		}
	}
	if strings.EqualFold(strings.TrimSpace(ratePriority), "manual") && usdRate > 0 {
		return usdRate
	}
	rate, _, _ := exchangerate.GetDefaultClient().ResolveRate(ratePriority, usdRate)
	return rate
}

func validateProviderURL(raw, saved, key string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
		return xerr.NewErrMsg("نشانی تأمین‌کننده باید یک نشانی معتبر HTTPS باشد")
	}
	if strings.TrimRight(raw, "/") != strings.TrimRight(saved, "/") && key == "" {
		return xerr.NewErrMsg("برای تغییر نشانی، کلید جدید را وارد کنید")
	}
	return nil
}

func providerKeyInput(value string) string {
	key := strings.TrimSpace(value)
	if strings.Contains(key, "•") || strings.Contains(key, "****") {
		return ""
	}
	return key
}

func (l *DeliveryEngineLogic) UpdateBotProviderSettings(req *types.UpdateBotProviderSettingsRequest) error {
	if strings.TrimSpace(req.Key) == "" {
		return xerr.NewErrCode(xerr.InvalidParams)
	}
	key := strings.ToLower(strings.TrimSpace(req.Key))
	if err := fulfillment.EnsureDefaultSources(l.svcCtx.DB.WithContext(l.ctx)); err != nil {
		return err
	}

	var src model.SupplierSource
	err := l.svcCtx.DB.WithContext(l.ctx).Where(map[string]any{"key": key}).First(&src).Error
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return xerr.NewErrCode(xerr.DatabaseError)
		}
		if _, derr := l.svcCtx.FulfillmentManager.GetAdapter(key); derr != nil {
			return xerr.NewErrMsg("تامین‌کننده یافت نشد")
		}
		def, _ := fulfillment.ProviderDefinition(key)
		src = model.SupplierSource{
			Key: key, Name: def.Name, NameFA: def.NameFA, Adapter: key,
			BaseURL: def.DefaultURL, DocsURL: def.DocsURL, HelpText: def.HelpText,
			KeyPrefix: def.KeyPrefix, Priority: def.Priority, MarginPercent: 25,
			Currency: "USD", RateLimitPerMin: 60,
		}
	}

	if req.Enabled != nil {
		src.Enabled = *req.Enabled
	}
	oldKey, oldURL, oldProxy, oldCurrency := src.APIKey, src.BaseURL, src.ProxyURL, src.Currency
	if key := providerKeyInput(req.APIKey); key != "" {
		src.APIKey = key
	}
	if req.BaseURL != "" {
		src.BaseURL = strings.TrimSpace(req.BaseURL)
	}
	if src.BaseURL != "" || req.BaseURL != "" || src.APIKey != "" {
		if err := validateProviderURL(src.BaseURL, oldURL, providerKeyInput(req.APIKey)); err != nil {
			return err
		}
	}
	if req.ProxyURL != nil {
		src.ProxyURL = strings.TrimSpace(*req.ProxyURL)
	}
	if req.MarginPercent != nil {
		src.MarginPercent = *req.MarginPercent
	}
	if req.Currency != nil {
		cur := strings.ToUpper(strings.TrimSpace(*req.Currency))
		if cur != "" && cur != "USD" && cur != "IDR" {
			return xerr.NewErrCodeMsg(xerr.InvalidParams, "ارز باید USD یا IDR باشد")
		}
		if cur != "" {
			src.Currency = cur
		}
	}
	if req.Priority != nil {
		src.Priority = *req.Priority
	}

	if src.APIKey != oldKey || src.BaseURL != oldURL || src.ProxyURL != oldProxy || src.Currency != oldCurrency {
		src.Status, src.LastError, src.LastBalanceAt = "new", "", nil
		src.BalanceUSD, src.BalanceIDR = 0, 0
	}
	if src.ID == uuid.Nil {
		if err := l.svcCtx.DB.WithContext(l.ctx).Create(&src).Error; err != nil {
			return xerr.NewErrCode(xerr.DatabaseError)
		}
	} else if err := l.svcCtx.DB.WithContext(l.ctx).Save(&src).Error; err != nil {
		return xerr.NewErrCode(xerr.DatabaseError)
	}
	return nil
}

func (l *DeliveryEngineLogic) TestBotProviderConnection(req *types.TestBotProviderConnectionRequest) (*types.TestBotProviderConnectionResponse, error) {
	if strings.TrimSpace(req.Key) == "" {
		return nil, xerr.NewErrCode(xerr.InvalidParams)
	}

	effectiveRate := l.getEffectiveRate()
	adapter, err := l.svcCtx.FulfillmentManager.GetAdapter(req.Key)
	if err != nil {
		return &types.TestBotProviderConnectionResponse{
			Success:     false,
			IsConnected: false,
			Message:     fmt.Sprintf("تامین‌کننده ربات %s یافت نشد", req.Key),
		}, nil
	}

	stored, err := fulfillment.LoadProviderConfig(l.svcCtx.DB.WithContext(l.ctx), req.Key)
	if err != nil {
		return nil, err
	}
	apiKey := providerKeyInput(req.APIKey)
	if apiKey == "" {
		apiKey = stored.APIKey
	}
	if apiKey == "" {
		return &types.TestBotProviderConnectionResponse{
			Success:     false,
			IsConnected: false,
			Message:     "کلید API وارد نشده است. لطفاً ابتدا کلید را وارد نمایید.",
		}, nil
	}

	baseURL := req.BaseURL
	if baseURL == "" {
		baseURL = stored.BaseURL
	}
	if baseURL == "" {
		baseURL = adapter.GetDefaultBaseURL()
	}

	savedURL := stored.BaseURL
	if savedURL == "" {
		savedURL = adapter.GetDefaultBaseURL()
	}
	if err := validateProviderURL(baseURL, savedURL, providerKeyInput(req.APIKey)); err != nil {
		return nil, err
	}
	cfg := fulfillment.ProviderConfig{
		Key:      req.Key,
		APIKey:   apiKey,
		BaseURL:  baseURL,
		Currency: stored.Currency,
	}

	bal, err := l.svcCtx.FulfillmentManager.GetBalance(req.Key, cfg)
	// A trial with unsaved credentials must not overwrite the saved account balance.
	if apiKey == stored.APIKey && (baseURL == stored.BaseURL || (stored.BaseURL == "" && baseURL == adapter.GetDefaultBaseURL())) {
		updates := map[string]any{"status": "error", "last_error": "اتصال به تأمین‌کننده ناموفق بود"}
		if err == nil && bal != nil {
			updates["status"], updates["last_error"] = "connected", ""
			updates["balance_usd"], updates["last_balance_at"] = bal.BalanceUSD, time.Now()
			var raw struct {
				Balance struct {
					IDR *float64 `json:"IDR"`
				} `json:"balance"`
			}
			if data, marshalErr := json.Marshal(bal.Raw); marshalErr == nil && json.Unmarshal(data, &raw) == nil && raw.Balance.IDR != nil {
				updates["balance_idr"] = *raw.Balance.IDR
			}
		}
		if dbErr := l.svcCtx.DB.WithContext(l.ctx).Model(&model.SupplierSource{}).Where(map[string]any{"key": req.Key}).Updates(updates).Error; dbErr != nil {
			return nil, xerr.NewErrCode(xerr.DatabaseError)
		}
	}
	if err != nil || bal == nil {
		return &types.TestBotProviderConnectionResponse{
			Success: false, IsConnected: false, Message: "اتصال ناموفق بود. کلید و نشانی تأمین‌کننده را بررسی کنید.",
		}, nil
	}

	if req.Key == fulfillment.ProviderPixVerify {
		message := "اتصال موفق بود. واحد موجودی اعتبار است."
		if raw, ok := bal.Raw.(map[string]any); ok && raw["api_usable_balance"] != nil {
			message = fmt.Sprintf("اتصال موفق بود. موجودی قابل استفاده: %v اعتبار", raw["api_usable_balance"])
		}
		return &types.TestBotProviderConnectionResponse{Success: true, IsConnected: true, Message: message}, nil
	}
	balanceToman := int64(bal.BalanceUSD * float64(effectiveRate))
	return &types.TestBotProviderConnectionResponse{
		Success:      true,
		IsConnected:  true,
		BalanceUSD:   bal.BalanceUSD,
		BalanceToman: balanceToman,
		Message:      fmt.Sprintf("اتصال موفق و فعال! موجودی زنده: $%.2f USD (%d تومان)", bal.BalanceUSD, balanceToman),
	}, nil
}

func (l *DeliveryEngineLogic) GetBotCatalog(providerKey string, forceRefresh bool) ([]fulfillment.ProviderProductDTO, error) {
	effectiveRate := l.getEffectiveRate()
	cfg, err := fulfillment.LoadProviderConfig(l.svcCtx.DB.WithContext(l.ctx), providerKey)
	if err != nil {
		return nil, err
	}
	if cfg.APIKey == "" {
		return nil, fmt.Errorf("کلید API برای تامین‌کننده %s تنظیم نشده است", providerKey)
	}

	defaults := pricing.Effective{
		MarginPercent: cfg.MarginPercent,
		RoundingStep:  500,
	}
	eff := pricing.Resolve(l.svcCtx.DB.WithContext(l.ctx), providerKey, "", "", defaults)

	items, err := l.svcCtx.FulfillmentManager.GetCatalog(providerKey, cfg, forceRefresh)
	if err != nil {
		if dbErr := l.svcCtx.DB.WithContext(l.ctx).Model(&model.SupplierSource{}).Where(map[string]any{"key": providerKey}).Updates(map[string]any{"status": "error", "last_error": "دریافت کاتالوگ ناموفق بود"}).Error; dbErr != nil {
			return nil, errors.Join(err, dbErr)
		}
		return nil, err
	}

	// Fetch existing products in Anahix to mark which items are already linked
	var products []model.Product
	if err := l.svcCtx.DB.WithContext(l.ctx).Select("id, title_fa, external_provider, external_product_id, external_product_id_str").Find(&products).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	linkedMap := make(map[string][]string)
	for _, prod := range products {
		if prod.ExternalProvider == providerKey || (prod.ExternalProvider == "third_party_api" && providerKey == fulfillment.ProviderInsightX) || (prod.ExternalProvider == "" && providerKey == fulfillment.ProviderInsightX) {
			targetKey := prod.ExternalProductIDStr
			if targetKey == "" && prod.ExternalProductID > 0 {
				targetKey = strconv.FormatInt(prod.ExternalProductID, 10)
			}
			if targetKey != "" {
				linkedMap[targetKey] = append(linkedMap[targetKey], prod.TitleFA)
			}
		}
	}

	// GetCatalog may return the manager's shared cached slice.
	items = append([]fulfillment.ProviderProductDTO{}, items...)
	for i := range items {
		_, priceToman := pricing.Calculate(items[i].PriceUSD, effectiveRate, eff)
		items[i].PriceToman = priceToman
		if titles, linked := linkedMap[items[i].ID]; linked {
			items[i].IsLinked = true
			items[i].LinkedProducts = titles
		}
	}

	if err := l.upsertSupplierProducts(providerKey, items); err != nil {
		return nil, err
	}
	return items, nil
}

func (l *DeliveryEngineLogic) upsertSupplierProducts(sourceKey string, items []fulfillment.ProviderProductDTO) error {
	rows := make([]model.SupplierProduct, 0, len(items))
	indexes := make(map[string]int, len(items))
	for _, it := range items {
		if strings.TrimSpace(it.ID) == "" {
			return xerr.NewErrMsg("شناسه محصول تأمین‌کننده خالی است")
		}
		tiers, err := json.Marshal(it.Tiers)
		if err != nil {
			return fmt.Errorf("marshal supplier tiers: %w", err)
		}
		row := model.SupplierProduct{
			SourceKey: sourceKey, ExternalID: it.ID, Name: it.Name, Description: it.Description,
			DeliveryKind: it.DeliveryKind, Warranty: it.Warranty, Stock: it.Stock, ShopStock: it.ShopStock,
			CanBuyIDR: it.CanBuyIDR, CanBuyUSD: it.CanBuyUSD, CostCurrency: it.Currency,
			CostAmount: it.PriceCredits, CostUSD: it.PriceUSD, PriceToman: it.PriceToman, ShopPriceUSD: it.ShopPriceUSD,
			TiersJSON: string(tiers), IsActive: true,
		}
		// PostgreSQL cannot update one conflict target twice in the same insert.
		if i, ok := indexes[it.ID]; ok {
			rows[i] = row
			continue
		}
		indexes[it.ID] = len(rows)
		rows = append(rows, row)
	}
	return l.svcCtx.DB.WithContext(l.ctx).Transaction(func(tx *gorm.DB) error {
		// Lock the source first to serialize concurrent snapshots for this provider.
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := tx.Model(&model.SupplierSource{}).Where(map[string]any{"key": sourceKey}).Updates(map[string]any{"status": "connected", "last_error": "", "last_sync_at": now}).Error; err != nil {
			return err
		}
		// Reset only this source inside the transaction. MySQL timestamp precision
		// is not a reliable way to identify the rows in this snapshot.
		if err := tx.Model(&model.SupplierProduct{}).Where("source_key = ? AND is_active = ?", sourceKey, true).Update("is_active", false).Error; err != nil {
			return err
		}
		for i := range rows {
			rows[i].LastSeenAt = now
		}
		if len(rows) > 0 {
			conflict := clause.OnConflict{
				Columns:   []clause.Column{{Name: "source_key"}, {Name: "external_id"}},
				UpdateAll: true,
			}
			// Keep each statement below SQLite's legacy 999-parameter limit.
			omit := []string{"ShopPriceIDR", "RawJSON"}
			if sourceKey != fulfillment.ProviderPixVerify {
				omit = append(omit, "CostAmount")
			}
			if err := tx.Omit(omit...).Clauses(conflict).CreateInBatches(&rows, 40).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (l *DeliveryEngineLogic) ListSupplierProducts(sourceKey string) ([]model.SupplierProduct, error) {
	var products []model.SupplierProduct
	q := l.svcCtx.DB.WithContext(l.ctx).Order("name asc")
	if strings.TrimSpace(sourceKey) != "" {
		q = q.Where("source_key = ?", strings.TrimSpace(sourceKey))
	}
	if err := q.Find(&products).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	return products, nil
}

func (l *DeliveryEngineLogic) ImportBotProduct(req *types.ImportBotProductRequest) (*model.Product, error) {
	if req.TitleFA == "" || req.Slug == "" || req.ProviderKey == "" || req.ExternalProductID == "" {
		return nil, xerr.NewErrCode(xerr.InvalidParams)
	}

	switch strings.ToLower(strings.TrimSpace(req.ProviderKey)) {
	case fulfillment.ProviderPixVerify:
		return nil, xerr.NewErrMsg("تا تعیین نرخ تبدیل اعتبار، وارد کردن این محصول امکان‌پذیر نیست")
	case fulfillment.ProviderNexora:
		return nil, xerr.NewErrMsg("وارد کردن این محصول تا تأیید قیمت تأمین‌کننده غیرفعال است")
	}
	req.Slug = strings.TrimSpace(req.Slug)
	req.ProviderKey = strings.ToLower(strings.TrimSpace(req.ProviderKey))
	req.ExternalProductID = strings.TrimSpace(req.ExternalProductID)
	if req.Slug == "" || req.ProviderKey == "" || req.ExternalProductID == "" || len([]rune(req.Slug)) > 120 || len([]rune(req.ExternalProductID)) > 120 || req.PriceToman <= 0 {
		return nil, xerr.NewErrCode(xerr.InvalidParams)
	}

	numericID, _ := strconv.ParseInt(req.ExternalProductID, 10, 64)

	deliveryType := model.DeliveryInstant
	if req.DeliveryStrategy == "manual_operator" {
		deliveryType = model.DeliveryManualTimed
	}

	strategy := req.DeliveryStrategy
	if strategy == "" {
		strategy = "third_party_instant"
	}

	stockDisplayMode := req.StockDisplayMode
	if stockDisplayMode == "" {
		stockDisplayMode = "show_exact"
	}

	// Calculate initial stock mode and count from supplier data
	stockMode := req.StockMode
	manualStock := req.ManualStock
	if stockMode == "" {
		if req.Unlimited {
			stockMode = "always_in_stock"
			manualStock = 999
		} else if req.InStock != nil && !*req.InStock {
			stockMode = "out_of_stock"
			manualStock = 0
		} else if req.Stock > 0 {
			stockMode = "manual"
			manualStock = int(req.Stock)
		} else if req.Stock == 0 && (req.InStock == nil || !*req.InStock) {
			stockMode = "out_of_stock"
			manualStock = 0
		} else {
			stockMode = "auto"
		}
	}
	outOfStockText := req.OutOfStockText
	if outOfStockText == "" || outOfStockText == "در حال تهیه و تامین مجدد" {
		outOfStockText = "ناموجود"
	}

	reqInput := req.RequiredCustomerInput
	if reqInput == "" {
		reqInput = "none"
	}

	payloadType := req.DeliveredPayloadType
	if payloadType == "" {
		payloadType = "license_code"
	}

	snoozeDays := req.PrePurchaseSnoozeDays
	if snoozeDays <= 0 {
		snoozeDays = 7
	}

	prod := model.Product{
		Title:                 req.TitleEN,
		TitleFA:               req.TitleFA,
		Slug:                  req.Slug,
		Description:           req.Description,
		Category:              model.ProductCategory(req.Category),
		DeliveryType:          deliveryType,
		PriceToman:            req.PriceToman,
		BaseCostUSD:           req.BaseCostUSD,
		IsActive:              false, // Default to inactive per user specification so admin can review and enrich media before publishing
		ImageURL:              req.ImageURL,
		IconURL:               req.IconURL,
		GroupTag:              req.GroupTag,
		GroupTitleFA:          req.GroupTitleFA,
		DeliveryStrategy:      strategy,
		ExternalProvider:      req.ProviderKey,
		ExternalProductID:     numericID,
		ExternalProductIDStr:  req.ExternalProductID,
		ExternalProductName:   req.ExternalProductName,
		RequiredCustomerInput: reqInput,
		DeliveredPayloadType:  payloadType,
		PrePurchaseNotice:     req.PrePurchaseNotice,
		PrePurchaseNoticeMode: req.PrePurchaseNoticeMode,
		PrePurchaseSnoozeDays: snoozeDays,
		StockDisplayMode:      stockDisplayMode,
		StockMode:             stockMode,
		ManualStock:           manualStock,
		OutOfStockText:        outOfStockText,
	}

	// Enrich from persisted supplier_products snapshot when available.
	var sp model.SupplierProduct
	if errSP := l.svcCtx.DB.WithContext(l.ctx).Where("source_key = ? AND external_id = ?", req.ProviderKey, req.ExternalProductID).First(&sp).Error; errSP == nil {
		if prod.SupplierDeliveryKind == "" {
			prod.SupplierDeliveryKind = sp.DeliveryKind
		}
		if prod.SupplierWarranty == "" {
			prod.SupplierWarranty = sp.Warranty
		}
		prod.SupplierTiersJSON = sp.TiersJSON
		prod.SupplierStock = sp.Stock
		prod.SupplierShopStock = sp.ShopStock
		now := time.Now()
		prod.SupplierStockSyncedAt = &now
	}

	if err := createSupplierDraft(l.svcCtx.DB.WithContext(l.ctx), &prod); err != nil {
		return nil, err
	}
	return &prod, nil
}

// Import is create-only. A retry must never overwrite a reviewed or published product.
func createSupplierDraft(db *gorm.DB, prod *model.Product) error {
	prod.ID = uuid.New()
	prod.IsActive = false
	err := db.Transaction(func(tx *gorm.DB) error {
		var existing model.Product
		lookup := tx.Unscoped().Select("id", "deleted_at").Where("slug = ?", prod.Slug).Take(&existing).Error
		switch {
		case errors.Is(lookup, gorm.ErrRecordNotFound):
		case lookup != nil:
			return lookup
		case !existing.DeletedAt.Valid:
			return xerr.NewErrCode(xerr.ProductSlugConflict)
		default:
			// A soft-deleted row still occupies the unique slug. Keep its ID and history.
			if err := tx.Unscoped().Model(&model.Product{}).Where("id = ? AND deleted_at IS NOT NULL", existing.ID).UpdateColumn("slug", "archived-"+existing.ID.String()).Error; err != nil {
				return err
			}
		}
		if err := tx.Create(prod).Error; err != nil {
			return err
		}
		// GORM applies default:true to zero booleans. Override before commit.
		if err := tx.Model(prod).UpdateColumn("is_active", false).Error; err != nil {
			return err
		}
		prod.IsActive = false
		sourceKey := prod.ExternalProvider
		if sourceKey == "third_party_api" {
			sourceKey = fulfillment.ProviderInsightX
		}
		return tx.Create(&model.ProductSourceBinding{ProductID: prod.ID, SourceKey: sourceKey, ExternalID: prod.ExternalProductIDStr, Priority: 100, Enabled: true}).Error
	})
	if err == nil {
		return nil
	}
	var coded *xerr.CodeError
	if errors.As(err, &coded) {
		return coded
	}
	// Also handle competing inserts that passed the initial lookup.
	var count int64
	if db.Model(&model.Product{}).Where("slug = ?", prod.Slug).Count(&count).Error == nil && count > 0 {
		return xerr.NewErrCode(xerr.ProductSlugConflict)
	}
	return xerr.NewErrCode(xerr.DatabaseError)
}

// Store Categories logic
func (l *DeliveryEngineLogic) ListStoreCategories() ([]model.StoreCategory, error) {
	var categories []model.StoreCategory
	err := l.svcCtx.DB.WithContext(l.ctx).
		Preload("Children").
		Where("parent_id IS NULL").
		Order("sort_order asc, created_at asc").
		Find(&categories).Error
	return categories, err
}

func (l *DeliveryEngineLogic) CreateStoreCategory(req *types.CreateStoreCategoryRequest) error {
	cat := model.StoreCategory{
		ID:          uuid.New(),
		TitleFA:     req.TitleFA,
		TitleEN:     req.TitleEN,
		Slug:        req.Slug,
		Description: req.Description,
		IconURL:     req.IconURL,
		SortOrder:   req.SortOrder,
		IsActive:    req.IsActive,
	}
	if req.ParentID != nil && *req.ParentID != "" {
		if pid, err := uuid.Parse(*req.ParentID); err == nil {
			cat.ParentID = &pid
		}
	}
	return l.svcCtx.DB.WithContext(l.ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&cat).Error; err != nil {
			return err
		}
		if !req.IsActive {
			return tx.Model(&cat).UpdateColumn("is_active", false).Error
		}
		return nil
	})
}

func (l *DeliveryEngineLogic) UpdateStoreCategory(id string, req *types.UpdateStoreCategoryRequest) error {
	catUUID, err := uuid.Parse(id)
	if err != nil {
		return xerr.NewErrCode(xerr.InvalidParams)
	}

	updates := make(map[string]interface{})
	if req.TitleFA != "" {
		updates["title_fa"] = req.TitleFA
	}
	if req.TitleEN != "" {
		updates["title_en"] = req.TitleEN
	}
	if req.Slug != "" {
		updates["slug"] = req.Slug
	}
	if req.Description != "" {
		updates["description"] = req.Description
	}
	if req.IconURL != "" {
		updates["icon_url"] = req.IconURL
	}
	updates["sort_order"] = req.SortOrder
	if req.IsActive != nil {
		updates["is_active"] = *req.IsActive
	}
	if req.ParentID != nil && *req.ParentID != "" {
		if pid, err := uuid.Parse(*req.ParentID); err == nil {
			updates["parent_id"] = pid
		}
	} else if req.ParentID != nil && *req.ParentID == "" {
		updates["parent_id"] = nil
	}

	return l.svcCtx.DB.WithContext(l.ctx).Model(&model.StoreCategory{}).Where("id = ?", catUUID).Updates(updates).Error
}

func (l *DeliveryEngineLogic) DeleteStoreCategory(id string) error {
	catUUID, err := uuid.Parse(id)
	if err != nil {
		return xerr.NewErrCode(xerr.InvalidParams)
	}
	return l.svcCtx.DB.WithContext(l.ctx).Where("id = ? OR parent_id = ?", catUUID, catUUID).Delete(&model.StoreCategory{}).Error
}

func (l *DeliveryEngineLogic) SyncInventoryWithBots() (*types.SyncInventoryResponse, error) {
	var products []model.Product
	err := l.svcCtx.DB.WithContext(l.ctx).
		Where("(delivery_strategy = ? OR (external_provider != ? AND external_provider != ?)) AND (external_product_id > 0 OR external_product_id_str != ?)",
			"third_party_instant", "", "manual_vault", "").
		Find(&products).Error
	if err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	syncedCount := 0
	providerMap := make(map[string][]model.Product)
	for _, p := range products {
		key := p.ExternalProvider
		if key == "" || key == "third_party_api" {
			key = fulfillment.ProviderInsightX
		}
		providerMap[key] = append(providerMap[key], p)
	}

	for provKey, prods := range providerMap {
		botCfg, cfgErr := fulfillment.LoadProviderConfig(l.svcCtx.DB.WithContext(l.ctx), provKey)
		if cfgErr != nil || botCfg.APIKey == "" {
			continue
		}

		catalogItems, catErr := l.svcCtx.FulfillmentManager.GetCatalog(provKey, botCfg, true)
		if catErr != nil {
			continue
		}

		for _, prod := range prods {
			for _, item := range catalogItems {
				isMatch := (prod.ExternalProductIDStr != "" && item.ID == prod.ExternalProductIDStr) ||
					(prod.ExternalProductID > 0 && item.NumericID == prod.ExternalProductID)
				if isMatch {
					stock := int(item.Stock)
					stockMode := prod.StockMode
					if item.Unlimited {
						stockMode = "always_in_stock"
						stock = 999
					} else if !item.InStock || item.Stock <= 0 {
						stockMode = "out_of_stock"
						stock = 0
					} else {
						if stockMode == "out_of_stock" {
							stockMode = "auto"
						}
					}

					updates := map[string]interface{}{
						"manual_stock":             stock,
						"stock_mode":               stockMode,
						"supplier_stock":           item.Stock,
						"supplier_shop_stock":      item.ShopStock,
						"supplier_delivery_kind":   item.DeliveryKind,
						"supplier_warranty":        item.Warranty,
						"supplier_stock_synced_at": time.Now(),
						"updated_at":               time.Now(),
					}
					if len(item.Tiers) > 0 {
						if tj, merr := json.Marshal(item.Tiers); merr == nil {
							updates["supplier_tiers_json"] = string(tj)
						}
					}
					if item.PriceUSD > 0 {
						updates["base_cost_usd"] = item.PriceUSD
					}
					if item.RequiredInput != "" {
						updates["required_customer_input"] = item.RequiredInput
					}
					if item.DeliveredPayloadType != "" {
						updates["delivered_payload_type"] = item.DeliveredPayloadType
					}

					_ = l.svcCtx.DB.WithContext(l.ctx).Model(&prod).Updates(updates).Error
					syncedCount++
					break
				}
			}
		}
	}

	return &types.SyncInventoryResponse{
		Success:             true,
		SyncedProductsCount: syncedCount,
		Message:             fmt.Sprintf("موجودی %d محصول با ربات‌های بالادستی همگام شد", syncedCount),
	}, nil
}
