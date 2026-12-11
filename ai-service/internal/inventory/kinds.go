package inventory

// Kinds and units: how a collection names its items, groups and sizes, in
// English and Thai. A kind is a preset for one type of business; the
// collection's own labels override its words. Issue: DEV-Johnstocker/chatwoot#1

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kind is the type of business a collection belongs to.
type Kind string

// Kinds, in the order the page offers them.
const (
	KindLand      Kind = "land"
	KindHouse     Kind = "house"
	KindCondo     Kind = "condo"
	KindCar       Kind = "car"
	KindEquipment Kind = "equipment"
	KindSpace     Kind = "space"
	KindOther     Kind = "other"
)

// Kinds lists every kind in page order.
var Kinds = []Kind{KindLand, KindHouse, KindCondo, KindCar, KindEquipment, KindSpace, KindOther}

// ParseKind accepts only the exact stored names.
func ParseKind(s string) (Kind, error) {
	for _, k := range Kinds {
		if string(k) == s {
			return k, nil
		}
	}
	return "", fmt.Errorf("%w: kind %q", ErrInvalid, s)
}

// Unit is what an item's size is measured in.
type Unit string

// Units; UnitNone means items have no size.
const (
	UnitNone  Unit = ""
	UnitSqWah Unit = "sq_wah"
	UnitSqm   Unit = "sqm"
	UnitRai   Unit = "rai"
	UnitKm    Unit = "km"
	UnitHours Unit = "hours"
)

// Units lists every unit in page order, no size last.
var Units = []Unit{UnitSqWah, UnitSqm, UnitRai, UnitKm, UnitHours, UnitNone}

// ParseUnit accepts only the exact stored names ("" is no size).
func ParseUnit(s string) (Unit, error) {
	for _, u := range Units {
		if string(u) == s {
			return u, nil
		}
	}
	return "", fmt.Errorf("%w: size unit %q", ErrInvalid, s)
}

// Text is one phrase in English and Thai.
type Text struct{ EN, TH string }

// In picks the language: "th" gives Thai, anything else English.
func (t Text) In(lang string) string {
	if lang == "th" {
		return t.TH
	}
	return t.EN
}

// Noun is a counted thing: its English singular and plural, its Thai noun
// and the Thai word used when counting it (รถ is counted in คัน).
type Noun struct {
	One, Many    string // English
	Thai, Counts string // Thai noun and classifier
}

// Name is the noun for one thing: "Plot", "แปลง".
func (n Noun) Name(lang string) string {
	if lang == "th" {
		return n.Thai
	}
	return n.One
}

// Count is the word after a number: "plots" / "แปลง", "cars" / "คัน".
func (n Noun) Count(lang string) string {
	if lang == "th" {
		return n.Counts
	}
	return strings.ToLower(n.Many)
}

// Plural is the heading for many: "Plots", "แปลง".
func (n Noun) Plural(lang string) string {
	if lang == "th" {
		return n.Thai
	}
	return n.Many
}

// preset is a kind's words and default size unit.
type preset struct {
	Label      Text // the kind itself, for the picker
	Collection Text // a land project, a car branch
	Item       Noun
	Group      Text
	Sold       Text // the word for "sold" (rental spaces are rented)
	Unit       Unit
}

var presets = map[Kind]preset{
	KindLand: {Text{"Land plots", "ที่ดินจัดสรร"}, Text{"Project", "โครงการ"},
		Noun{"Plot", "Plots", "แปลง", "แปลง"}, Text{"Phase", "เฟส"}, Text{"Sold", "ขายแล้ว"}, UnitSqWah},
	KindHouse: {Text{"Houses", "บ้าน"}, Text{"Project", "โครงการ"},
		Noun{"House", "Houses", "บ้าน", "หลัง"}, Text{"Zone", "โซน"}, Text{"Sold", "ขายแล้ว"}, UnitSqWah},
	KindCondo: {Text{"Condo units", "ห้องชุด"}, Text{"Building", "อาคาร"},
		Noun{"Unit", "Units", "ห้อง", "ห้อง"}, Text{"Floor", "ชั้น"}, Text{"Sold", "ขายแล้ว"}, UnitSqm},
	KindCar: {Text{"Used cars", "รถมือสอง"}, Text{"Branch", "สาขา"},
		Noun{"Car", "Cars", "รถ", "คัน"}, Text{"Model", "รุ่น"}, Text{"Sold", "ขายแล้ว"}, UnitKm},
	KindEquipment: {Text{"Machines and equipment", "เครื่องจักรและอุปกรณ์"}, Text{"Catalog", "แคตตาล็อก"},
		Noun{"Machine", "Machines", "เครื่อง", "เครื่อง"}, Text{"Type", "ประเภท"}, Text{"Sold", "ขายแล้ว"}, UnitHours},
	KindSpace: {Text{"Rental spaces", "พื้นที่ให้เช่า"}, Text{"Building", "อาคาร"},
		Noun{"Space", "Spaces", "พื้นที่เช่า", "ยูนิต"}, Text{"Floor", "ชั้น"}, Text{"Rented", "เช่าแล้ว"}, UnitSqm},
	KindOther: {Text{"Something else", "อื่น ๆ"}, Text{"Collection", "กลุ่มสินค้า"},
		Noun{"Item", "Items", "สินค้า", "รายการ"}, Text{"Category", "หมวด"}, Text{"Sold", "ขายแล้ว"}, UnitNone},
}

// KindLabel names a kind for the picker.
func KindLabel(k Kind) Text { return presetOf(k).Label }

// DefaultUnit is the size unit a new collection of kind k starts with.
func DefaultUnit(k Kind) Unit { return presetOf(k).Unit }

func presetOf(k Kind) preset {
	if p, ok := presets[k]; ok {
		return p
	}
	return presets[KindOther]
}

// unitWords: the short unit, the size column heading, and whether a price
// per unit means something (it does for land area, not for mileage).
var unitWords = map[Unit]struct {
	Short, Heading Text
	PerUnit        bool
}{
	UnitSqWah: {Text{"sq. wah", "ตร.ว."}, Text{"Size (sq. wah)", "ขนาด (ตร.ว.)"}, true},
	UnitSqm:   {Text{"m²", "ตร.ม."}, Text{"Size (m²)", "ขนาด (ตร.ม.)"}, true},
	UnitRai:   {Text{"rai", "ไร่"}, Text{"Size (rai)", "ขนาด (ไร่)"}, true},
	UnitKm:    {Text{"km", "กม."}, Text{"Mileage (km)", "เลขไมล์ (กม.)"}, false},
	UnitHours: {Text{"hours", "ชม."}, Text{"Hours used", "ชั่วโมงใช้งาน"}, false},
	UnitNone:  {Text{"no size", "ไม่มีขนาด"}, Text{"", ""}, false},
}

// UnitLabel names a unit for the picker.
func UnitLabel(u Unit) Text { return unitWords[u].Short }

// Words is how a collection names things on a page and in the bot's replies.
type Words struct {
	Collection Text
	Item       Noun
	Group      Text
	Sold       Text
	Unit       Unit
	SizeHead   Text // "" when items have no size
	UnitShort  Text
	PerUnit    bool // a price per size unit is shown
}

// Words gives the collection's words: its kind's, with its own labels on top.
// An own label is the business's word, used as typed in both languages.
func (c Collection) Words() Words {
	p := presetOf(c.Kind)
	w := Words{Collection: p.Collection, Item: p.Item, Group: p.Group, Sold: p.Sold, Unit: c.SizeUnit}
	if l := strings.TrimSpace(c.ItemLabel); l != "" {
		w.Item = Noun{One: l, Many: plural(l), Thai: l, Counts: "รายการ"}
	}
	if l := strings.TrimSpace(c.GroupLabel); l != "" {
		w.Group = Text{l, l}
	}
	u := unitWords[c.SizeUnit]
	w.SizeHead, w.UnitShort, w.PerUnit = u.Heading, u.Short, u.PerUnit
	return w
}

// StatusLabel names a status in the collection's words.
func (w Words) StatusLabel(st Status, lang string) string {
	switch st {
	case StatusAvailable:
		return Text{"Available", "ว่าง"}.In(lang)
	case StatusReserved:
		return Text{"Reserved", "จองแล้ว"}.In(lang)
	case StatusSold:
		return w.Sold.In(lang)
	case StatusNotForSale:
		return Text{"Not for sale", "ไม่เปิดขาย"}.In(lang)
	}
	return string(st)
}

// plural makes a simple English plural for a business's own word: "Lot" →
// "Lots", "Bus" → "Buses", "Property" → "Properties". A word that is not
// Latin letters (Thai) stays as it is.
func plural(s string) string {
	last, _ := utf8.DecodeLastRuneInString(s)
	if last > unicode.MaxASCII || !unicode.IsLetter(last) {
		return s
	}
	lower := strings.ToLower(s)
	switch {
	case strings.HasSuffix(lower, "s"), strings.HasSuffix(lower, "x"), strings.HasSuffix(lower, "ch"), strings.HasSuffix(lower, "sh"):
		return s + "es"
	case strings.HasSuffix(lower, "y") && len(lower) > 1 && !strings.ContainsRune("aeiou", rune(lower[len(lower)-2])):
		return s[:len(s)-1] + "ies"
	}
	return s + "s"
}
