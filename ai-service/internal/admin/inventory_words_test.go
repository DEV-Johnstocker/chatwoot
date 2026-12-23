package admin

import (
	"strings"
	"testing"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inventory"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
)

// The words of the Inventory & prices page: a business's own word inside a
// Thai sentence, price differences, and what each role is told.
// Issue: DEV-Johnstocker/chatwoot#1

func TestTr_SpacesThaiFromLatinWords(t *testing.T) {
	cases := []struct{ key, word, want string }{
		{"Import %s from a CSV file", "Plot", "นำเข้า Plot จากไฟล์ CSV"},
		{"Import %s from a CSV file", "แปลง", "นำเข้าแปลงจากไฟล์ CSV"},
		{"All %s", "Lot", "Lot ทั้งหมด"},
		{"All %s", "แปลง", "แปลงทั้งหมด"},
		{"%s code", "Plot", "รหัส Plot"},
		{"%s code", "ล็อก A", "รหัสล็อก A"},
		{"%s to add", "A ล็อก", "A ล็อกที่จะเพิ่ม"},
		{"Settings for %s", "Plot", "ตั้งค่า Plot"},
		{"All %s", "", "ทั้งหมด"},
	}
	for _, c := range cases {
		// Act
		got := tr(langTH, c.key, c.word)

		// Assert
		if got != c.want {
			t.Errorf("%q with %q: %q, want %q", c.key, c.word, got, c.want)
		}
	}
	if got := tr(langEN, "Import %s from a CSV file", "plots"); got != "Import plots from a CSV file" {
		t.Errorf("English: %q", got)
	}
}

func TestInventory_ThaiPageSpacesLatinWords(t *testing.T) {
	// Arrange: the business calls a plot "Plot" and a phase "Phase".
	fi := sampleInventory()
	fi.collections[0].ItemLabel, fi.collections[0].GroupLabel = "Plot", "Phase"

	// Act
	body := text(serve(invEnv(t, fi), inThai(gapGet("/admin/inventory?account=3&collection=1"))))

	// Assert
	for _, want := range []string{"เลือก Plot ในตาราง", "Plot ทั้งหมด", "นำเข้า Plot จากไฟล์ CSV", "รหัส Plot", "Phase 115"} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	for _, glued := range []string{"เลือกPlot", "Plotทั้งหมด", "นำเข้าPlot", "Plotจาก", "รหัสPlot", "Plotที่"} {
		if strings.Contains(body, glued) {
			t.Errorf("page has %q", glued)
		}
	}
}

func TestInventory_ImportedItemsSaySo(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	staff := e.member("staff@example.com", people.RoleStaff, 3)

	// Act
	en, th := text(e.open(t, staff, page("/admin/inventory"))), text(e.open(t, staff, inThai(page("/admin/inventory"))))
	ours := text(serve(invEnv(t, sampleInventory()), gapGet("/admin/inventory?account=3")))

	// Assert
	for name, body := range map[string]string{"client": en, "team": ours} {
		if !strings.Contains(body, ">Imported from file</span>") || strings.Contains(body, ">import</span>") {
			t.Errorf("%s: imported items are not named so", name)
		}
	}
	if !strings.Contains(th, ">นำเข้าจากไฟล์</span>") {
		t.Error("no Thai words for an import")
	}
}

func TestInventory_PriceDifferenceInWords(t *testing.T) {
	cases := []struct {
		lang     string
		old, new int64
		want     string
	}{
		{langEN, 3000000, 2910000, "Down ฿90,000 (3.0%)"}, {langEN, 990000, 1050000, "Up ฿60,000 (6.1%)"}, {langEN, 0, 5, "Up ฿5"},
		{langTH, 3000000, 2910000, "ลดลง ฿90,000 (3.0%)"}, {langTH, 990000, 1050000, "เพิ่มขึ้น ฿60,000 (6.1%)"},
	}
	for _, c := range cases {
		// Act and Assert
		if got := priceChange(c.lang, c.old, c.new); got != c.want {
			t.Errorf("%d to %d: %q, want %q", c.old, c.new, got, c.want)
		}
	}
}

// A client reads one short line about their own part; the team keeps the
// general one. Who confirms a price is said in one place only.
func TestInventory_LeadIsShortForClients(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	e.waitingPrice(1000000, "staff@example.com")
	staff, owner := e.member("staff@example.com", people.RoleStaff, 3), e.member("owner@example.com", people.RoleOwner, 3)
	const general, staffLead, ownerLead = "What you sell, one unit at a time", "Change statuses and propose prices. An owner confirms each price change.",
		"Confirm or reject price changes. Your staff change statuses and propose prices."

	// Act
	byStaff, byOwner := text(e.open(t, staff, page("/admin/inventory"))), text(e.open(t, owner, page("/admin/inventory")))
	fi := sampleInventory()
	fi.proposals = []inventory.Proposal{{ID: 1, AccountID: 3, ItemID: 10, OldPrice: 990000, NewPrice: 1000000, ProposedBy: "staff@example.com", Status: inventory.ProposalPending}}
	byTeam := text(serve(invEnv(t, fi), gapGet("/admin/inventory?account=3")))

	// Assert
	if !strings.Contains(byStaff, staffLead) || strings.Contains(byStaff, general) || !strings.Contains(byOwner, ownerLead) || strings.Contains(byOwner, general) {
		t.Error("a client's lead is not the short one for their role")
	}
	if !strings.Contains(byTeam, general) {
		t.Error("the team lost the general lead")
	}
	for name, body := range map[string]string{"staff": byStaff, "owner": byOwner, "team": byTeam} {
		said := strings.Count(body, "second person") + strings.Count(body, "someone else must") + strings.Count(body, "An owner confirms") + strings.Count(body, "who proposed a change cannot")
		if said > 1 {
			t.Errorf("%s: who confirms is said %d times", name, said)
		}
	}
}

func TestInventory_PickerSaysBusiness(t *testing.T) {
	// Act
	mux := invEnv(t, sampleInventory())
	en, th := text(serve(mux, gapGet("/admin/inventory?account=3"))), text(serve(mux, inThai(gapGet("/admin/inventory?account=3"))))

	// Assert
	for body, want := range map[string]string{en: "<span>Business</span>", th: "<span>ธุรกิจ</span>"} {
		if !strings.Contains(body, want) {
			t.Errorf("picker lacks %q", want)
		}
	}
	if strings.Contains(en, ">Account<") {
		t.Error("the page still says Account")
	}
}
