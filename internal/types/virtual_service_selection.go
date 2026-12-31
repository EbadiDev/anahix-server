package types

// A missing service has no country restrictions. An empty country map blocks
// all countries. An empty operator array means all operators in that country.
type VirtualCountryRules map[string][]string
type VirtualServiceRules map[string]VirtualCountryRules

type VirtualCountryQuery struct {
	Service string `form:"service" binding:"required"`
}

type VirtualServiceSelectionRequest struct {
	Margins  map[string]float64  `json:"margins"`
	Rules    VirtualServiceRules `json:"rules"`
	ShowAll  *bool               `json:"show_all" binding:"required"`
	Selected []string            `json:"selected" binding:"required"`
}

type VirtualServiceSelection struct {
	Margins  map[string]float64  `json:"margins"`
	Rules    VirtualServiceRules `json:"rules"`
	ShowAll  bool                `json:"show_all"`
	Selected []string            `json:"selected"`
}

type AdminVirtualServices struct {
	USD           int64   `json:"usd_rate"`
	DefaultMargin float64 `json:"default_margin"`
	VirtualServiceSelection
	Services []VirtualNumberServiceItem `json:"services"`
}
