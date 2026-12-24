package admin

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inventory"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
)

// What the Inventory & prices page says and asks around a price change, a
// status change and a refusal: the big-change warning and its tick, messages
// that name the items, and errors shown where the person is working.
// Issue: DEV-Johnstocker/chatwoot#1

// inThai asks for r in Thai.
func inThai(r *http.Request) *http.Request {
	r.AddCookie(&http.Cookie{Name: langCookie, Value: langTH})
	return r
}

func text(rec *httptest.ResponseRecorder) string { return html.UnescapeString(rec.Body.String()) }

// section is the part of s from the first "from" to the next "to".
func section(t *testing.T, s, from, to string) string {
	t.Helper()
	_, rest, ok := strings.Cut(s, from)
	if !ok {
		t.Fatalf("page lacks %q", from)
	}
	part, _, ok := strings.Cut(rest, to)
	if !ok {
		t.Fatalf("no %q after %q", to, from)
	}
	return part
}

// waitingPrice puts one proposal for item 10 (฿990,000) on the page.
func (e *appEnv) waitingPrice(price int64, by string) {
	e.inv.proposals = []inventory.Proposal{{ID: 1, AccountID: 3, ItemID: 10, ItemCode: "115-01", OldPrice: 990000, NewPrice: price,
		ProposedBy: by, Status: inventory.ProposalPending}}
}

func TestInventory_BigPriceChangeIsWarnedAbout(t *testing.T) {
	const tick = `name="checked" value="1" required`
	cases := map[string]struct {
		price     int64
		thai      bool
		staff     string // the warning the person who proposed it sees
		owner     string // the warning the person who decides sees
		tickLabel string
	}{
		"down":          {99000, false, "The new price is 90% lower. Check the zeros.", "The new price is 90% lower. Check the zeros before you confirm.", "I checked the price"},
		"up":            {9900000, false, "The new price is 900% higher. Check the zeros.", "The new price is 900% higher. Check the zeros before you confirm.", "I checked the price"},
		"exactly 30":    {693000, false, "The new price is 30% lower. Check the zeros.", "The new price is 30% lower. Check the zeros before you confirm.", "I checked the price"},
		"down, in Thai": {99000, true, "ราคาใหม่ต่ำกว่าเดิม 90% กรุณาตรวจจำนวนศูนย์", "ราคาใหม่ต่ำกว่าเดิม 90% กรุณาตรวจจำนวนศูนย์ก่อนยืนยัน", "ตรวจราคาแล้ว"},
		"up, in Thai":   {9900000, true, "ราคาใหม่สูงกว่าเดิม 900% กรุณาตรวจจำนวนศูนย์", "ราคาใหม่สูงกว่าเดิม 900% กรุณาตรวจจำนวนศูนย์ก่อนยืนยัน", "ตรวจราคาแล้ว"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := newAppEnv(t)
			staff, owner := e.member("staff@example.com", people.RoleStaff, 3), e.member("owner@example.com", people.RoleOwner, 3)
			e.waitingPrice(c.price, "staff@example.com")
			ask := func() *http.Request {
				if c.thai {
					return inThai(page("/admin/inventory"))
				}
				return page("/admin/inventory")
			}

			// Act
			proposer, decider := text(e.open(t, staff, ask())), text(e.open(t, owner, ask()))

			// Assert: a box with the warning, and the tick only for who decides.
			if got := section(t, proposer, `<p class="alert warn price-warn"`, "</p>"); !strings.HasSuffix(got, ">"+c.staff) {
				t.Errorf("the proposer reads %q, want %q", got, c.staff)
			}
			if got := section(t, decider, `<p class="alert warn price-warn"`, "</p>"); !strings.HasSuffix(got, ">"+c.owner) {
				t.Errorf("the owner reads %q, want %q", got, c.owner)
			}
			if strings.Contains(proposer, `name="checked"`) || !strings.Contains(decider, tick) || !strings.Contains(decider, c.tickLabel) {
				t.Errorf("tick: proposer %v, owner %v", strings.Contains(proposer, `name="checked"`), strings.Contains(decider, tick))
			}
			// Rejecting must not ask for the tick.
			if reject := section(t, decider, `value="reject"`, ">"); !strings.Contains(reject, "formnovalidate") {
				t.Errorf("reject asks for the tick: %s", reject)
			}
		})
	}
}

func TestInventory_SmallPriceChangeAsksNothing(t *testing.T) {
	// Arrange: 29% down.
	e := newAppEnv(t)
	owner := e.member("owner@example.com", people.RoleOwner, 3)
	e.waitingPrice(702900, "staff@example.com")

	// Act
	body := text(e.open(t, owner, page("/admin/inventory")))
	rec := e.open(t, owner, submit("/admin/inventory", inventoryForm("confirm")...))

	// Assert
	if strings.Contains(body, `name="checked"`) || strings.Contains(body, "Check the zeros") {
		t.Error("a small change is warned about")
	}
	if rec.Code != http.StatusSeeOther || e.inv.items[0].PriceBaht != 702900 {
		t.Fatalf("code %d, price %d", rec.Code, e.inv.items[0].PriceBaht)
	}
}

func TestInventory_BigPriceChangeWithoutTheTickChangesNothing(t *testing.T) {
	for name, c := range map[string]struct {
		thai bool
		want string
	}{
		"English": {false, "Nothing changed yet: the new price is 30% or more away from the current one. Check the zeros, tick “I checked the price”, then confirm."},
		"Thai":    {true, "ยังไม่มีอะไรเปลี่ยน ราคาใหม่ต่างจากราคาปัจจุบันตั้งแต่ 30% ขึ้นไป กรุณาตรวจจำนวนศูนย์ เลือก “ตรวจราคาแล้ว” แล้วกดยืนยันอีกครั้ง"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := newAppEnv(t)
			owner := e.member("owner@example.com", people.RoleOwner, 3)
			e.waitingPrice(99000, "staff@example.com")
			post := submit("/admin/inventory", inventoryForm("confirm")...)
			if c.thai {
				inThai(post)
			}

			// Act
			refused := e.open(t, owner, post)
			price, status, writes := e.inv.items[0].PriceBaht, e.inv.proposals[0].Status, len(e.inv.writes)
			ticked := e.open(t, owner, submit("/admin/inventory", append(inventoryForm("confirm"), "checked", "1")...))

			// Assert
			wantText(t, refused, http.StatusUnprocessableEntity, c.want, `name="checked"`)
			if price != 990000 || status != inventory.ProposalPending || writes != 0 {
				t.Fatalf("refused, but price %d, proposal %s, writes %d", price, status, writes)
			}
			if ticked.Code != http.StatusSeeOther || e.inv.items[0].PriceBaht != 99000 {
				t.Fatalf("with the tick: code %d, price %d", ticked.Code, e.inv.items[0].PriceBaht)
			}
		})
	}
}

func TestInventory_TheTickLetsNobodyElseConfirm(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	staff := e.member("staff@example.com", people.RoleStaff, 3)
	team, _ := e.enrolled("team@example.com")
	form := append(inventoryForm("confirm"), "checked", "1")

	// Act: staff, then a team person who proposed the price themselves.
	e.waitingPrice(99000, "someone@example.com")
	byStaff := e.open(t, staff, submit("/admin/inventory", form...))
	e.waitingPrice(99000, "team@example.com")
	byProposer := e.do(signed(submit("/admin/inventory", form...), e.session(t, team, true)))

	// Assert
	if byStaff.Code != http.StatusForbidden || byProposer.Code != http.StatusUnprocessableEntity {
		t.Fatalf("staff %d, proposer %d", byStaff.Code, byProposer.Code)
	}
	if e.inv.items[0].PriceBaht != 990000 || e.inv.proposals[0].Status != inventory.ProposalPending || len(e.inv.writes) != 0 {
		t.Fatalf("something changed: %+v, writes %v", e.inv.proposals[0], e.inv.writes)
	}
}

// follow posts a form and opens the page it leads to.
func follow(t *testing.T, mux *http.ServeMux, post *http.Request, thai bool) string {
	t.Helper()
	rec := serve(mux, post)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("code %d: %s", rec.Code, text(rec))
	}
	next := gapGet(rec.Header().Get("Location"))
	if thai {
		inThai(next)
	}
	return text(serve(mux, next))
}

func TestInventory_SuccessNamesWhatChanged(t *testing.T) {
	many := func(fi *fakeInventory) {
		for i := range 6 {
			it := fi.items[0]
			it.ID, it.Code = int64(100+i), "M-"+string(rune('1'+i))
			fi.items = append(fi.items, it)
		}
	}
	confirm := url.Values{"action": {"confirm"}, "account": {"3"}, "collection": {"1"}, "proposal": {"1"}}
	status := func(st string, ids ...string) url.Values {
		return url.Values{"action": {"status"}, "account": {"3"}, "collection": {"1"}, "status": {st}, "item": ids}
	}
	cases := map[string]struct {
		form url.Values
		thai bool
		want string
	}{
		"one":              {status("sold", "10"), false, "115-01 is now Sold. The bot uses it from the next message."},
		"two":              {status("reserved", "10", "11"), false, "115-01, 115-02 are now Reserved. The bot uses it from the next message."},
		"two in Thai":      {status("reserved", "10", "11"), true, "เปลี่ยน 115-01, 115-02 เป็น “จองแล้ว” แล้ว บอตใช้ตั้งแต่ข้อความถัดไป"},
		"many":             {status("reserved", "10", "11", "100", "101", "102", "103", "104", "105"), false, "115-01, 115-02, M-1, M-2, M-3 and 3 more are now Reserved."},
		"many in Thai":     {status("reserved", "10", "11", "100", "101", "102", "103", "104", "105"), true, "เปลี่ยน 115-01, 115-02, M-1, M-2, M-3 และอีก 3 รายการ เป็น “จองแล้ว” แล้ว"},
		"confirmed":        {confirm, false, "115-01 is now ฿1,000,000. The bot quotes it from the next message."},
		"confirmed, Thai":  {confirm, true, "ยืนยันราคา 115-01 เป็น ฿1,000,000 แล้ว บอตแจ้งราคาใหม่ตั้งแต่ข้อความถัดไป"},
		"the same item 2x": {status("sold", "10", "10"), false, "115-01 is now Sold."},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			fi := sampleInventory()
			many(fi)
			fi.proposals = []inventory.Proposal{{ID: 1, AccountID: 3, ItemID: 10, ItemCode: "115-01", OldPrice: 990000, NewPrice: 1000000, ProposedBy: "staff@example.com", Status: inventory.ProposalPending}}

			// Act
			body := follow(t, invEnv(t, fi), as(invPost(c.form), "owner@example.com"), c.thai)

			// Assert
			if got := section(t, body, `role="status"`, "</div>"); !strings.Contains(got, c.want) {
				t.Errorf("says %q, want %q", got, c.want)
			}
		})
	}
}

func TestInventory_SuccessAddressCannotSayAnything(t *testing.T) {
	// Item 20 belongs to account 4; 11 is reserved, not sold.
	for _, query := range []string{
		"done=status&to=available&items=20", "done=status&to=sold&items=11", "done=status&to=reserved&items=Call+0812345678",
		"done=status&to=Call+me&items=10", "done=status&items=10", "done=status&n=9&to=available", "done=confirmed&items=20",
		"done=confirmed&items=Free+plot", "done=confirmed", "done=Free+plot",
	} {
		// Act
		body := text(serve(invEnv(t, sampleInventory()), gapGet("/admin/inventory?account=3&collection=1&"+query)))

		// Assert
		if strings.Contains(body, `class="alert ok"`) || strings.Contains(body, "X-1") || strings.Contains(body, "Call") || strings.Contains(body, "Free plot") {
			t.Errorf("%s: the page says something", query)
		}
	}
	// A number of items made up in the address is cut to what is there.
	body := text(serve(invEnv(t, sampleInventory()), gapGet("/admin/inventory?account=3&collection=1&done=status&to=available&items=10&n=900")))
	if !strings.Contains(body, "115-01 is now Available.") || strings.Contains(body, "more") {
		t.Error("the address sets the count")
	}
}

// Only the first few ids are looked up, however many the address holds.
func TestInventory_SuccessAddressWithAVeryLongList(t *testing.T) {
	long := strings.Repeat("999999,", 20000)
	for name, c := range map[string]struct {
		items string
		says  string
	}{
		"ours first":        {"10," + long, "115-01 is now Available."},
		"ours last":         {long + "10", ""},
		"the same id often": {strings.Repeat("10,", 20000), "115-01 is now Available."},
		"one long number":   {strings.Repeat("9", 100000), ""},
	} {
		t.Run(name, func(t *testing.T) {
			// Act
			rec := serve(invEnv(t, sampleInventory()), gapGet("/admin/inventory?account=3&collection=1&done=status&to=available&n=20000&items="+c.items))

			// Assert
			body := text(rec)
			if rec.Code != http.StatusOK || strings.Contains(body, "999999") || strings.Contains(body, " more") {
				t.Fatalf("code %d, or the address speaks", rec.Code)
			}
			if got := strings.Contains(body, `class="alert ok"`); got != (c.says != "") || !strings.Contains(body, c.says) {
				t.Errorf("message shown: %v, want %q", got, c.says)
			}
		})
	}
}

func TestInventory_RejectedPriceIsShownOnItsItem(t *testing.T) {
	// Arrange: item 10's price was rejected; 11 has a rejected one and a newer
	// one waiting; 12's proposer took it back.
	e := newAppEnv(t)
	staff := e.member("staff@example.com", people.RoleStaff, 3)
	at := time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC)
	old := func(id, item int64, by string) inventory.Proposal {
		return inventory.Proposal{ID: id, AccountID: 3, ItemID: item, OldPrice: 990000, NewPrice: 2900000, ProposedBy: "staff@example.com", DecidedBy: by, DecidedAt: at, Status: inventory.ProposalRejected}
	}
	e.inv.proposals = []inventory.Proposal{old(1, 10, "owner@example.com"), old(2, 11, "owner@example.com"), old(3, 12, "staff@example.com"),
		{ID: 4, AccountID: 3, ItemID: 11, ItemCode: "115-02", OldPrice: 1050000, NewPrice: 1100000, ProposedBy: "staff@example.com", Status: inventory.ProposalPending}}

	// Act
	en, th := text(e.open(t, staff, page("/admin/inventory"))), text(e.open(t, staff, inThai(page("/admin/inventory"))))

	// Assert
	if strings.Count(en, "Proposed ฿2,900,000 was rejected (23 Dec)") != 1 {
		t.Error("the rejection is not shown once")
	}
	rows := strings.Split(en, "<tr ")
	for code, want := range map[string]string{"115-01": "was rejected", "115-02": "฿1,100,000 waiting", "116-01": ""} {
		i := slices.IndexFunc(rows, func(row string) bool { return strings.Contains(row, "<strong>"+code+"</strong>") })
		if i < 0 {
			t.Fatalf("no row for %s", code)
		}
		for _, says := range []string{"was rejected", "฿1,100,000 waiting"} {
			if got := strings.Contains(rows[i], says); got != (says == want) {
				t.Errorf("%s says %q: %v", code, says, got)
			}
		}
	}
	if !strings.Contains(th, "ราคาที่เสนอ ฿2,900,000 ไม่ได้รับการยืนยัน (23 ธ.ค.)") {
		t.Error("no Thai line")
	}
	if ago := time.Since(e.inv.since); ago < 14*24*time.Hour-time.Minute || ago > 14*24*time.Hour+time.Minute {
		t.Errorf("asked for rejections of the last %v, want 14 days", ago)
	}
}

func TestInventory_RefusalsInWordsOfThePage(t *testing.T) {
	words := inventory.Collection{Kind: inventory.KindLand}.Words()
	_, kindErr := inventory.ParseKind("boat")
	length := func(f inventory.Field, min, max int) error {
		return &inventory.LengthError{Field: f, Min: min, Max: max}
	}
	cases := map[string]struct {
		err    error
		en, th string
	}{
		"same price":    {inventory.ErrSamePrice, "The new price is the same as the current one. Enter a different price.", "ราคาใหม่เท่ากับราคาปัจจุบัน กรุณาใส่ราคาอื่น"},
		"already open":  {inventory.ErrOpenProposal, "This plot already has a price change waiting. It must be decided or withdrawn first.", "แปลงนี้มีราคาที่รอยืนยันอยู่แล้ว ต้องตัดสินหรือถอนก่อน"},
		"unit locked":   {inventory.ErrUnitLocked, "The size unit can change only before any items are added.", "เปลี่ยนหน่วยของขนาดได้เฉพาะก่อนเพิ่มรายการ"},
		"full":          {inventory.ErrFull, "That is too many: one list can have at most 2000 items.", "มากเกินไป หนึ่งรายการมีได้ไม่เกิน 2000 ชิ้น"},
		"no name":       {length(inventory.FieldName, 1, 200), "Name: write 1 to 200 characters.", "ชื่อ: ใส่ 1 ถึง 200 ตัวอักษร"},
		"long location": {length(inventory.FieldLocation, 0, 500), "Location: at most 500 characters.", "ที่ตั้ง: ไม่เกิน 500 ตัวอักษร"},
		"long item":     {length(inventory.FieldItemLabel, 0, 30), "Your word for one item: at most 30 characters.", "คำที่ใช้เรียกสินค้าแต่ละชิ้น: ไม่เกิน 30 ตัวอักษร"},
		"long group":    {length(inventory.FieldGroupLabel, 0, 30), "Your word for a group: at most 30 characters.", "คำที่ใช้เรียกกลุ่ม: ไม่เกิน 30 ตัวอักษร"},
		"long note":     {length(inventory.FieldNote, 0, 500), "Reason: at most 500 characters.", "เหตุผล: ไม่เกิน 500 ตัวอักษร"},
		"unknown kind":  {kindErr, "Some values are not valid. Check them and try again.", "มีค่าบางช่องไม่ถูกต้อง ตรวจแล้วลองอีกครั้ง"},
	}
	for name, c := range cases {
		// Act
		en, th := invError(langEN, words, c.err), invError(langTH, words, c.err)

		// Assert
		if en != c.en || th != c.th {
			t.Errorf("%s:\n%s\n%s", name, en, th)
		}
	}
}

func TestInventory_StatusRefusalShowsInTheBar(t *testing.T) {
	cases := map[string]struct {
		form  url.Values
		says  string
		ticks []string
	}{
		"nothing ticked":   {url.Values{"status": {"sold"}}, "Tick at least one plot first.", nil},
		"no status chosen": {url.Values{"item": {"10", "12"}}, "Choose the new status.", []string{"10", "12"}},
		"another business": {url.Values{"status": {"sold"}, "item": {"10", "20"}}, "That no longer exists. Reload the page.", []string{"10"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c.form.Set("action", "status")
			c.form.Set("account", "3")
			c.form.Set("collection", "1")

			// Act
			rec := serve(invEnv(t, sampleInventory()), invPost(c.form))

			// Assert: said once, in the bar, with the choice and the ticks kept.
			body := text(rec)
			bar := section(t, body, `<form id="bulk"`, "</form>")
			if rec.Code != http.StatusUnprocessableEntity || strings.Count(body, c.says) != 1 || !strings.Contains(bar, `role="alert"`) || !strings.Contains(bar, c.says) {
				t.Fatalf("code %d, bar %s", rec.Code, bar)
			}
			if got := strings.Contains(bar, `<option value="sold" selected>`); got != (c.form.Get("status") == "sold") {
				t.Errorf("status kept: %v", got)
			}
			for _, id := range []string{"10", "11", "12"} {
				want := slices.Contains(c.ticks, id)
				if got := strings.Contains(body, `name="item" value="`+id+`" checked>`); got != want {
					t.Errorf("item %s ticked: %v, want %v", id, got, want)
				}
			}
		})
	}
}

func TestInventory_PriceRefusalShowsInItsForm(t *testing.T) {
	cases := map[string]struct{ price, note, says string }{
		"not a price": {"1.2 million", "new <road>", "Write the new price in whole baht, for example 1,250,000."},
		"same price":  {"1,050,000", "again", "The new price is the same as the current one."},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			fi := sampleInventory()

			// Act
			rec := serve(invEnv(t, fi), as(invPost(url.Values{"action": {"propose"}, "account": {"3"}, "collection": {"1"}, "item": {"11"}, "price": {c.price}, "note": {c.note}}), "staff@example.com"))

			// Assert: said once, in the open form of that item, with what was typed.
			body := text(rec)
			form := section(t, body, `<details class="price-form" open>`, "</details>")
			if rec.Code != http.StatusUnprocessableEntity || strings.Count(body, c.says) != 1 || strings.Count(body, "data-focus") != 1 {
				t.Fatalf("code %d, or not said once", rec.Code)
			}
			for _, want := range []string{`role="alert" id="price-error-11" data-focus>` + c.says, `aria-invalid="true" aria-describedby="price-error-11"`, `name="item" value="11"`, `value="` + c.price + `"`, `value="` + c.note + `"`} {
				if !strings.Contains(form, want) {
					t.Errorf("form lacks %s:\n%s", want, form)
				}
			}
			if !strings.Contains(body, "<title>Error: ") || len(fi.proposals) != 0 {
				t.Error("no error in the title, or a price was proposed")
			}
		})
	}
}

// Without a form to say it in, the message stays at the top.
func TestInventory_PriceRefusalWithoutAFormStillShows(t *testing.T) {
	waiting := func(fi *fakeInventory) {
		fi.proposals = []inventory.Proposal{{ID: 1, AccountID: 3, ItemID: 10, ItemCode: "115-01", OldPrice: 990000, NewPrice: 1000000, ProposedBy: "other@example.com", Status: inventory.ProposalPending}}
	}
	for name, c := range map[string]struct {
		group   string
		arrange func(*fakeInventory)
	}{"item not in view": {"116", func(*fakeInventory) {}}, "a price is waiting": {"", waiting}} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			fi := sampleInventory()
			c.arrange(fi)

			// Act
			rec := serve(invEnv(t, fi), as(invPost(url.Values{"action": {"propose"}, "account": {"3"}, "collection": {"1"}, "group": {c.group}, "item": {"10"}, "price": {"x"}}), "staff@example.com"))

			// Assert
			wantText(t, rec, http.StatusUnprocessableEntity, `<div class="alert err" role="alert" data-focus>Write the new price`)
		})
	}
}

func TestInventory_StatusRefusalWithNoItemsInViewStillShows(t *testing.T) {
	// Arrange: the view has no items, so there is no bar.
	form := url.Values{"action": {"status"}, "account": {"3"}, "collection": {"1"}, "group": {"none"}, "status": {"sold"}}

	// Act
	rec := serve(invEnv(t, sampleInventory()), invPost(form))

	// Assert
	wantText(t, rec, http.StatusUnprocessableEntity, `role="alert"`, "Tick at least one plot first.")
}

func TestInventory_StatusBarFollowsTheItems(t *testing.T) {
	// Act
	body := text(serve(invEnv(t, sampleInventory()), gapGet("/admin/inventory?account=3&collection=1")))

	// Assert: read, tabbed and seen in the same order.
	if table, bar := strings.LastIndex(body, "</table>"), strings.Index(body, `<form id="bulk"`); table < 0 || bar < table {
		t.Errorf("table ends at %d, bar starts at %d", table, bar)
	}
	if !strings.Contains(body, `<option value="">New status</option>`) {
		t.Error("the first option does not say New status")
	}
}

func TestInventory_NamesAreReadWithinThePagesTime(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	staff := e.member("staff@example.com", people.RoleStaff, 3)

	// Act
	e.open(t, staff, page("/admin/inventory"))

	// Assert
	if !e.db.EmailsTimed {
		t.Fatal("names are read without a time limit")
	}
}

func TestInventory_TeamIsToldClientsSeeTheReason(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	staff := e.member("staff@example.com", people.RoleStaff, 3)
	team, _ := e.enrolled("team@example.com")
	const hint = "Clients see this reason."

	// Act
	ours := text(e.do(signed(page("/admin/inventory?account=3"), e.session(t, team, true))))
	theirs := text(e.open(t, staff, page("/admin/inventory")))

	// Assert
	if !strings.Contains(ours, hint) || strings.Contains(theirs, hint) {
		t.Fatalf("hint for the team %v, for a client %v", strings.Contains(ours, hint), strings.Contains(theirs, hint))
	}
}
