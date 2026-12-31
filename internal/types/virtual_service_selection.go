package types

// A missing service has no country restrictions. An empty country map blocks
// all countries. An empty operator array means all operators in that country.
type VirtualCountryRules map[string][]string
type VirtualServiceRules map[string]VirtualCountryRules

type VirtualCountryQuery struct {
	Service string `form:"service" binding:"required"`
}

type VirtualServiceSelectionRequest struct {
	Rules    VirtualServiceRules `json:"rules"`
	ShowAll  *bool               `json:"show_all" binding:"required"`
	Selected []string            `json:"selected" binding:"required"`
}

type VirtualServiceSelection struct {
	Rules    VirtualServiceRules `json:"rules"`
	ShowAll  bool                `json:"show_all"`
	Selected []string            `json:"selected"`
}

type AdminVirtualServices struct {
	VirtualServiceSelection
	Services []VirtualNumberServiceItem `json:"services"`
}
