package pricing

import (
	"testing"

	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestResolveAndCalculate(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&model.PricingRule{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	m := 30.0
	fixed := int64(10000)
	round := 1000
	min := int64(50000)
	ruleSource := model.PricingRule{
		Name: "source rule", ScopeType: "source", ScopeKey: "aisubs",
		MarginPercent: &m, FixedMarkupToman: &fixed, RoundingStep: &round,
		Priority: 10, Enabled: true,
	}
	ruleProduct := model.PricingRule{
		Name: "product rule", ScopeType: "product", ScopeKey: "prod-1",
		MinPriceToman: &min, Priority: 20, Enabled: true,
	}
	if err := db.Create(&ruleSource).Error; err != nil {
		t.Fatalf("create source rule: %v", err)
	}
	if err := db.Create(&ruleProduct).Error; err != nil {
		t.Fatalf("create product rule: %v", err)
	}

	eff := Resolve(db, "aisubs", "ai", "prod-1", Effective{MarginPercent: 20, RoundingStep: 500})
	if eff.MarginPercent != 30 || eff.FixedMarkupToman != 10000 || eff.MinPriceToman != 50000 || eff.RoundingStep != 1000 {
		t.Fatalf("unexpected effective pricing: %+v", eff)
	}
	cost, price := Calculate(1.0, 100000, eff)
	if cost != 100000 {
		t.Fatalf("expected cost 100000, got %d", cost)
	}
	// 100000 * 1.30 + 10000 = 140000 rounded to 1000
	if price != 140000 {
		t.Fatalf("expected price 140000, got %d", price)
	}

	// Min price clamp
	eff2 := Effective{MarginPercent: 0, RoundingStep: 500, MinPriceToman: 500000}
	_, p2 := Calculate(1.0, 100000, eff2)
	if p2 != 500000 {
		t.Fatalf("expected min clamp 500000, got %d", p2)
	}
}
