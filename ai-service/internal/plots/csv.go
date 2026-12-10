package plots

// Reading a client's plot list from a CSV file (the first load of a project,
// design "Plots & Prices": "imported once from a CSV the client sends").
// The file is checked row by row before anything is saved, so the page can
// show what would be added and what is wrong. Issue: DEV-Johnstocker/chatwoot#1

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

// Import limits: a project's whole plot list fits well inside them.
const (
	MaxImportBytes = 512 << 10
	MaxImportRows  = 2000
)

// Errors that refuse the whole file.
var (
	ErrCSVEmpty    = errors.New("plots: the file has no plots")
	ErrCSVTooBig   = fmt.Errorf("plots: the file is larger than %d KB", MaxImportBytes>>10)
	ErrCSVTooMany  = fmt.Errorf("plots: the file has more than %d plots", MaxImportRows)
	ErrCSVBroken   = errors.New("plots: the file is not a readable CSV")
	ErrCSVEncoding = errors.New("plots: the file is not UTF-8 text")
)

// MissingColumnsError names the required columns the header lacks.
type MissingColumnsError struct{ Columns []string }

func (e *MissingColumnsError) Error() string {
	return "plots: the file has no column for " + strings.Join(e.Columns, ", ")
}

// Problem is why one row cannot be imported.
type Problem string

// Row problems.
const (
	ProblemNumber    Problem = "number"    // no plot number, or too long
	ProblemPhase     Problem = "phase"     // phase too long
	ProblemSize      Problem = "size"      // not a size above 0
	ProblemPrice     Problem = "price"     // not a whole, non-negative baht amount
	ProblemStatus    Problem = "status"    // not a known status
	ProblemDuplicate Problem = "duplicate" // the same plot number earlier in the file
)

// RowProblem is a row that will not be imported.
type RowProblem struct {
	Line    int // line in the file, counting the header as 1
	Number  string
	Problem Problem
	Value   string // the cell that is wrong, cut to a short length
}

// Sheet is a checked file: the plots it would add and the rows it would skip.
type Sheet struct {
	Plots    []Plot // ProjectID unset; Status always set
	Lines    []int  // file line of each plot
	Problems []RowProblem
}

// Column names a header may use, compared after foldHeader. Thai names
// follow how Thai land sellers usually title their price sheets.
var headerNames = map[string]string{
	"number": "number", "plot": "number", "plotno": "number", "plotnumber": "number", "no": "number", "unit": "number",
	"แปลง": "number", "แปลงที่": "number", "เลขแปลง": "number", "หมายเลขแปลง": "number", "เลขที่แปลง": "number",
	"phase": "phase", "zone": "phase", "เฟส": "phase", "โซน": "phase",
	"size": "size", "sizesqwah": "size", "sqwah": "size", "area": "size",
	"ขนาด": "size", "ขนาดตรว": "size", "ตรว": "size", "ตารางวา": "size", "เนื้อที่": "size", "เนื้อที่ตรว": "size",
	"price": "price", "pricebaht": "price", "ราคา": "price", "ราคาบาท": "price", "ราคาขาย": "price",
	"status": "status", "สถานะ": "status",
}

// statusNames maps the words people write in a status column.
var statusNames = map[string]Status{
	"": StatusAvailable, "available": StatusAvailable, "free": StatusAvailable, "forsale": StatusAvailable,
	"ว่าง": StatusAvailable, "ว่างอยู่": StatusAvailable, "พร้อมขาย": StatusAvailable,
	"reserved": StatusReserved, "booked": StatusReserved, "จอง": StatusReserved, "จองแล้ว": StatusReserved, "ติดจอง": StatusReserved,
	"sold": StatusSold, "ขายแล้ว": StatusSold, "ขาย": StatusSold,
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

// ParseCSV checks a plot list. Columns: plot number, size and price are
// required; phase and status are optional (no status means available).
// Rows with a problem are listed, not imported; the rest are returned.
func ParseCSV(data []byte) (Sheet, error) {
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
	cols, err := columns(head)
	if err != nil {
		return Sheet{}, err
	}
	var sh Sheet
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
		if len(sh.Plots)+len(sh.Problems) >= MaxImportRows {
			return Sheet{}, ErrCSVTooMany
		}
		pl, prob := parseRow(rec, cols)
		key := strings.ToLower(pl.Number)
		if prob == nil && seen[key] {
			prob = &RowProblem{Problem: ProblemDuplicate, Value: pl.Number}
		}
		if prob != nil {
			prob.Line, prob.Number = line, short(pl.Number)
			sh.Problems = append(sh.Problems, *prob)
			continue
		}
		seen[key] = true
		sh.Plots = append(sh.Plots, pl)
		sh.Lines = append(sh.Lines, line)
	}
	if len(sh.Plots)+len(sh.Problems) == 0 {
		return Sheet{}, ErrCSVEmpty
	}
	return sh, nil
}

// columns finds each known column's position; the first match wins.
func columns(head []string) (map[string]int, error) {
	cols := map[string]int{}
	for i, h := range head {
		if name, ok := headerNames[foldHeader(h)]; ok {
			if _, dup := cols[name]; !dup {
				cols[name] = i
			}
		}
	}
	var missing []string
	for _, need := range []string{"number", "size", "price"} {
		if _, ok := cols[need]; !ok {
			missing = append(missing, need)
		}
	}
	if missing != nil {
		return nil, &MissingColumnsError{Columns: missing}
	}
	return cols, nil
}

func blank(rec []string) bool {
	for _, c := range rec {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

func cell(rec []string, cols map[string]int, name string) string {
	i, ok := cols[name]
	if !ok || i >= len(rec) {
		return ""
	}
	return strings.TrimSpace(rec[i])
}

// parseRow reads one row; a non-nil problem means it is skipped.
func parseRow(rec []string, cols map[string]int) (Plot, *RowProblem) {
	pl := Plot{Number: cell(rec, cols, "number"), Phase: cell(rec, cols, "phase")}
	if n := utf8.RuneCountInString(pl.Number); n == 0 || n > maxNumber {
		return pl, &RowProblem{Problem: ProblemNumber, Value: short(pl.Number)}
	}
	if utf8.RuneCountInString(pl.Phase) > maxPhase {
		return pl, &RowProblem{Problem: ProblemPhase, Value: short(pl.Phase)}
	}
	raw := cell(rec, cols, "size")
	size, err := ParseSize(raw)
	if err != nil {
		return pl, &RowProblem{Problem: ProblemSize, Value: short(raw)}
	}
	pl.SizeSqWah = size
	raw = cell(rec, cols, "price")
	price, err := ParseBaht(raw)
	if err != nil {
		return pl, &RowProblem{Problem: ProblemPrice, Value: short(raw)}
	}
	pl.PriceBaht = price
	raw = cell(rec, cols, "status")
	st, ok := statusNames[foldHeader(raw)]
	if !ok {
		return pl, &RowProblem{Problem: ProblemStatus, Value: short(raw)}
	}
	pl.Status = st
	return pl, nil
}

// short cuts a cell for showing on the page.
func short(s string) string {
	if utf8.RuneCountInString(s) <= 40 {
		return s
	}
	return string([]rune(s)[:39]) + "…"
}

// stripAmount drops thousands separators, spaces and a unit word.
func stripAmount(s string, units ...string) string {
	s = strings.TrimSpace(s)
	for _, u := range units {
		s = strings.TrimSpace(strings.TrimSuffix(s, u))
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

// ParseSize reads a size in square wah above 0, such as "52.5" or "60 ตร.ว.".
func ParseSize(s string) (float64, error) {
	s = stripAmount(s, "ตร.ว.", "ตร.ว", "ตารางวา", "sq.wah", "sqwah")
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || !(f > 0) || f >= 1e7 {
		return 0, invalid("size must be a number above 0")
	}
	return f, nil
}
