package plots

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

func TestParseCSV_ReadsEnglishHeaders(t *testing.T) {
	// Arrange
	in := "Plot No,Phase,Size (sq. wah),Price,Status\nA-01,1,52.5,\"1,250,000\",available\nA-02,1,60,1400000,Reserved\n"

	// Act
	sh, err := ParseCSV([]byte(in))

	// Assert
	if err != nil || len(sh.Problems) != 0 || len(sh.Plots) != 2 {
		t.Fatalf("err %v problems %+v plots %+v", err, sh.Problems, sh.Plots)
	}
	got := sh.Plots[0]
	if got.Number != "A-01" || got.Phase != "1" || got.SizeSqWah != 52.5 || got.PriceBaht != 1250000 || got.Status != StatusAvailable {
		t.Fatalf("first plot %+v", got)
	}
	if sh.Plots[1].Status != StatusReserved || sh.Lines[1] != 3 {
		t.Fatalf("second plot %+v line %d", sh.Plots[1], sh.Lines[1])
	}
}

func TestParseCSV_ReadsThaiHeadersAndWords(t *testing.T) {
	// Arrange: a BOM, Thai column names and units, columns in another order.
	in := "\xef\xbb\xbfราคา (บาท),แปลงที่,ขนาด (ตร.ว.),เฟส,สถานะ\n" +
		"990000 บาท,115-07,50 ตร.ว.,115,ว่าง\n" +
		"฿1100000,115-08,55,115,จองแล้ว\n" +
		"1200000,116-01,58,116,ขายแล้ว\n" +
		"1300000,116-02,61,116,งดขาย\n"

	// Act
	sh, err := ParseCSV([]byte(in))

	// Assert
	if err != nil || len(sh.Problems) != 0 || len(sh.Plots) != 4 {
		t.Fatalf("err %v problems %+v plots %d", err, sh.Problems, len(sh.Plots))
	}
	want := []Status{StatusAvailable, StatusReserved, StatusSold, StatusNotForSale}
	for i, p := range sh.Plots {
		if p.Status != want[i] {
			t.Errorf("row %d status %q, want %q", i, p.Status, want[i])
		}
	}
	if sh.Plots[0].PriceBaht != 990000 || sh.Plots[0].SizeSqWah != 50 || sh.Plots[1].PriceBaht != 1100000 {
		t.Fatalf("amounts %+v %+v", sh.Plots[0], sh.Plots[1])
	}
}

func TestParseCSV_NoStatusColumnMeansAvailable(t *testing.T) {
	// Arrange
	in := "number,size,price\n1,50,900000\n"

	// Act
	sh, err := ParseCSV([]byte(in))

	// Assert
	if err != nil || len(sh.Plots) != 1 || sh.Plots[0].Status != StatusAvailable || sh.Plots[0].Phase != "" {
		t.Fatalf("err %v sheet %+v", err, sh)
	}
}

func TestParseCSV_ListsBadRowsAndKeepsTheRest(t *testing.T) {
	// Arrange
	in := "number,phase,size,price,status\n" +
		"1,A,50,900000,available\n" + // fine
		",A,50,900000,available\n" + // no number
		"3,A,zero,900000,available\n" + // size
		"4,A,50,900000.50,available\n" + // satang
		"5,A,50,-1,available\n" + // negative
		"6,A,50,900000,maybe\n" + // status
		"1,A,50,900000,available\n" + // duplicate of line 2
		"8," + strings.Repeat("x", 51) + ",50,1,available\n" + // phase too long
		"\n" + // blank line, skipped
		"9,A,0,900000,available\n" // size zero

	// Act
	sh, err := ParseCSV([]byte(in))

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		line int
		p    Problem
	}{{3, ProblemNumber}, {4, ProblemSize}, {5, ProblemPrice}, {6, ProblemPrice}, {7, ProblemStatus}, {8, ProblemDuplicate}, {9, ProblemPhase}, {11, ProblemSize}}
	if len(sh.Plots) != 1 || len(sh.Problems) != len(want) {
		t.Fatalf("plots %d problems %+v", len(sh.Plots), sh.Problems)
	}
	for i, w := range want {
		if sh.Problems[i].Line != w.line || sh.Problems[i].Problem != w.p {
			t.Errorf("problem %d = %+v, want line %d %s", i, sh.Problems[i], w.line, w.p)
		}
	}
}

func TestParseCSV_DuplicateNumbersIgnoreCase(t *testing.T) {
	// Arrange
	in := "number,size,price\na-1,50,1\nA-1,50,1\n"

	// Act
	sh, err := ParseCSV([]byte(in))

	// Assert
	if err != nil || len(sh.Plots) != 1 || len(sh.Problems) != 1 || sh.Problems[0].Problem != ProblemDuplicate {
		t.Fatalf("err %v sheet %+v", err, sh)
	}
}

func TestParseCSV_RefusesWholeFile(t *testing.T) {
	cases := map[string]struct {
		in   string
		want error
	}{
		"empty":       {"", ErrCSVEmpty},
		"header only": {"number,size,price\n", ErrCSVEmpty},
		"too big":     {"number,size,price\n" + strings.Repeat("1", MaxImportBytes), ErrCSVTooBig},
		"not utf-8":   {"number,size,price\n1,50,\xff\n", ErrCSVEncoding},
		"broken":      {"number,size,price\n\"1,50,1\n", ErrCSVBroken},
	}
	for name, c := range cases {
		// Act
		_, err := ParseCSV([]byte(c.in))

		// Assert
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err %v, want %v", name, err, c.want)
		}
	}
}

func TestParseCSV_NamesMissingColumns(t *testing.T) {
	// Arrange
	in := "plot,phase,status\n1,A,available\n"

	// Act
	_, err := ParseCSV([]byte(in))

	// Assert
	var mc *MissingColumnsError
	if !errors.As(err, &mc) || strings.Join(mc.Columns, ",") != "size,price" {
		t.Fatalf("err %v", err)
	}
}

func TestParseCSV_RefusesMoreThanTheRowLimit(t *testing.T) {
	// Arrange
	var b strings.Builder
	b.WriteString("number,size,price\n")
	for i := 0; i <= MaxImportRows; i++ {
		b.WriteString("p" + strconv.Itoa(i) + ",50,1\n")
	}

	// Act
	_, err := ParseCSV([]byte(b.String()))

	// Assert
	if !errors.Is(err, ErrCSVTooMany) {
		t.Fatalf("err %v", err)
	}
}

func TestParseBaht(t *testing.T) {
	ok := map[string]int64{"1,250,000": 1250000, "฿990000": 990000, "990000 บาท": 990000, "1250000.00": 1250000, "0": 0, " 12 345 ": 12345}
	for in, want := range ok {
		// Act
		got, err := ParseBaht(in)

		// Assert
		if err != nil || got != want {
			t.Errorf("ParseBaht(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "abc", "-5", "1.5", "1e6", "2000000000000"} {
		if _, err := ParseBaht(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseBaht(%q) accepted", in)
		}
	}
}

func TestParseSize(t *testing.T) {
	// Act and Assert
	if f, err := ParseSize("60 ตร.ว."); err != nil || f != 60 {
		t.Errorf("got %v %v", f, err)
	}
	for _, in := range []string{"", "0", "-1", "NaN", "Inf", "1e8"} {
		if _, err := ParseSize(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseSize(%q) accepted", in)
		}
	}
}
