package inventory

import (
	"errors"
	"strings"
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

func TestValidateItem(t *testing.T) {
	// Arrange
	good := Item{CollectionID: 1, Code: "A-01", Group: "116", Size: 100, PriceBaht: 390000, Status: StatusAvailable,
		Details: []Detail{{"Facing", "North"}}}
	cases := []struct {
		name  string
		edit  func(it *Item)
		sized bool
		ok    bool
	}{
		{"good", func(*Item) {}, true, true},
		{"zero price is allowed", func(it *Item) { it.PriceBaht = 0 }, true, true},
		{"no size without a unit", func(it *Item) { it.Size = 0 }, false, true},
		{"no collection", func(it *Item) { it.CollectionID = 0 }, true, false},
		{"no code", func(it *Item) { it.Code = "  " }, true, false},
		{"code too long", func(it *Item) { it.Code = strings.Repeat("x", 51) }, true, false},
		{"group too long", func(it *Item) { it.Group = strings.Repeat("x", 51) }, true, false},
		{"no size with a unit", func(it *Item) { it.Size = 0 }, true, false},
		{"size without a unit", func(*Item) {}, false, false},
		{"size too large", func(it *Item) { it.Size = 1e9 }, true, false},
		{"size below two decimals", func(it *Item) { it.Size = 0.004 }, true, false},
		{"negative price", func(it *Item) { it.PriceBaht = -1 }, true, false},
		{"unknown status", func(it *Item) { it.Status = "free" }, true, false},
		{"empty detail", func(it *Item) { it.Details = []Detail{{"Facing", ""}} }, true, false},
		{"detail too long", func(it *Item) { it.Details = []Detail{{"Facing", strings.Repeat("x", MaxDetailText+1)}} }, true, false},
		{"too many details", func(it *Item) { it.Details = make([]Detail, MaxDetails+1) }, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			it := good
			tc.edit(&it)

			// Act
			err := validateItem(it, tc.sized)

			// Assert
			if tc.ok != (err == nil) || (err != nil && !errors.Is(err, ErrInvalid)) {
				t.Fatalf("ok %v, err %v", tc.ok, err)
			}
		})
	}
}

func TestCleanCollection(t *testing.T) {
	// Arrange
	cases := []struct {
		name string
		in   Collection
		ok   bool
	}{
		{"good", Collection{Name: " Hill ", Kind: KindLand, SizeUnit: UnitSqWah}, true},
		{"no kind is other", Collection{Name: "Shop"}, true},
		{"no name", Collection{Name: " ", Kind: KindLand}, false},
		{"unknown kind", Collection{Name: "x", Kind: "boat"}, false},
		{"unknown unit", Collection{Name: "x", Kind: KindLand, SizeUnit: "acre"}, false},
		{"label too long", Collection{Name: "x", ItemLabel: strings.Repeat("x", 31)}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got, err := cleanCollection(tc.in)

			// Assert
			if tc.ok != (err == nil) || (err != nil && !errors.Is(err, ErrInvalid)) {
				t.Fatalf("ok %v, err %v", tc.ok, err)
			}
			if tc.ok && (got.Kind == "" || got.Name != strings.TrimSpace(tc.in.Name)) {
				t.Fatalf("cleaned %+v", got)
			}
		})
	}
}

func TestPricePerUnit_RoundsToWholeBahtAndZeroWithoutSize(t *testing.T) {
	// Arrange
	sized, unsized := Item{Size: 3, PriceBaht: 1000}, Item{PriceBaht: 1000}

	// Act and Assert
	if got := sized.PricePerUnit(); got != 333 {
		t.Fatalf("sized: got %d", got)
	}
	if got := unsized.PricePerUnit(); got != 0 {
		t.Fatalf("unsized: got %d", got)
	}
}

func TestWords_KindPresetsInBothLanguages(t *testing.T) {
	// Arrange
	land := Collection{Kind: KindLand, SizeUnit: UnitSqWah}
	cars := Collection{Kind: KindCar, SizeUnit: UnitKm}
	space := Collection{Kind: KindSpace, SizeUnit: UnitSqm}

	// Act
	lw, cw, sw := land.Words(), cars.Words(), space.Words()

	// Assert
	if lw.Item.Name("en") != "Plot" || lw.Item.Count("th") != "แปลง" || lw.Group.In("th") != "เฟส" || !lw.PerUnit || lw.SizeHead.In("th") != "ขนาด (ตร.ว.)" {
		t.Fatalf("land words %+v", lw)
	}
	if cw.Item.Name("th") != "รถ" || cw.Item.Count("th") != "คัน" || cw.Item.Count("en") != "cars" || cw.PerUnit || cw.SizeHead.In("en") != "Mileage (km)" {
		t.Fatalf("car words %+v", cw)
	}
	if sw.StatusLabel(StatusSold, "en") != "Rented" || sw.StatusLabel(StatusSold, "th") != "เช่าแล้ว" || lw.StatusLabel(StatusSold, "en") != "Sold" {
		t.Fatalf("sold words: space %q land %q", sw.StatusLabel(StatusSold, "en"), lw.StatusLabel(StatusSold, "en"))
	}
	for _, k := range Kinds {
		p := presetOf(k)
		if p.Label.EN == "" || p.Label.TH == "" || p.Item.One == "" || p.Item.Counts == "" || p.Group.TH == "" || p.Collection.TH == "" {
			t.Errorf("kind %s has a missing word: %+v", k, p)
		}
	}
}

func TestWords_OwnLabelsOverrideTheKind(t *testing.T) {
	// Arrange
	c := Collection{Kind: KindSpace, ItemLabel: "Booth", GroupLabel: "Hall"}

	// Act
	w := c.Words()

	// Assert
	if w.Item.Name("en") != "Booth" || w.Item.Name("th") != "Booth" || w.Item.Count("en") != "booths" || w.Item.Count("th") != "รายการ" || w.Group.In("th") != "Hall" {
		t.Fatalf("words %+v", w)
	}
	if w.SizeHead.EN != "" || w.PerUnit {
		t.Fatalf("no unit should give no size heading: %+v", w)
	}
}

func TestPlural(t *testing.T) {
	cases := map[string]string{"Lot": "Lots", "Bus": "Buses", "Property": "Properties", "Day": "Days", "Box": "Boxes", "ล็อก": "ล็อก", "Stall 2": "Stall 2"}
	for in, want := range cases {
		// Act
		got := plural(in)

		// Assert
		if got != want {
			t.Errorf("plural(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckPerson_RefusesTheSharedPassword(t *testing.T) {
	// Arrange, Act and Assert
	for _, who := range []string{SharedActor, " ADMIN PASSWORD "} {
		if !errors.Is(checkPerson(who), ErrNoPerson) {
			t.Errorf("%q accepted as a person", who)
		}
	}
	if err := checkPerson("owner@example.com"); err != nil {
		t.Fatalf("named person refused: %v", err)
	}
}
