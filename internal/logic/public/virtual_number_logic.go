package public

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/logic/audit"
	"github.com/EbadiDev/anahix-server/internal/logic/provider/sms"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/exchangerate"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type VirtualNumberLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	client *sms.Client
}

func NewVirtualNumberLogic(ctx context.Context, svcCtx *svc.ServiceContext) *VirtualNumberLogic {
	client := svcCtx.SMSProvider
	if client == nil {
		client = sms.NewClient()
	}
	return &VirtualNumberLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		client: client,
	}
}

func (l *VirtualNumberLogic) getSettings() (enabled bool, apiKey string, margin float64, usdRate int64, rubRate int64, defaultOp string) {
	var settings []model.SystemSetting
	l.svcCtx.DB.WithContext(l.ctx).Where("category IN (?, ?)", "virtual_numbers", "fivesim").Find(&settings)

	enabled = true
	margin = 25.0
	manualUSDRate := int64(95000)
	rubRate = 1050
	defaultOp = "any"
	ratePriority := "manual"

	for _, s := range settings {
		switch s.Key {
		case "vn_enabled", "fivesim_enabled":
			enabled = (s.Value == "true")
		case "vn_api_key", "fivesim_api_key":
			if apiKey == "" {
				apiKey = strings.TrimSpace(s.Value)
			}
		case "vn_margin_percent", "fivesim_margin_percent":
			if m, err := strconv.ParseFloat(s.Value, 64); err == nil && m > 0 {
				margin = m
			}
		case "vn_usd_rate", "fivesim_usd_rate":
			if u, err := strconv.ParseInt(s.Value, 10, 64); err == nil && u > 0 {
				manualUSDRate = u
			}
		case "vn_rub_rate", "fivesim_rub_rate":
			if r, err := strconv.ParseInt(s.Value, 10, 64); err == nil && r > 0 {
				rubRate = r
			}
		case "vn_default_operator", "fivesim_default_operator":
			if s.Value != "" {
				defaultOp = s.Value
			}
		case "vn_rate_priority", "fivesim_rate_priority":
			if s.Value != "" {
				ratePriority = s.Value
			}
		}
	}

	// Resolve dynamic rate based on priority (Option 1: Manual, Option 2: SwapWallet Live USDT)
	effectiveRate, _, _ := exchangerate.GetDefaultClient().ResolveRate(ratePriority, manualUSDRate)
	usdRate = effectiveRate

	return
}

var popularServiceSlugs = []string{
	"telegram", "openai", "whatsapp", "google", "claude", "discord",
	"instagram", "twitter", "apple", "microsoft", "steam", "tiktok",
	"netflix", "spotify", "binance", "uber", "paypal", "amazon",
	"facebook", "snapchat", "vk",
}

var ServiceMeta = map[string]struct {
	Name   string
	NameFA string
	Icon   string
}{
	"telegram":  {"Telegram", "تلگرام", "telegram"},
	"openai":    {"ChatGPT & OpenAI", "اوپن‌ای‌آی و چت‌جی‌پی‌تی", "openai"},
	"whatsapp":  {"WhatsApp", "واتساپ", "whatsapp"},
	"google":    {"Google / Gmail", "گوگل و جیمیل", "google"},
	"claude":    {"Claude AI", "کلود آنتروپیک", "claude"},
	"discord":   {"Discord", "دیسکورد", "discord"},
	"instagram": {"Instagram", "اینستاگرام", "instagram"},
	"twitter":   {"X (Twitter)", "توییتر و اکس", "twitter"},
	"apple":     {"Apple ID", "اپل آیدی", "apple"},
	"microsoft": {"Microsoft", "مایکروسافت", "microsoft"},
	"steam":     {"Steam", "استیم", "steam"},
	"tiktok":    {"TikTok", "تیک‌تاک", "tiktok"},
	"netflix":   {"Netflix", "نتفلیکس", "netflix"},
	"spotify":   {"Spotify", "اسپاتیفای", "spotify"},
	"binance":   {"Binance", "بایننس", "binance"},
	"uber":      {"Uber", "اوبر", "uber"},
	"paypal":    {"PayPal", "پی‌پال", "paypal"},
	"amazon":    {"Amazon", "آمازون", "amazon"},
	"facebook":  {"Facebook", "فیسبوک", "facebook"},
	"snapchat":  {"Snapchat", "اسنپ‌چت", "snapchat"},
	"vk":        {"VKontakte", "وی‌کی", "vk"},
	"line":      {"LINE", "لاین", "line"},
	"viber":     {"Viber", "وایبر", "viber"},
	"wechat":    {"WeChat", "وی‌چت", "wechat"},
	"yahoo":     {"Yahoo", "یاهو", "yahoo"},
}

var CountryMeta = map[string]struct {
	NameFA string
	Flag   string
	Code   string
}{
	"england":     {"انگلستان", "🇬🇧", "gb"},
	"usa":         {"ایالات متحده", "🇺🇸", "us"},
	"germany":     {"آلمان", "🇩🇪", "de"},
	"netherlands": {"هلند", "🇳🇱", "nl"},
	"france":      {"فرانسه", "🇫🇷", "fr"},
	"sweden":      {"سوئد", "🇸🇪", "se"},
	"canada":      {"کانادا", "🇨🇦", "ca"},
	"spain":       {"اسپانیا", "🇪🇸", "es"},
	"indonesia":   {"اندونزی", "🇮🇩", "id"},
	"malaysia":    {"مالزی", "🇲🇾", "my"},
	"thailand":    {"تایلند", "🇹🇭", "th"},
	"brazil":      {"برزیل", "🇧🇷", "br"},
	"india":       {"هند", "🇮🇳", "in"},
	"turkey":      {"ترکیه", "🇹🇷", "tr"},
	"uae":         {"امارات", "🇦🇪", "ae"},
	"poland":      {"لهستان", "🇵🇱", "pl"},
	"georgia":     {"گرجستان", "🇬🇪", "ge"},
	"romania":     {"رومانی", "🇷🇴", "ro"},
	"russia":      {"روسیه", "🇷🇺", "ru"},
	"ukraine":     {"اوکراین", "🇺🇦", "ua"},
	"philippines": {"فیلیپین", "🇵🇭", "ph"},
	"vietnam":     {"ویتنام", "🇻🇳", "vn"},
	"singapore":   {"سنگاپور", "🇸🇬", "sg"},
	"australia":   {"استرالیا", "🇦🇺", "au"},
	"argentina":   {"آرژانتین", "🇦🇷", "ar"},
	"colombia":    {"کلمبیا", "🇨🇴", "co"},
	"southafrica": {"آفریقای جنوبی", "🇿🇦", "za"},
	"egypt":       {"مصر", "🇪🇬", "eg"},
	"pakistan":    {"پاکستان", "🇵🇰", "pk"},
	"bangladesh":  {"بنگلادش", "🇧🇩", "bd"},
	"mexico":      {"مکزیک", "🇲🇽", "mx"},
	"italy":       {"ایتالیا", "🇮🇹", "it"},
	"portugal":    {"پرتغال", "🇵🇹", "pt"},
	"czech":       {"جمهوری چک", "🇨🇿", "cz"},
	"austria":     {"اتریش", "🇦🇹", "at"},
	"belgium":     {"بلژیک", "🇧🇪", "be"},
	"denmark":     {"دانمارک", "🇩🇰", "dk"},
	"finland":     {"فنلاند", "🇫🇮", "fi"},
	"norway":      {"نروژ", "🇳🇴", "no"},
	"greece":      {"یونان", "🇬🇷", "gr"},
	"switzerland": {"سوئیس", "🇨🇭", "ch"},
	"ireland":     {"ایرلند", "🇮🇪", "ie"},
	"newzealand":  {"نیوزیلند", "🇳🇿", "nz"},
	"japan":       {"ژاپن", "🇯🇵", "jp"},
	"korea":       {"کره جنوبی", "🇰🇷", "kr"},
	"china":       {"چین", "🇨🇳", "cn"},
	"hongkong":    {"هنگ‌کنگ", "🇭🇰", "hk"},
	"taiwan":      {"تایوان", "🇹🇼", "tw"},
	"israel":      {"اسرائیل", "🇮🇱", "il"},
	"saudiarabia": {"عربستان سعودی", "🇸🇦", "sa"},
	"qatar":       {"قطر", "🇶🇦", "qa"},
	"kuwait":      {"کویت", "🇰🇼", "kw"},
	"oman":        {"عمان", "🇴🇲", "om"},
	"morocco":     {"مراکش", "🇲🇦", "ma"},
	"algeria":     {"الجزایر", "🇩🇿", "dz"},
	"tunisia":     {"تونس", "🇹🇳", "tn"},
	"nigeria":     {"نیجریه", "🇳🇬", "ng"},
	"kenya":       {"کنیا", "🇰🇪", "ke"},
	"ghana":       {"غنا", "🇬🇭", "gh"},
	"kazakhstan":  {"قزاقستان", "🇰🇿", "kz"},
	"uzbekistan":  {"ازبکستان", "🇺🇿", "uz"},
	"kyrgyzstan":  {"قرقیزستان", "🇰🇬", "kg"},
	"tajikistan":  {"تاجیکستان", "🇹🇯", "tj"},
	"armenia":     {"ارمنستان", "🇦🇲", "am"},
	"azerbaijan":  {"آذربایجان", "🇦🇿", "az"},
	"moldova":     {"مولداوی", "🇲🇩", "md"},
	"lithuania":   {"لیتوانی", "🇱🇹", "lt"},
	"latvia":      {"لتونی", "🇱🇻", "lv"},
	"estonia":     {"استونی", "🇪🇪", "ee"},
	"hungary":     {"مجارستان", "🇭🇺", "hu"},
	"slovakia":    {"اسلواکی", "🇸🇰", "sk"},
	"slovenia":    {"اسلوونی", "🇸🇮", "si"},
	"croatia":     {"کرواسی", "🇭🇷", "hr"},
	"serbia":      {"صربستان", "🇷🇸", "rs"},
	"bulgaria":    {"بلغارستان", "🇧🇬", "bg"},
	"cyprus":      {"قبرس", "🇨🇾", "cy"},
	"chile":       {"شیلی", "🇨🇱", "cl"},
	"peru":        {"پرو", "🇵🇪", "pe"},
	"ecuador":     {"اکوادور", "🇪🇨", "ec"},
	"venezuela":   {"ونزوئلا", "🇻🇪", "ve"},
	"cambodia":    {"کامبوج", "🇰🇭", "kh"},
	"myanmar":     {"میانمار", "🇲🇲", "mm"},
	"laos":        {"لائوس", "🇱🇦", "la"},
	"nepal":       {"نپال", "🇳🇵", "np"},
	"srilanka":    {"سری‌لانکا", "🇱🇰", "lk"},
	"bolivia":     {"بولیوی", "🇧🇴", "bo"},
	"uruguay":     {"اروگوئه", "🇺🇾", "uy"},
	"paraguay":    {"پاراگوئه", "🇵🇾", "py"},
	"panama":      {"پاناما", "🇵🇦", "pa"},
	"costarica":   {"کاستاریکا", "🇨🇷", "cr"},
	"guatemala":   {"گواتمالا", "🇬🇹", "gt"},
	"honduras":    {"هندوراس", "🇭🇳", "hn"},
	"nicaragua":   {"نیکاراگوئه", "🇳🇮", "ni"},
	"elsalvador":  {"السالوادور", "🇸🇻", "sv"},
	"dominican":   {"دومینیکن", "🇩🇴", "do"},
	"jamaica":     {"جامائیکا", "🇯🇲", "jm"},
	"trinidad":    {"ترینیداد و توباگو", "🇹🇹", "tt"},
	"luxembourg":  {"لوکزامبورگ", "🇱🇺", "lu"},
	"iceland":     {"ایسلند", "🇮🇸", "is"},
	"malta":       {"مالت", "🇲🇹", "mt"},
	"albania":     {"آلبانی", "🇦🇱", "al"},
	"bosnia":      {"بوسنی و هرزگوین", "🇧🇦", "ba"},
	"macedonia":   {"مقدونیه شمالی", "🇲🇰", "mk"},
	"montenegro":  {"مونته‌نگرو", "🇲🇪", "me"},
	"kosovo":      {"کوزوو", "🇽🇰", "xk"},
	"belarus":     {"بلاروس", "🇧🇾", "by"},
	"jordan":      {"اردن", "🇯🇴", "jo"},
	"lebanon":     {"لبنان", "🇱🇧", "lb"},
	"iraq":        {"عراق", "🇮🇶", "iq"},
	"yemen":       {"یمن", "🇾🇪", "ye"},
	"bahrain":     {"بحرین", "🇧🇭", "bh"},
	"palestine":   {"فلسطین", "🇵🇸", "ps"},
	"afghanistan": {"افغانستان", "🇦🇫", "af"},
	"mongolia":    {"مغولستان", "🇲🇳", "mn"},
	"fiji":        {"فیجی", "🇫🇯", "fj"},
	"senegal":     {"سنگال", "🇸🇳", "sn"},
	"ivorycoast":  {"ساحل عاج", "🇨🇮", "ci"},
	"cameroon":    {"کامرون", "🇨🇲", "cm"},
	"uganda":      {"اوگاندا", "🇺🇬", "ug"},
	"tanzania":    {"تانزانیا", "🇹🇿", "tz"},
	"zambia":      {"زامبیا", "🇿🇲", "zm"},
	"zimbabwe":    {"زیمبابوه", "🇿🇼", "zw"},
	"ethiopia":    {"اتیوپی", "🇪🇹", "et"},
}

func (l *VirtualNumberLogic) ListServices() ([]types.VirtualNumberServiceItem, error) {
	selection, err := l.ServiceSelection()
	if err != nil {
		return nil, err
	}
	if !selection.ShowAll && len(selection.Selected) == 0 {
		return []types.VirtualNumberServiceItem{}, nil
	}
	return l.listServices(selection, false)
}

// AdminServices includes out-of-stock entries so visibility survives restocks.
func (l *VirtualNumberLogic) AdminServices() ([]types.VirtualNumberServiceItem, error) {
	return l.listServices(types.VirtualServiceSelection{ShowAll: true}, true)
}

func (l *VirtualNumberLogic) listServices(selection types.VirtualServiceSelection, admin bool) ([]types.VirtualNumberServiceItem, error) {
	_, _, margin, usdRate, _, _ := l.getSettings()

	rawProducts, err := l.client.GetProducts()
	if err != nil || len(rawProducts) == 0 {
		// Never invent services, availability or prices during upstream outages.
		return nil, xerr.NewErrCode(xerr.VNProviderUnavailable)
	}

	popularMap := make(map[string]int)
	for idx, s := range popularServiceSlugs {
		popularMap[s] = idx + 1
	}

	allowed := make(map[string]bool, len(selection.Selected))
	if !selection.ShowAll {
		for _, slug := range selection.Selected {
			allowed[slug] = true
		}
	}
	result := make([]types.VirtualNumberServiceItem, 0, len(rawProducts))
	for slug, p := range rawProducts {
		if !isSafeUpstreamSlug(slug) || (!selection.ShowAll && !allowed[slug]) {
			continue
		}
		if !admin && p.Qty <= 0 && popularMap[slug] == 0 && !allowed[slug] {
			continue // skip empty non-popular services
		}

		name := strings.Title(strings.ReplaceAll(slug, "_", " "))
		nameFA := name
		icon := "message-square"
		isPopular := false

		if meta, ok := ServiceMeta[slug]; ok {
			name = meta.Name
			nameFA = meta.NameFA
			icon = meta.Icon
			isPopular = true
		}

		priceUSD := p.Price
		if !admin && priceUSD <= 0 {
			continue
		}

		total := p.Qty
		if countries, restricted := selection.Rules[slug]; restricted && !admin {
			if len(countries) == 0 {
				continue
			}
			// The provider-wide minimum and stock may belong to hidden offers.
			// -1 means "check availability" until the first live country lookup.
			total, priceUSD = -1, 0
			if prices, fresh := l.client.CachedPrices(slug); fresh {
				total = 0
				for country := range countries {
					for op, quote := range prices[country] {
						if !isSafeUpstreamSlug(op) || !allowsOperator(countries, country, op) || quote.Count <= 0 || quote.Cost <= 0 {
							continue
						}
						total += quote.Count
						if priceUSD == 0 || quote.Cost < priceUSD {
							priceUSD = quote.Cost
						}
					}
				}
			}
		}
		var priceToman int64
		if priceUSD > 0 {
			m := margin
			if override, ok := selection.Margins[slug]; ok {
				m = override
			}
			priceToman = numberPrice(priceUSD, usdRate, m)
		}

		result = append(result, types.VirtualNumberServiceItem{
			Slug:          slug,
			Name:          name,
			NameFA:        nameFA,
			Category:      p.Category,
			TotalQty:      total,
			MinPriceUSD:   priceUSD,
			MinPriceToman: priceToman,
			Icon:          icon,
			IsPopular:     isPopular,
		})
	}

	// Sort popular first, then by quantity
	sort.Slice(result, func(i, j int) bool {
		pi := popularMap[result[i].Slug]
		pj := popularMap[result[j].Slug]
		if pi > 0 && pj > 0 {
			return pi < pj
		}
		if pi > 0 {
			return true
		}
		if pj > 0 {
			return false
		}
		if result[i].TotalQty != result[j].TotalQty {
			return result[i].TotalQty > result[j].TotalQty
		}
		return result[i].Slug < result[j].Slug
	})

	return result, nil
}

// ListCountriesForService returns all countries with operators for the selected service
func (l *VirtualNumberLogic) ListCountriesForService(service string) ([]types.VirtualNumberCountryItem, error) {
	service = strings.ToLower(strings.TrimSpace(service))
	if !isSafeUpstreamSlug(service) {
		return nil, xerr.NewErrCode(xerr.VNInvalidSelection)
	}
	countries, err := l.visibleCountries(service)
	if err != nil {
		return nil, err
	}
	return l.listCountries(service, countries)
}

// AdminCountries exposes the full catalog for a single configuration panel,
// including countries that are hidden from shoppers.
func (l *VirtualNumberLogic) AdminCountries(service string) ([]types.VirtualNumberCountryItem, error) {
	service = normalizedSlug(service)
	if !isSafeUpstreamSlug(service) {
		return nil, xerr.NewErrCode(xerr.VNInvalidSelection)
	}
	return l.listCountries(service, nil)
}

func (l *VirtualNumberLogic) listCountries(service string, countries types.VirtualCountryRules) ([]types.VirtualNumberCountryItem, error) {
	_, _, margin, usdRate, _, _ := l.getSettings()

	margin, err := l.serviceMargin(service, margin)
	if err != nil {
		return nil, err
	}
	countriesMap, err := l.client.GetPrices(service)
	if err != nil {
		return nil, xerr.NewErrCode(xerr.VNProviderUnavailable)
	}

	result := make([]types.VirtualNumberCountryItem, 0, len(countriesMap))
	for country, ops := range countriesMap {
		if len(ops) == 0 || !isSafeUpstreamSlug(country) || country == "any" {
			continue
		}

		var opItems []types.VirtualNumberOperatorItem
		totalStock := 0
		var bestRate float64
		minPriceToman := int64(math.MaxInt64)
		var minPriceUSD float64
		var cheapestOp string

		for opName, opInfo := range ops {
			if !isSafeUpstreamSlug(opName) || !allowsOperator(countries, country, opName) {
				continue
			}
			costUSD := opInfo.Cost
			if costUSD <= 0 || opInfo.Count < 0 {
				continue
			}

			priceToman := numberPrice(costUSD, usdRate, margin)

			totalStock += opInfo.Count
			if opInfo.Rate > bestRate {
				bestRate = opInfo.Rate
			}

			if opInfo.Count > 0 && (cheapestOp == "" || priceToman < minPriceToman) {
				minPriceToman = priceToman
				minPriceUSD = costUSD
				cheapestOp = opName
			}

			opItems = append(opItems, types.VirtualNumberOperatorItem{
				Operator:   opName,
				CostUSD:    costUSD,
				PriceToman: priceToman,
				Count:      opInfo.Count,
				Rate:       opInfo.Rate, Rate24: opInfo.Rate24, Rate72: opInfo.Rate72,
			})
		}

		if len(opItems) == 0 {
			continue
		}
		// Sort operators: stock > 0 first, then by price ascending
		sort.Slice(opItems, func(i, j int) bool {
			if opItems[i].Count > 0 && opItems[j].Count == 0 {
				return true
			}
			if opItems[i].Count == 0 && opItems[j].Count > 0 {
				return false
			}
			return opItems[i].PriceToman < opItems[j].PriceToman
		})

		if cheapestOp == "" {
			minPriceToman = opItems[0].PriceToman
			minPriceUSD = opItems[0].CostUSD
			cheapestOp = opItems[0].Operator
		}
		countryNameFA := strings.Title(country)
		countryFlag := "🌐"
		countryCode := ""
		flagURL := ""
		if meta, ok := CountryMeta[country]; ok {
			countryNameFA = meta.NameFA
			countryFlag = meta.Flag
			countryCode = meta.Code
			if meta.Code != "" {
				flagURL = fmt.Sprintf("https://flagcdn.com/w40/%s.png", meta.Code)
			}
		} else {
			// Universal fallback to ISO 3166-1 alpha-2 code
			cleaned := strings.ToLower(strings.ReplaceAll(country, " ", ""))
			if len(cleaned) == 2 {
				countryCode = cleaned
				flagURL = fmt.Sprintf("https://flagcdn.com/w40/%s.png", countryCode)
			}
		}

		result = append(result, types.VirtualNumberCountryItem{
			Country:            country,
			CountryNameFA:      countryNameFA,
			CountryFlag:        countryFlag,
			CountryCode:        countryCode,
			FlagURL:            flagURL,
			TotalStock:         totalStock,
			BestRate:           bestRate,
			CheapestPriceToman: minPriceToman,
			CheapestPriceUSD:   minPriceUSD,
			DefaultOperator:    cheapestOp,
			Operators:          opItems,
		})
	}

	// Sort countries: available stock > 0 first, then by cheapest price ascending
	sort.Slice(result, func(i, j int) bool {
		if result[i].TotalStock > 0 && result[j].TotalStock == 0 {
			return true
		}
		if result[i].TotalStock == 0 && result[j].TotalStock > 0 {
			return false
		}
		return result[i].CheapestPriceToman < result[j].CheapestPriceToman
	})

	return result, nil
}

// GetCatalog maintains backward compatibility for existing consumers
func (l *VirtualNumberLogic) GetCatalog() ([]types.VirtualNumberCatalogItem, error) {
	services, err := l.ListServices()
	if err != nil {
		return nil, err
	}

	// ListServices already ranks popular entries first. Include custom selections.
	var topServices []types.VirtualNumberServiceItem
	for _, s := range services {
		if s.TotalQty != 0 {
			topServices = append(topServices, s)
		}
		if len(topServices) >= 6 {
			break
		}
	}

	catalog := make([]types.VirtualNumberCatalogItem, 0)
	for _, service := range topServices {
		if err := l.ctx.Err(); err != nil {
			return nil, err
		}
		countries, err := l.ListCountriesForService(service.Slug)
		if err != nil {
			return nil, xerr.NewErrCode(xerr.VNProviderUnavailable)
		}
		count := 0
		for _, country := range countries {
			if country.TotalStock <= 0 {
				continue
			}
			catalog = append(catalog, types.VirtualNumberCatalogItem{Service: service.Slug, ServiceNameFA: service.NameFA, Country: country.Country, CountryNameFA: country.CountryNameFA, CountryFlag: country.CountryFlag, PriceToman: country.CheapestPriceToman, AvailableStock: country.TotalStock, SuccessRatePercent: int(country.BestRate), Icon: service.Icon})
			count++
			if count == 6 {
				break
			}
		}
	}
	return catalog, nil
}

func isSafeUpstreamSlug(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func (l *VirtualNumberLogic) CreateOrder(req *types.BuyVirtualNumberRequest) (*types.VirtualNumberOrderResponse, error) {
	enabled, apiKey, margin, usdRate, _, defaultOp := l.getSettings()
	if !enabled {
		return nil, xerr.NewErrCode(xerr.VNDisabled)
	}

	// 1. Resolve authenticated customer identity (never trust body phone).
	if req.AuthCustomerID == nil {
		return nil, xerr.NewErrCodeMsg(xerr.Unauthorized, "لطفاً ابتدا وارد حساب کاربری خود شوید")
	}
	var customer model.Customer
	if err := l.svcCtx.DB.WithContext(l.ctx).
		Where("id = ? AND is_active = ?", *req.AuthCustomerID, true).First(&customer).Error; err != nil {
		return nil, xerr.NewErrCodeMsg(xerr.Unauthorized, "حساب کاربری یافت نشد. لطفاً ابتدا وارد حساب کاربری خود شوید")
	}

	country := strings.ToLower(strings.TrimSpace(req.Country))
	service := strings.ToLower(strings.TrimSpace(req.Service))
	operator := strings.ToLower(strings.TrimSpace(req.Operator))
	if operator == "" {
		operator = strings.ToLower(strings.TrimSpace(defaultOp))
	}
	if !isSafeUpstreamSlug(country) || !isSafeUpstreamSlug(service) || !isSafeUpstreamSlug(operator) {
		return nil, xerr.NewErrCodeMsg(xerr.VNInvalidSelection, "پارامترهای انتخاب شماره مجازی نامعتبر است")
	}

	countries, err := l.visibleCountries(service)
	if err != nil {
		return nil, err
	}
	if country == "any" || !allowsOperator(countries, country, operator) {
		return nil, xerr.NewErrCodeMsg(xerr.VNInvalidSelection, "این کشور یا اپراتور برای سرویس انتخابی ارائه نمی‌شود")
	}
	if !NewPaymentLogic(l.ctx, l.svcCtx).walletAvailable() {
		return nil, xerr.NewErrCode(xerr.VNWalletDisabled)
	}
	prices, err := l.client.GetPrices(service)
	if err != nil {
		return nil, xerr.NewErrCodeMsg(xerr.VNProviderUnavailable, "دریافت قیمت شماره ممکن نشد")
	}
	offer, ok := prices[country][operator]
	if !ok || offer.Count <= 0 || offer.Cost <= 0 {
		return nil, xerr.NewErrCode(xerr.VNOperatorUnavailable)
	}
	margin, err = l.serviceMargin(service, margin)
	if err != nil {
		return nil, err
	}
	quote := numberPrice(offer.Cost, usdRate, margin)
	if customer.BalanceToman < quote {
		return nil, xerr.NewErrCodeMsg(xerr.VNInsufficientWallet,
			fmt.Sprintf("موجودی کیف پول شما (%d تومان) برای خرید این شماره مجازی (%d تومان) کافی نیست", customer.BalanceToman, quote))
	}
	// Call 5SIM user API to buy activation (external call outside DB tx).
	ord5Sim, err := l.client.BuyActivation(apiKey, country, operator, service)
	if err != nil {
		return nil, mapSMSProviderError(err)
	}

	// Calculate customer price in Toman using live 5SIM USD price
	baseUSD := ord5Sim.Price
	priceToman := numberPrice(baseUSD, usdRate, margin)
	if baseUSD <= 0 || priceToman > quote {
		if err := l.client.CancelOrder(apiKey, ord5Sim.ID); err != nil {
			return nil, xerr.NewErrCodeMsg(xerr.VNProviderFailed, "تغییر قیمت و عدم تأیید لغو شماره، با پشتیبانی تماس بگیرید")
		}
		return nil, xerr.NewErrCode(xerr.VNPriceChanged)
	}

	orderID := uuid.New()
	orderNo := fmt.Sprintf("VNUM-%s", orderID.String())

	cMeta, hasC := CountryMeta[country]
	if !hasC {
		cMeta = struct{ NameFA, Flag, Code string }{strings.Title(country), "🌐", ""}
	}

	sMeta, hasS := ServiceMeta[service]
	sNameFA := strings.Title(service)
	if hasS {
		sNameFA = sMeta.NameFA
	}

	expiresAt := time.Now().Add(15 * time.Minute)
	if ord5Sim.Expires != "" {
		if t, err := time.Parse(time.RFC3339, ord5Sim.Expires); err == nil {
			expiresAt = t
		}
	}

	order := model.VirtualNumberOrder{
		ID:              orderID,
		OrderNo:         orderNo,
		ProviderOrderID: ord5Sim.ID,
		FiveSimOrderID:  ord5Sim.ID,
		Phone:           ord5Sim.Phone,
		Country:         country,
		CountryNameFA:   cMeta.NameFA,
		CountryFlag:     cMeta.Flag,
		Service:         service,
		ServiceNameFA:   sNameFA,
		Operator:        ord5Sim.Operator,
		BaseCost:        baseUSD, CostToman: int64(math.Round(baseUSD * float64(usdRate))), MarginPercent: margin,
		PriceToman:    priceToman,
		Status:        model.VNumStatusPending,
		CustomerPhone: customer.Phone,
		CustomerID:    &customer.ID,
		ExpiresAt:     expiresAt,
		CreatedAt:     time.Now(),
		UpdatedAt:     time.Now(),
	}

	// 2. Atomically check and debit the authenticated customer's wallet.
	txErr := l.svcCtx.DB.WithContext(l.ctx).Transaction(func(tx *gorm.DB) error {
		var locked model.Customer
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND is_active = ?", *req.AuthCustomerID, true).First(&locked).Error; err != nil {
			return xerr.NewErrCodeMsg(xerr.Unauthorized, "حساب کاربری یافت نشد")
		}
		if locked.BalanceToman < priceToman {
			return xerr.NewErrMsg(fmt.Sprintf("موجودی کیف پول شما (%d تومان) برای خرید این شماره مجازی (%d تومان) کافی نیست", locked.BalanceToman, priceToman))
		}
		if err := tx.Model(&model.Customer{}).Where("id = ?", locked.ID).
			UpdateColumn("balance_toman", gorm.Expr("balance_toman - ?", priceToman)).Error; err != nil {
			return err
		}
		order.CustomerPhone = locked.Phone
		customerID := locked.ID
		order.CustomerID = &customerID
		if err := tx.Create(&order).Error; err != nil {
			return err
		}
		if err := tx.Create(&model.AdminActionLog{AdminUsername: "system", Action: "virtual_number.purchase", Resource: "virtual_numbers", ResourceID: order.OrderNo, Description: fmt.Sprintf("خرید شماره مجازی %s · %s · %s · %d تومان · %s", service, country, operator, priceToman, order.OrderNo)}).Error; err != nil {
			return err
		}
		return audit.RecordTransaction(l.ctx, tx, &model.Transaction{
			OrderID:         &order.ID,
			CustomerID:      &customerID,
			OrderType:       model.TxTypeVirtualNumber,
			CustomerPhone:   locked.Phone,
			AmountToman:     order.PriceToman,
			AmountUSD:       order.BaseCost,
			PaymentPlatform: model.PlatformBalance,
			Status:          model.TxStatusSuccess,
			Description:     fmt.Sprintf("خرید شماره مجازی %s (%s) برای %s", order.CountryNameFA, order.Phone, order.ServiceNameFA),
		})
	})
	if txErr != nil {
		_ = l.client.CancelOrder(apiKey, ord5Sim.ID)
		if codeErr, ok := txErr.(*xerr.CodeError); ok {
			return nil, codeErr
		}
		return nil, xerr.NewErrCodeMsg(xerr.DatabaseError, "خطا در ثبت سفارش و کسر موجودی")
	}

	remSeconds := int(time.Until(order.ExpiresAt).Seconds())
	if remSeconds < 0 {
		remSeconds = 0
	}

	return &types.VirtualNumberOrderResponse{
		ID:               order.ID.String(),
		OrderNo:          order.OrderNo,
		Phone:            order.Phone,
		Country:          order.Country,
		CountryNameFA:    order.CountryNameFA,
		CountryFlag:      order.CountryFlag,
		Service:          order.Service,
		ServiceNameFA:    order.ServiceNameFA,
		PriceToman:       order.PriceToman,
		Status:           string(order.Status),
		SMSCode:          order.SMSCode,
		SMSText:          order.SMSText,
		ExpiresAt:        order.ExpiresAt,
		SecondsRemaining: remSeconds,
		CreatedAt:        order.CreatedAt,
	}, nil
}

// getOwnedOrder loads a virtual-number order and enforces that it belongs to the
// authenticated customer (by customer_id, or legacy phone match).
func (l *VirtualNumberLogic) getOwnedOrder(orderIDStr, customerIDStr string) (*model.VirtualNumberOrder, *model.Customer, error) {
	custUUID, err := uuid.Parse(customerIDStr)
	if err != nil {
		return nil, nil, xerr.NewErrCodeMsg(xerr.Unauthorized, "شناسه مشتری نامعتبر است")
	}
	var customer model.Customer
	if err := l.svcCtx.DB.WithContext(l.ctx).Where("id = ? AND is_active = ?", custUUID, true).First(&customer).Error; err != nil {
		return nil, nil, xerr.NewErrCodeMsg(xerr.Unauthorized, "حساب کاربری یافت نشد")
	}

	var order model.VirtualNumberOrder
	var queryErr error
	if parsedUUID, parseErr := uuid.Parse(orderIDStr); parseErr == nil {
		queryErr = l.svcCtx.DB.WithContext(l.ctx).Where("id = ?", parsedUUID).First(&order).Error
	} else {
		queryErr = l.svcCtx.DB.WithContext(l.ctx).Where("order_no = ?", orderIDStr).First(&order).Error
	}
	if queryErr != nil {
		return nil, nil, xerr.NewErrCode(xerr.VNOrderNotFound)
	}

	owns := (order.CustomerID != nil && *order.CustomerID == customer.ID) ||
		(order.CustomerPhone != "" && order.CustomerPhone == customer.Phone)
	if !owns {
		return nil, nil, xerr.NewErrCode(xerr.VNOrderNotFound)
	}
	return &order, &customer, nil
}

// finalizeOrderAndRefund atomically transitions a PENDING order to a terminal
// status and refunds the wallet exactly once (idempotent via conditional update).
func (l *VirtualNumberLogic) finalizeOrderAndRefund(order *model.VirtualNumberOrder, newStatus model.VirtualNumberStatus, description string) error {
	now := time.Now()
	return l.svcCtx.DB.WithContext(l.ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.VirtualNumberOrder{}).
			Where("id = ? AND status = ?", order.ID, model.VNumStatusPending).
			Updates(map[string]interface{}{"status": newStatus, "updated_at": now})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			var latest model.VirtualNumberOrder
			if err := tx.Where("id = ?", order.ID).First(&latest).Error; err == nil {
				*order = latest
			}
			return nil
		}
		order.Status = newStatus

		if order.PriceToman <= 0 {
			return nil
		}

		var customer model.Customer
		var findErr error
		if order.CustomerID != nil {
			findErr = tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("id = ?", *order.CustomerID).First(&customer).Error
		} else if order.CustomerPhone != "" {
			findErr = tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("phone = ?", order.CustomerPhone).First(&customer).Error
		} else {
			return nil
		}
		if findErr != nil {
			return findErr
		}

		if err := tx.Model(&model.Customer{}).Where("id = ?", customer.ID).
			UpdateColumn("balance_toman", gorm.Expr("balance_toman + ?", order.PriceToman)).Error; err != nil {
			return err
		}

		return audit.RecordTransaction(l.ctx, tx, &model.Transaction{
			OrderID:         &order.ID,
			CustomerID:      &customer.ID,
			OrderType:       model.TxTypeRefund,
			CustomerPhone:   customer.Phone,
			AmountToman:     order.PriceToman,
			AmountUSD:       order.BaseCost,
			PaymentPlatform: model.PlatformBalance,
			Status:          model.TxStatusRefunded,
			Description:     description,
		})
	})
}

func (l *VirtualNumberLogic) GetOrderDetail(orderIDStr string, customerIDStr string) (*types.VirtualNumberOrderResponse, error) {
	_, apiKey, _, _, _, _ := l.getSettings()

	order, _, err := l.getOwnedOrder(orderIDStr, customerIDStr)
	if err != nil {
		return nil, err
	}

	// If pending, enforce expiry and poll 5SIM for SMS.
	if order.Status == model.VNumStatusPending {
		if time.Now().After(order.ExpiresAt) {
			if err := l.finalizeOrderAndRefund(order, model.VNumStatusTimeout,
				fmt.Sprintf("استرداد وجه سفارش شماره مجازی #%s به علت انقضای مهلت دریافت پیامک (%s)", order.OrderNo, order.ServiceNameFA)); err != nil {
				return nil, xerr.NewErrCode(xerr.DatabaseError)
			}
		} else {
			pID := order.ProviderOrderID
			if pID == 0 {
				pID = order.FiveSimOrderID
			}
			chk, chkErr := l.client.CheckOrder(apiKey, pID, order.CreatedAt, order.Service)
			if chkErr == nil && chk != nil {
				if len(chk.SMS) > 0 {
					order.Status = model.VNumStatusReceived
					order.SMSCode = chk.SMS[0].Code
					order.SMSText = chk.SMS[0].Text
					if err := l.svcCtx.DB.WithContext(l.ctx).Model(&model.VirtualNumberOrder{}).
						Where("id = ? AND status = ?", order.ID, model.VNumStatusPending).
						Updates(map[string]interface{}{
							"status":   model.VNumStatusReceived,
							"sms_code": order.SMSCode,
							"sms_text": order.SMSText,
						}).Error; err != nil {
						return nil, xerr.NewErrCode(xerr.DatabaseError)
					}
				} else if chk.Status == "CANCELED" || chk.Status == "TIMEOUT" {
					newStatus := VirtualNumberStatusFromProvider(chk.Status)
					desc := fmt.Sprintf("استرداد وجه سفارش شماره مجازی #%s (%s)", order.OrderNo, order.ServiceNameFA)
					if err := l.finalizeOrderAndRefund(order, newStatus, desc); err != nil {
						return nil, xerr.NewErrCode(xerr.DatabaseError)
					}
				}
			}
		}
	}

	remSeconds := int(time.Until(order.ExpiresAt).Seconds())
	if remSeconds < 0 {
		remSeconds = 0
	}

	return &types.VirtualNumberOrderResponse{
		ID:               order.ID.String(),
		OrderNo:          order.OrderNo,
		Phone:            order.Phone,
		Country:          order.Country,
		CountryNameFA:    order.CountryNameFA,
		CountryFlag:      order.CountryFlag,
		Service:          order.Service,
		ServiceNameFA:    order.ServiceNameFA,
		PriceToman:       order.PriceToman,
		Status:           string(order.Status),
		SMSCode:          order.SMSCode,
		SMSText:          order.SMSText,
		ExpiresAt:        order.ExpiresAt,
		SecondsRemaining: remSeconds,
		CreatedAt:        order.CreatedAt,
	}, nil
}

func VirtualNumberStatusFromProvider(status string) model.VirtualNumberStatus {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "CANCELED":
		return model.VNumStatusCanceled
	case "TIMEOUT":
		return model.VNumStatusTimeout
	case "RECEIVED":
		return model.VNumStatusReceived
	case "FINISHED":
		return model.VNumStatusFinished
	default:
		return model.VNumStatusTimeout
	}
}

func (l *VirtualNumberLogic) CancelOrder(orderIDStr string, customerIDStr string) error {
	_, apiKey, _, _, _, _ := l.getSettings()

	order, _, err := l.getOwnedOrder(orderIDStr, customerIDStr)
	if err != nil {
		return err
	}
	if order.Status != model.VNumStatusPending {
		return xerr.NewErrCodeMsg(xerr.VNOrderInvalidState, "فقط سفارش‌های در انتظار دریافت پیامک قابل لغو و استرداد هستند")
	}

	pID := order.ProviderOrderID
	if pID == 0 {
		pID = order.FiveSimOrderID
	}
	if err := l.client.CancelOrder(apiKey, pID); err != nil {
		return mapSMSProviderError(err)
	}

	desc := fmt.Sprintf("استرداد وجه سفارش شماره مجازی #%s (%s)", order.OrderNo, order.ServiceNameFA)
	if err := l.finalizeOrderAndRefund(order, model.VNumStatusCanceled, desc); err != nil {
		return xerr.NewErrCode(xerr.DatabaseError)
	}
	return nil
}

func (l *VirtualNumberLogic) FinishOrder(orderIDStr string, customerIDStr string) error {
	_, apiKey, _, _, _, _ := l.getSettings()

	order, _, err := l.getOwnedOrder(orderIDStr, customerIDStr)
	if err != nil {
		return err
	}
	switch order.Status {
	case model.VNumStatusCanceled, model.VNumStatusTimeout:
		return xerr.NewErrCodeMsg(xerr.VNOrderInvalidState, "سفارش لغو یا منقضی شده است و قابل نهایی‌سازی نیست")
	case model.VNumStatusFinished:
		return nil
	case model.VNumStatusPending, model.VNumStatusReceived:
	default:
		return xerr.NewErrCode(xerr.VNOrderInvalidState)
	}

	pID := order.ProviderOrderID
	if pID == 0 {
		pID = order.FiveSimOrderID
	}
	if err := l.client.FinishOrder(apiKey, pID); err != nil {
		return mapSMSProviderError(err)
	}

	res := l.svcCtx.DB.WithContext(l.ctx).Model(&model.VirtualNumberOrder{}).
		Where("id = ? AND status IN ?", order.ID, []model.VirtualNumberStatus{model.VNumStatusPending, model.VNumStatusReceived}).
		Updates(map[string]interface{}{"status": model.VNumStatusFinished, "updated_at": time.Now()})
	if res.Error != nil {
		return xerr.NewErrCode(xerr.DatabaseError)
	}
	if res.RowsAffected == 0 {
		return xerr.NewErrCode(xerr.VNOrderInvalidState)
	}
	return nil
}

func (l *VirtualNumberLogic) PricingDefaults() (int64, float64) {
	_, _, m, r, _, _ := l.getSettings()
	return r, m
}
func (l *VirtualNumberLogic) serviceMargin(slug string, fallback float64) (float64, error) {
	selection, err := l.serviceSelection(slug)
	if err != nil {
		return 0, err
	}
	if m, ok := selection.Margins[slug]; ok {
		return m, nil
	}
	return fallback, nil
}
func numberPrice(cost float64, rate int64, margin float64) int64 {
	return max(5000, int64(math.Ceil(cost*float64(rate)*(1+margin/100)/500))*500)
}

// mapSMSProviderError translates upstream 5SIM errors into stable client-facing codes.
func mapSMSProviderError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, sms.ErrNoAPIKey):
		return xerr.NewErrCode(xerr.VNProviderNotConfigured)
	case errors.Is(err, sms.ErrInsufficientBal):
		return xerr.NewErrCode(xerr.VNProviderBalanceLow)
	case errors.Is(err, sms.ErrNoNumbersAvail):
		return xerr.NewErrCode(xerr.VNOperatorUnavailable)
	case errors.Is(err, sms.ErrOrderNotFound):
		return xerr.NewErrCode(xerr.VNOrderNotFound)
	default:
		return xerr.NewErrCode(xerr.VNProviderFailed)
	}
}
