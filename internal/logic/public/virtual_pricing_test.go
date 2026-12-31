package public

import (
	"github.com/EbadiDev/anahix-server/internal/types"
	"testing"
)

func TestServiceMarginValidation(t *testing.T) {
	all := true
	req := types.VirtualServiceSelectionRequest{Selected: []string{}, ShowAll: &all}
	for _, tc := range []struct {
		service string
		margin  float64
		valid   bool
	}{
		{"telegram", 0, true}, {"telegram", 35.5, true}, {"telegram", -1, false}, {"telegram", 1001, false}, {"../invalid", 10, false},
	} {
		req.Margins = map[string]float64{tc.service: tc.margin}
		got, err := NormalizeVirtualSelection(req)
		if tc.valid != (err == nil) {
			t.Errorf("%v: %v", tc, err)
		}
		if tc.valid {
			if m, ok := got.Margins[tc.service]; !ok || m != tc.margin {
				t.Error("lost margin override")
			}
		}
	}
}
func TestNumberCharge(t *testing.T) {
	for _, tc := range []struct {
		cost, margin float64
		want         int64
	}{{0.1026, 35, 13500}, {0.1026, 0, 10000}, {0.01, 0, 5000}} {
		if got := numberPrice(tc.cost, 95000, tc.margin); got != tc.want {
			t.Errorf("%v: got %d", tc, got)
		}
	}
}
