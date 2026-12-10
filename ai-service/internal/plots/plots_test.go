package plots

import (
	"errors"
	"testing"
)

func TestParseStatus_AcceptsKnownRefusesOthers(t *testing.T) {
	// Arrange
	cases := map[string]bool{"available": true, "reserved": true, "sold": true, "not_for_sale": true, "": false, "Sold": false, "free": false}

	for in, ok := range cases {
		// Act
		got, err := ParseStatus(in)

		// Assert
		if ok && (err != nil || string(got) != in) {
			t.Errorf("%q: got %q, %v", in, got, err)
		}
		if !ok && !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: want ErrInvalid, got %q, %v", in, got, err)
		}
	}
}

func TestValidatePlot(t *testing.T) {
	// Arrange
	good := Plot{ProjectID: 1, Number: "A-01", Phase: "116", SizeSqWah: 100, PriceBaht: 390000, Status: StatusAvailable}
	cases := []struct {
		name string
		edit func(p *Plot)
		ok   bool
	}{
		{"good", func(*Plot) {}, true},
		{"zero price is allowed", func(p *Plot) { p.PriceBaht = 0 }, true},
		{"no project", func(p *Plot) { p.ProjectID = 0 }, false},
		{"no number", func(p *Plot) { p.Number = "  " }, false},
		{"number too long", func(p *Plot) { p.Number = string(make([]byte, 51)) }, false},
		{"phase too long", func(p *Plot) { p.Phase = string(make([]byte, 51)) }, false},
		{"no size", func(p *Plot) { p.SizeSqWah = 0 }, false},
		{"negative price", func(p *Plot) { p.PriceBaht = -1 }, false},
		{"unknown status", func(p *Plot) { p.Status = "free" }, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := good
			tc.edit(&p)

			// Act
			err := validatePlot(p)

			// Assert
			if tc.ok != (err == nil) || (err != nil && !errors.Is(err, ErrInvalid)) {
				t.Fatalf("ok %v, err %v", tc.ok, err)
			}
		})
	}
}

func TestPricePerSqWah_RoundsToWholeBaht(t *testing.T) {
	// Arrange
	p := Plot{SizeSqWah: 3, PriceBaht: 1000}

	// Act
	got := p.PricePerSqWah()

	// Assert
	if got != 333 {
		t.Fatalf("got %d", got)
	}
}
