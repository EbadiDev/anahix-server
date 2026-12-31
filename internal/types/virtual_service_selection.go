package types

type VirtualServiceSelectionRequest struct {
	ShowAll  *bool    `json:"show_all" binding:"required"`
	Selected []string `json:"selected" binding:"required"`
}

type VirtualServiceSelection struct {
	ShowAll  bool     `json:"show_all"`
	Selected []string `json:"selected"`
}

type AdminVirtualServices struct {
	VirtualServiceSelection
	Services []VirtualNumberServiceItem `json:"services"`
}
