package inventory

import (
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// land is a land project: sizes in square wah.
var land = Collection{ID: 1, Kind: KindLand, SizeUnit: UnitSqWah}

func TestParseCSV_ReadsEnglishHeaders(t *testing.T) {
	// Arrange
	in := "Plot No,Phase,Size (sq. wah),Price,Status\nA-01,1,52.5,\"1,250,000\",available\nA-02,1,60,1400000,Reserved\n"

	// Act
	sh, err := ParseCSV([]byte(in), land)

	// Assert
	if err != nil || len(sh.Problems) != 0 || len(sh.Items) != 2 {
		t.Fatalf("err %v problems %+v items %+v", err, sh.Problems, sh.Items)
	}
	got := sh.Items[0]
	if got.Code != "A-01" || got.Group != "1" || got.Size != 52.5 || got.PriceBaht != 1250000 || got.Status != StatusAvailable {
		t.Fatalf("first item %+v", got)
	}
	if sh.Items[1].Status != StatusReserved || sh.Lines[1] != 3 {
		t.Fatalf("second item %+v line %d", sh.Items[1], sh.Lines[1])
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
	sh, err := ParseCSV([]byte(in), land)

	// Assert
	if err != nil || len(sh.Problems) != 0 || len(sh.Items) != 4 {
		t.Fatalf("err %v problems %+v items %d", err, sh.Problems, len(sh.Items))
	}
	want := []Status{StatusAvailable, StatusReserved, StatusSold, StatusNotForSale}
	for i, p := range sh.Items {
		if p.Status != want[i] {
			t.Errorf("row %d status %q, want %q", i, p.Status, want[i])
		}
	}
	if sh.Items[0].PriceBaht != 990000 || sh.Items[0].Size != 50 || sh.Items[1].PriceBaht != 1100000 {
		t.Fatalf("amounts %+v %+v", sh.Items[0], sh.Items[1])
	}
}

func TestParseCSV_NoStatusColumnMeansAvailable(t *testing.T) {
	// Arrange
	in := "number,size,price\n1,50,900000\n"

	// Act
	sh, err := ParseCSV([]byte(in), land)

	// Assert
	if err != nil || len(sh.Items) != 1 || sh.Items[0].Status != StatusAvailable || sh.Items[0].Group != "" {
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
	sh, err := ParseCSV([]byte(in), land)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		line int
		p    Problem
	}{{3, ProblemCode}, {4, ProblemSize}, {5, ProblemPrice}, {6, ProblemPrice}, {7, ProblemStatus}, {8, ProblemDuplicate}, {9, ProblemGroup}, {11, ProblemSize}}
	if len(sh.Items) != 1 || len(sh.Problems) != len(want) {
		t.Fatalf("items %d problems %+v", len(sh.Items), sh.Problems)
	}
	for i, w := range want {
		if sh.Problems[i].Line != w.line || sh.Problems[i].Problem != w.p {
			t.Errorf("problem %d = %+v, want line %d %s", i, sh.Problems[i], w.line, w.p)
		}
	}
}

func TestParseCSV_DuplicateCodesIgnoreCase(t *testing.T) {
	// Arrange
	in := "number,size,price\na-1,50,1\nA-1,50,1\n"

	// Act
	sh, err := ParseCSV([]byte(in), land)

	// Assert
	if err != nil || len(sh.Items) != 1 || len(sh.Problems) != 1 || sh.Problems[0].Problem != ProblemDuplicate {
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
		_, err := ParseCSV([]byte(c.in), land)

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
	_, err := ParseCSV([]byte(in), land)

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
	_, err := ParseCSV([]byte(b.String()), land)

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
	ok := map[string]float64{"60 ตร.ว.": 60, "52.5": 52.5, "85,000 km": 85000, "120 ตร.ม.": 120, "2 ไร่": 2, "1,500 ชม.": 1500, "35m²": 35}
	for in, want := range ok {
		if f, err := ParseSize(in); err != nil || f != want {
			t.Errorf("ParseSize(%q) = %v, %v; want %v", in, f, err, want)
		}
	}
	for _, in := range []string{"", "0", "-1", "NaN", "Inf", "1e9", "0.004"} {
		if _, err := ParseSize(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseSize(%q) accepted", in)
		}
	}
}

func TestParseCSV_CarBranchWithMileageAndDetails(t *testing.T) {
	// Arrange: a used-car branch; the branch's own words title the code and
	// group columns, and the extra columns become details in file order.
	cars := Collection{ID: 2, Kind: KindCar, SizeUnit: UnitKm}
	in := "รถ,รุ่น,เลขไมล์ (กม.),ราคา,ปี,สี,สถานะ\n" +
		"กข-1234,Civic,\"85,000 km\",\"459,000\",2019,ขาว,ว่าง\n" +
		"กข-5678,City,42000,389000,2021,,ขายแล้ว\n"

	// Act
	sh, err := ParseCSV([]byte(in), cars)

	// Assert
	if err != nil || len(sh.Problems) != 0 || len(sh.Items) != 2 {
		t.Fatalf("err %v problems %+v items %+v", err, sh.Problems, sh.Items)
	}
	first := sh.Items[0]
	if first.Code != "กข-1234" || first.Group != "Civic" || first.Size != 85000 || first.PriceBaht != 459000 {
		t.Fatalf("first car %+v", first)
	}
	if want := []Detail{{"ปี", "2019"}, {"สี", "ขาว"}}; !reflect.DeepEqual(first.Details, want) {
		t.Fatalf("details %+v, want %+v", first.Details, want)
	}
	if want := []Detail{{"ปี", "2021"}}; !reflect.DeepEqual(sh.Items[1].Details, want) || sh.Items[1].Status != StatusSold {
		t.Fatalf("second car %+v (an empty cell adds no detail)", sh.Items[1])
	}
	if !reflect.DeepEqual(sh.Details, []string{"ปี", "สี"}) {
		t.Fatalf("detail columns %v", sh.Details)
	}
}

func TestParseCSV_NoSizeUnitNeedsNoSizeAndKeepsSizeAsDetail(t *testing.T) {
	// Arrange: a collection without sizes; a size column is just a detail.
	other := Collection{ID: 3, Kind: KindOther}
	in := "code,price,size\nX-1,1500,Large\n"

	// Act
	sh, err := ParseCSV([]byte(in), other)

	// Assert
	if err != nil || len(sh.Items) != 1 {
		t.Fatalf("err %v sheet %+v", err, sh)
	}
	if it := sh.Items[0]; it.Size != 0 || !reflect.DeepEqual(it.Details, []Detail{{"size", "Large"}}) {
		t.Fatalf("item %+v", it)
	}
}

func TestParseCSV_SizedCollectionNamesMissingSize(t *testing.T) {
	// Arrange
	in := "code,price\nX-1,1500\n"

	// Act
	_, sizedErr := ParseCSV([]byte(in), land)
	_, plainErr := ParseCSV([]byte(in), Collection{Kind: KindOther})

	// Assert
	var mc *MissingColumnsError
	if !errors.As(sizedErr, &mc) || strings.Join(mc.Columns, ",") != "size" {
		t.Fatalf("sized: err %v", sizedErr)
	}
	if plainErr != nil {
		t.Fatalf("no size unit: err %v", plainErr)
	}
}

func TestParseCSV_CustomLabelsTitleColumns(t *testing.T) {
	// Arrange: the business calls its items "Booth" and its groups "Hall".
	fair := Collection{ID: 4, Kind: KindSpace, ItemLabel: "Booth", GroupLabel: "Hall", SizeUnit: UnitSqm}
	in := "Booth,Hall,Size (m²),Price\nB-12,Hall 2,9,45000\n"

	// Act
	sh, err := ParseCSV([]byte(in), fair)

	// Assert
	if err != nil || len(sh.Items) != 1 || sh.Items[0].Code != "B-12" || sh.Items[0].Group != "Hall 2" || sh.Items[0].Size != 9 {
		t.Fatalf("err %v sheet %+v", err, sh)
	}
}

func TestParseCSV_DetailLimits(t *testing.T) {
	// Arrange: more extra columns than MaxDetails, one name too long, one
	// value too long.
	head := []string{"code", "price"}
	row := []string{"A", "1"}
	for i := 0; i < MaxDetails+1; i++ {
		head = append(head, "d"+strconv.Itoa(i))
		row = append(row, "v")
	}
	head = append(head, strings.Repeat("n", MaxDetailName+1))
	row = append(row, "v")
	in := strings.Join(head, ",") + "\n" + strings.Join(row, ",") + "\n" +
		"B,1," + strings.Repeat("x", MaxDetailText+1) + "\n"

	// Act
	sh, err := ParseCSV([]byte(in), Collection{Kind: KindOther})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(sh.Details) != MaxDetails || len(sh.Ignored) != 2 || len(sh.Items) != 1 || len(sh.Items[0].Details) != MaxDetails {
		t.Fatalf("details %d ignored %v items %+v", len(sh.Details), sh.Ignored, sh.Items)
	}
	if len(sh.Problems) != 1 || sh.Problems[0].Problem != ProblemDetail || sh.Problems[0].Column != "d0" || sh.Problems[0].Line != 3 {
		t.Fatalf("problems %+v", sh.Problems)
	}
}

func TestParseCSV_RepeatedKnownColumnBecomesDetail(t *testing.T) {
	// Arrange: "model" is the group; a second group-like column "type" is
	// kept as a detail instead of being dropped.
	in := "car,model,type,mileage,price\nC1,Civic,Sedan,1000,1\n"

	// Act
	sh, err := ParseCSV([]byte(in), Collection{Kind: KindCar, SizeUnit: UnitKm})

	// Assert
	if err != nil || len(sh.Items) != 1 || sh.Items[0].Group != "Civic" || !reflect.DeepEqual(sh.Items[0].Details, []Detail{{"type", "Sedan"}}) {
		t.Fatalf("err %v sheet %+v", err, sh)
	}
}

func TestParseCSV_RentedMeansSold(t *testing.T) {
	// Arrange
	in := "code,size,price,status\nS1,20,9000,เช่าแล้ว\nS2,20,9000,rented\n"

	// Act
	sh, err := ParseCSV([]byte(in), Collection{Kind: KindSpace, SizeUnit: UnitSqm})

	// Assert
	if err != nil || len(sh.Items) != 2 || sh.Items[0].Status != StatusSold || sh.Items[1].Status != StatusSold {
		t.Fatalf("err %v sheet %+v", err, sh)
	}
}
