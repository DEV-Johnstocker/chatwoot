package inventory

// Reading a business's item list from a CSV file (the first load of a
// collection, design "Plots & Prices": "imported once from a CSV the client
// sends"). The file is checked row by row before anything is saved, so the
// page can show what would be added and what is wrong. Columns the importer
// does not know become the item's details (facing, year, colour), in file
// order. Issue: DEV-Johnstocker/chatwoot#1

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Import limits: a collection's whole item list fits well inside them.
const (
	MaxImportBytes = 512 << 10
	MaxImportRows  = 2000
)

// Errors that refuse the whole file.
var (
	ErrCSVEmpty    = errors.New("inventory: the file has no items")
	ErrCSVTooBig   = fmt.Errorf("inventory: the file is larger than %d KB", MaxImportBytes>>10)
	ErrCSVTooMany  = fmt.Errorf("inventory: the file has more than %d items", MaxImportRows)
	ErrCSVBroken   = errors.New("inventory: the file is not a readable CSV")
	ErrCSVEncoding = errors.New("inventory: the file is not UTF-8 text")
)

// MissingColumnsError names the required columns the header lacks: "code",
// "size" or "price".
type MissingColumnsError struct{ Columns []string }

func (e *MissingColumnsError) Error() string {
	return "inventory: the file has no column for " + strings.Join(e.Columns, ", ")
}

// Problem is why one row cannot be imported.
type Problem string

// Row problems.
const (
	ProblemCode      Problem = "code"      // no code, or too long
	ProblemGroup     Problem = "group"     // group too long
	ProblemSize      Problem = "size"      // not a size above 0
	ProblemPrice     Problem = "price"     // not a whole, non-negative baht amount
	ProblemStatus    Problem = "status"    // not a known status
	ProblemDetail    Problem = "detail"    // a detail longer than MaxDetailText
	ProblemDuplicate Problem = "duplicate" // the same code earlier in the file
)

// RowProblem is a row that will not be imported.
type RowProblem struct {
	Line    int // line in the file, counting the header as 1
	Code    string
	Problem Problem
	Column  string // the detail column, for ProblemDetail
	Value   string // the cell that is wrong, cut to a short length
}

// Sheet is a checked file: the items it would add and the rows it would skip.
type Sheet struct {
	Items    []Item // CollectionID unset; Status always set
	Lines    []int  // file line of each item
	Problems []RowProblem
	Details  []string // column names kept as details, in file order
	Ignored  []string // columns left out: beyond MaxDetails, or a name too long
}

// Column names a header may use, compared after foldHeader. Thai names follow
// how Thai sellers usually title their price sheets.
var headerNames = map[string]string{
	"code": "code", "number": "code", "no": "code", "itemcode": "code", "sku": "code", "stockno": "code", "lot": "code",
	"plot": "code", "plotno": "code", "plotnumber": "code", "unit": "code", "unitno": "code", "room": "code", "roomno": "code",
	"houseno": "code", "plate": "code", "licenseplate": "code",
	"รหัส": "code", "เลขที่": "code", "หมายเลข": "code", "แปลง": "code", "แปลงที่": "code", "เลขแปลง": "code",
	"หมายเลขแปลง": "code", "เลขที่แปลง": "code", "เลขห้อง": "code", "บ้านเลขที่": "code", "ทะเบียน": "code", "ทะเบียนรถ": "code", "ล็อก": "code",
	"group": "group", "phase": "group", "zone": "group", "floor": "group", "model": "group", "type": "group", "category": "group", "building": "group",
	"เฟส": "group", "โซน": "group", "ชั้น": "group", "รุ่น": "group", "ประเภท": "group", "หมวด": "group", "หมวดหมู่": "group", "กลุ่ม": "group", "อาคาร": "group", "ตึก": "group",
	"size": "size", "area": "size", "sizesqwah": "size", "sqwah": "size", "sizem": "size", "sqm": "size", "m2": "size", "sizerai": "size", "rai": "size",
	"mileage": "size", "mileagekm": "size", "km": "size", "odometer": "size", "hours": "size", "hoursused": "size",
	"ขนาด": "size", "ขนาดตรว": "size", "ตรว": "size", "ตารางวา": "size", "เนื้อที่": "size", "เนื้อที่ตรว": "size", "พื้นที่": "size",
	"ขนาดตรม": "size", "ตรม": "size", "ตารางเมตร": "size", "ขนาดไร่": "size", "ไร่": "size",
	"เลขไมล์": "size", "เลขไมล์กม": "size", "กม": "size", "กิโลเมตร": "size", "ชั่วโมง": "size", "ชั่วโมงใช้งาน": "size",
	"price": "price", "pricebaht": "price", "ราคา": "price", "ราคาบาท": "price", "ราคาขาย": "price",
	"status": "status", "สถานะ": "status",
}

// statusNames maps the words people write in a status column.
var statusNames = map[string]Status{
	"": StatusAvailable, "available": StatusAvailable, "free": StatusAvailable, "forsale": StatusAvailable, "forrent": StatusAvailable,
	"ว่าง": StatusAvailable, "ว่างอยู่": StatusAvailable, "พร้อมขาย": StatusAvailable, "พร้อมเช่า": StatusAvailable,
	"reserved": StatusReserved, "booked": StatusReserved, "จอง": StatusReserved, "จองแล้ว": StatusReserved, "ติดจอง": StatusReserved,
	"sold": StatusSold, "rented": StatusSold, "ขายแล้ว": StatusSold, "ขาย": StatusSold, "เช่าแล้ว": StatusSold, "ปล่อยเช่าแล้ว": StatusSold,
	"notforsale": StatusNotForSale, "ไม่ขาย": StatusNotForSale, "งดขาย": StatusNotForSale, "ไม่เปิดขาย": StatusNotForSale,
}

// foldHeader keeps letters (with Thai vowel and tone marks) and digits,
// lower-cased: "Size (sq. wah)" → "sizesqwah", "ขนาด (ตร.ว.)" → "ขนาดตรว".
func foldHeader(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ParseCSV checks an item list for collection c. Columns: code and price are
// required, and size too when c has a size unit; group and status are
// optional (no status means available). Any other named column becomes a
// detail. Rows with a problem are listed, not imported; the rest are returned.
func ParseCSV(data []byte, c Collection) (Sheet, error) {
	if len(data) > MaxImportBytes {
		return Sheet{}, ErrCSVTooBig
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(data) {
		return Sheet{}, ErrCSVEncoding
	}
	rd := csv.NewReader(bytes.NewReader(data))
	rd.FieldsPerRecord = -1
	rd.TrimLeadingSpace = true
	head, err := rd.Read()
	if errors.Is(err, io.EOF) {
		return Sheet{}, ErrCSVEmpty
	}
	if err != nil {
		return Sheet{}, ErrCSVBroken
	}
	sized := c.SizeUnit != UnitNone
	lay, err := layout(head, c, sized)
	if err != nil {
		return Sheet{}, err
	}
	sh := Sheet{Ignored: lay.ignored}
	for _, d := range lay.details {
		sh.Details = append(sh.Details, d.name)
	}
	seen := map[string]bool{}
	for {
		rec, err := rd.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Sheet{}, ErrCSVBroken
		}
		if blank(rec) {
			continue
		}
		line, _ := rd.FieldPos(0) // the file's own line: the reader skips empty lines
		if len(sh.Items)+len(sh.Problems) >= MaxImportRows {
			return Sheet{}, ErrCSVTooMany
		}
		it, prob := parseRow(rec, lay, sized)
		key := strings.ToLower(it.Code)
		if prob == nil && seen[key] {
			prob = &RowProblem{Problem: ProblemDuplicate, Value: it.Code}
		}
		if prob != nil {
			prob.Line, prob.Code = line, short(it.Code)
			sh.Problems = append(sh.Problems, *prob)
			continue
		}
		seen[key] = true
		sh.Items = append(sh.Items, it)
		sh.Lines = append(sh.Lines, line)
	}
	if len(sh.Items)+len(sh.Problems) == 0 {
		return Sheet{}, ErrCSVEmpty
	}
	return sh, nil
}

type detailCol struct {
	name string
	at   int
}

// sheetLayout is where each column of the file goes.
type sheetLayout struct {
	cols    map[string]int // code, group, size, price, status
	details []detailCol
	ignored []string
}

// names is the header map plus the collection's own words: a car branch's
// file may title its code column "Car" or "รถ".
func names(c Collection) map[string]string {
	w := c.Words()
	out := make(map[string]string, len(headerNames)+6)
	for _, pair := range [][2]string{
		{w.Item.One, "code"}, {w.Item.Thai, "code"}, {c.ItemLabel, "code"},
		{w.Group.EN, "group"}, {w.Group.TH, "group"}, {c.GroupLabel, "group"},
	} {
		if k := foldHeader(pair[0]); k != "" {
			out[k] = pair[1]
		}
	}
	for k, v := range headerNames { // the fixed names win over a word that clashes
		out[k] = v
	}
	return out
}

// layout finds each known column's position (the first match wins) and turns
// every other named column into a detail. Without a size unit a size column
// is a detail too.
func layout(head []string, c Collection, sized bool) (sheetLayout, error) {
	known := names(c)
	lay := sheetLayout{cols: map[string]int{}}
	for i, h := range head {
		h = strings.TrimSpace(h)
		name, ok := known[foldHeader(h)]
		if ok && !(name == "size" && !sized) {
			if _, dup := lay.cols[name]; !dup {
				lay.cols[name] = i
				continue
			}
		}
		switch {
		case h == "":
			// a column with no name is left out
		case utf8.RuneCountInString(h) > MaxDetailName || len(lay.details) == MaxDetails:
			lay.ignored = append(lay.ignored, short(h))
		default:
			lay.details = append(lay.details, detailCol{name: h, at: i})
		}
	}
	need := []string{"code", "price"}
	if sized {
		need = []string{"code", "size", "price"}
	}
	var missing []string
	for _, n := range need {
		if _, ok := lay.cols[n]; !ok {
			missing = append(missing, n)
		}
	}
	if missing != nil {
		return sheetLayout{}, &MissingColumnsError{Columns: missing}
	}
	return lay, nil
}

func blank(rec []string) bool {
	for _, c := range rec {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

func at(rec []string, i int) string {
	if i < 0 || i >= len(rec) {
		return ""
	}
	return strings.TrimSpace(rec[i])
}

func cell(rec []string, cols map[string]int, name string) string {
	i, ok := cols[name]
	if !ok {
		return ""
	}
	return at(rec, i)
}

// parseRow reads one row; a non-nil problem means it is skipped.
func parseRow(rec []string, lay sheetLayout, sized bool) (Item, *RowProblem) {
	it := Item{Code: cell(rec, lay.cols, "code"), Group: cell(rec, lay.cols, "group")}
	if n := utf8.RuneCountInString(it.Code); n == 0 || n > maxCode {
		return it, &RowProblem{Problem: ProblemCode, Value: short(it.Code)}
	}
	if utf8.RuneCountInString(it.Group) > maxGroup {
		return it, &RowProblem{Problem: ProblemGroup, Value: short(it.Group)}
	}
	if sized {
		raw := cell(rec, lay.cols, "size")
		size, err := ParseSize(raw)
		if err != nil {
			return it, &RowProblem{Problem: ProblemSize, Value: short(raw)}
		}
		it.Size = size
	}
	raw := cell(rec, lay.cols, "price")
	price, err := ParseBaht(raw)
	if err != nil {
		return it, &RowProblem{Problem: ProblemPrice, Value: short(raw)}
	}
	it.PriceBaht = price
	raw = cell(rec, lay.cols, "status")
	st, ok := statusNames[foldHeader(raw)]
	if !ok {
		return it, &RowProblem{Problem: ProblemStatus, Value: short(raw)}
	}
	it.Status = st
	for _, d := range lay.details {
		v := at(rec, d.at)
		if v == "" {
			continue
		}
		if utf8.RuneCountInString(v) > MaxDetailText {
			return it, &RowProblem{Problem: ProblemDetail, Column: d.name, Value: short(v)}
		}
		it.Details = append(it.Details, Detail{Name: d.name, Value: v})
	}
	return it, nil
}

// short cuts a cell for showing on the page.
func short(s string) string {
	if utf8.RuneCountInString(s) <= 40 {
		return s
	}
	return string([]rune(s)[:39]) + "…"
}

// stripAmount drops thousands separators, spaces and one unit word.
func stripAmount(s string, units ...string) string {
	s = strings.TrimSpace(s)
	for _, u := range units {
		if t, ok := strings.CutSuffix(s, u); ok {
			s = strings.TrimSpace(t)
			break
		}
	}
	return strings.NewReplacer(",", "", " ", "", " ", "").Replace(s)
}

// ParseBaht reads a whole, non-negative baht amount such as "1,250,000",
// "฿1250000" or "1250000.00". Satang are refused: prices are whole baht.
func ParseBaht(s string) (int64, error) {
	s = strings.TrimPrefix(stripAmount(s, "บาท", "baht", "THB"), "฿")
	if whole, frac, ok := strings.Cut(s, "."); ok {
		if strings.Trim(frac, "0") != "" {
			return 0, invalid("price must be whole baht")
		}
		s = whole
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 || n > 1e12 {
		return 0, invalid("price must be a whole number of baht")
	}
	return n, nil
}

// sizeUnits are unit words a size cell may end with, longest first.
var sizeUnits = []string{
	"ตารางวา", "ตารางเมตร", "ตร.ว.", "ตร.ว", "ตร.ม.", "ตร.ม", "sq.wah", "sqwah", "sqm", "m²", "m2", "ไร่", "rai",
	"กิโลเมตร", "กม.", "กม", "km", "ชั่วโมง", "ชม.", "ชม", "hours", "hrs",
}

// ParseSize reads a size above 0 in any unit, such as "52.5", "60 ตร.ว." or
// "85,000 km".
func ParseSize(s string) (float64, error) {
	s = stripAmount(s, sizeUnits...)
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || !(f >= minSize) || f >= maxSize {
		return 0, invalid("size must be a number above 0")
	}
	return f, nil
}
