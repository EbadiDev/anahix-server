package public

import (
	"encoding/json"
	"github.com/EbadiDev/anahix-server/internal/types"
	"strings"
	"testing"
)

func TestPublicCatalogPrivacy(t *testing.T) {
	raw := `[{"id":"a","min":2,"price_toman":30,"external_provider":"private","base_cost_usd":11,"external_product_id":98}]`
	plans := publicPlans(raw)
	b, _ := json.Marshal(plans)
	if len(plans) != 1 || plans[0].PriceToman != 30 || strings.Contains(string(b), "external_") || strings.Contains(string(b), "base_cost") || publicTiers(raw) != `[{"min":2}]` {
		t.Fatal("catalog projection")
	}
	result, err := (&OrderLogic{}).CheckCartStock(&types.CheckCartStockRequest{Items: []types.CartItemInput{{ProductID: "vn-test"}}})
	if err != nil || result.AllInStock || len(result.OutOfStockItems) != 1 {
		t.Fatal("invalid item accepted")
	}
}

func TestNumberPriceRounding(t *testing.T) {
	if numberPrice(1, 10000, 0) != 10000 || numberPrice(1.00001, 10000, 0) != 10500 || numberPrice(0.1, 10000, 0) != 5000 {
		t.Fatal("unexpected virtual number rounding")
	}
}
