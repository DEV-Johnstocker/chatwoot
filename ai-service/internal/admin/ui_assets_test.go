package admin

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
)

// Web Awesome on the admin pages: the packed files (made in web/), how they are
// served, and the security header that lets them work.
// Issue: DEV-Johnstocker/chatwoot#1

// The headers, word for word: a change to one must be made here too.
const (
	strictHeader = "default-src 'none'; img-src data:; script-src 'self'; style-src 'unsafe-inline'; form-action 'self'; " +
		"frame-ancestors 'none'; base-uri 'none'; require-trusted-types-for 'script'; trusted-types 'none'"
	partsHeader = "default-src 'none'; img-src 'self' data:; script-src 'self'; style-src 'self' 'unsafe-inline'; form-action 'self'; " +
		"frame-ancestors 'none'; base-uri 'none'; require-trusted-types-for 'script'; trusted-types lit-html"
	// The Inbox alone may ask its own server for news.
	inboxHeader = "default-src 'none'; img-src 'self' data:; script-src 'self'; style-src 'self' 'unsafe-inline'; form-action 'self'; " +
		"frame-ancestors 'none'; base-uri 'none'; require-trusted-types-for 'script'; trusted-types lit-html; connect-src 'self'"
)

func readFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A packed file changed by hand, or a source changed without packing again,
// fails here without Node.
func TestUI_PackedFilesMatchTheirSums(t *testing.T) {
	// Arrange
	lines := strings.Split(strings.TrimSpace(readFile(t, "../../web/SHA256SUMS")), "\n")
	summed := map[string]bool{}

	for _, line := range lines {
		want, name, _ := strings.Cut(line, "  ")
		summed[name] = true

		// Act
		got := sha256.Sum256([]byte(readFile(t, "../../"+name)))

		// Assert
		if hex.EncodeToString(got[:]) != want {
			t.Errorf("%s is not what web/SHA256SUMS records; run the build in web/", name)
		}
	}
	for _, name := range []string{"internal/admin/static/pronto-ui.js", "internal/admin/static/pronto-ui.css", "internal/admin/static/pronto-icons.svg",
		"web/build.mjs", "web/entry.js", "web/icons.mjs", "web/library.js", "web/th.js", "web/pronto.css", "web/package.json", "web/package-lock.json"} {
		if !summed[name] {
			t.Errorf("web/SHA256SUMS does not cover %s", name)
		}
	}
}

// The header would stop a request to another host; the files must not try one.
func TestUI_PackedFilesNameNoOtherHost(t *testing.T) {
	// Arrange: a namespace, and addresses inside messages and comments for a developer.
	harmless := regexp.MustCompile(`^https?://(www\.w3\.org/2000/svg|webawesome\.com/(docs/|license)|github\.com/shoelace-style/webawesome/issues/|issues\.chromium\.org/issues/)`)

	for _, name := range []string{"pronto-ui.js", "pronto-ui.css", "pronto-icons.svg"} {
		// Act
		body := readFile(t, "static/"+name)
		found := regexp.MustCompile(`https?://[^"'\x60\s)]*`).FindAllString(body, -1)

		// Assert
		for _, address := range found {
			if !harmless.MatchString(address) {
				t.Errorf("%s holds the address %s", name, address)
			}
		}
		if strings.Contains(strings.ToLower(body), "fontawesome") {
			t.Errorf("%s still holds Web Awesome's own icon list", name)
		}
	}
}

func TestUI_NoticeNamesWhatIsPacked(t *testing.T) {
	// Arrange
	notice := readFile(t, "../../NOTICE")
	list := regexp.MustCompile(`Contains: ([^*]+) \*/`).FindStringSubmatch(readFile(t, "static/pronto-ui.js"))
	if list == nil {
		t.Fatal("the script does not say what it contains")
	}

	// Act
	packed := strings.Split(list[1], ", ")

	// Assert
	if len(packed) < 5 {
		t.Fatalf("contains only %v", packed)
	}
	for _, p := range packed {
		if !strings.Contains(notice, p+" ") && !strings.Contains(notice, p+"\n") {
			t.Errorf("NOTICE does not name %s", p)
		}
	}
}

func TestUI_ThaiForEveryText(t *testing.T) {
	// Arrange
	th := readFile(t, "../../web/th.js")

	// Act
	used := regexp.MustCompile(`\.term\("(\w+)"`).FindAllStringSubmatch(readFile(t, "static/pronto-ui.js"), -1)
	all := regexp.MustCompile(`\.term\(`).FindAllString(readFile(t, "static/pronto-ui.js"), -1)

	// Assert
	if len(used) == 0 || len(used) != len(all) {
		t.Fatalf("read %d of %d texts; the pattern no longer matches", len(used), len(all))
	}
	for _, m := range used {
		if !regexp.MustCompile(`(?m)^\s+` + m[1] + `: .*\p{Thai}`).MatchString(th) {
			t.Errorf("web/th.js has no Thai for %q", m[1])
		}
	}
}

func TestUI_IconsForEveryPart(t *testing.T) {
	// Arrange
	svg := readFile(t, "static/pronto-icons.svg")
	icon := regexp.MustCompile(`<wa-icon[^>]*\bname="([\w-]+)"`)
	want := []string{}
	for _, m := range icon.FindAllStringSubmatch(readFile(t, "static/pronto-ui.js"), -1) {
		want = append(want, m[1])
	}
	if len(want) == 0 {
		t.Fatal("found no icon in the script; the pattern no longer matches")
	}
	for _, src := range templateSources(t) {
		for _, m := range icon.FindAllStringSubmatch(src, -1) {
			want = append(want, m[1])
		}
	}

	// Act and Assert
	for _, name := range want {
		if !strings.Contains(svg, `<symbol id="`+name+`"`) {
			t.Errorf("no icon %q", name)
		}
	}
	// The menu's icons are the same drawings, not copies that can differ.
	for name, d := range navIconPaths {
		if !regexp.MustCompile(`<symbol id="` + name + `"[^>]*><path d="` + regexp.QuoteMeta(d) + `"/>`).MatchString(svg) {
			t.Errorf("the icon %q differs from the menu's; run the build in web/", name)
		}
	}
}

// uiFile finds the address of a packed file in a page.
func uiFile(t *testing.T, body, name string) string {
	t.Helper()
	stem, ext, _ := strings.Cut(name, ".")
	address := regexp.MustCompile(`/admin/static/` + stem + `\.[0-9a-f]{12}\.` + ext).FindString(body)
	if address == "" {
		t.Fatalf("the page does not load %s", name)
	}
	return address
}

var uiFiles = map[string]string{"pronto-ui.js": "text/javascript; charset=utf-8", "pronto-ui.css": "text/css; charset=utf-8", "pronto-icons.svg": "image/svg+xml"}

func TestUI_HeaderOfEachKindOfPage(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	team, _ := e.enrolled("team@example.com")
	owner := e.member("owner@example.com", people.RoleOwner, 3)
	nobody := e.member("nobody@example.com", people.RoleOwner)
	asTeam := func(r *http.Request) *httptest.ResponseRecorder { return e.do(signed(r, e.session(t, team, true))) }

	for name, c := range map[string]struct {
		rec  *httptest.ResponseRecorder
		code int
		want string
	}{
		"team home":            {asTeam(page("/admin")), http.StatusOK, partsHeader},
		"team page":            {asTeam(page("/admin/team?account=3")), http.StatusOK, partsHeader},
		"client inventory":     {e.open(t, owner, page("/admin/inventory")), http.StatusOK, partsHeader},
		"client inbox":         {e.open(t, owner, page("/admin/inbox")), http.StatusOK, inboxHeader},
		"team inbox":           {asTeam(page("/admin/inbox?account=3")), http.StatusOK, inboxHeader},
		"a chat not found":     {e.open(t, owner, page("/admin/inbox/9")), http.StatusNotFound, inboxHeader},
		"sign-in, team":        {e.do(page("/admin/signin")), http.StatusOK, strictHeader},
		"sign-in, client":      {serve(e.app, page("/admin/signin")), http.StatusOK, strictHeader},
		"forgot":               {serve(e.app, page("/admin/forgot")), http.StatusOK, strictHeader},
		"code":                 {e.do(signed(page("/admin/signin/code"), e.session(t, team, false))), http.StatusOK, strictHeader},
		"a link that is gone":  {serve(e.app, page("/admin/welcome?t=nothing")), http.StatusGone, strictHeader},
		"no business left":     {e.open(t, nobody, page("/admin/inventory")), http.StatusForbidden, strictHeader},
		"sent to sign in":      {e.do(page("/admin")), http.StatusSeeOther, strictHeader},
		"a refused form":       {asTeam(submit("/admin/team", "account", "x")), http.StatusBadRequest, strictHeader},
		"our own small script": {e.do(page("/admin/static/admin.js")), http.StatusOK, strictHeader},
	} {
		t.Run(name, func(t *testing.T) {
			// Act
			h := c.rec.Header()

			// Assert
			if c.rec.Code != c.code || h.Get("Content-Security-Policy") != c.want {
				t.Errorf("code %d, want %d; header\n %s\nwant\n %s", c.rec.Code, c.code, h.Get("Content-Security-Policy"), c.want)
			}
			if h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" {
				t.Errorf("headers %v", h)
			}
			if packed := strings.Contains(c.rec.Body.String(), "pronto-ui"); packed != (c.want != strictHeader) {
				t.Errorf("loads the packed files: %v", packed)
			}
		})
	}
}

func TestUI_FilesServedOnBothAddresses(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	owner := e.member("owner@example.com", people.RoleOwner, 3)
	body := e.open(t, owner, page("/admin/inventory")).Body.String()

	for side, mux := range map[string]*http.ServeMux{"team": e.mux, "client": e.app} {
		for name, kind := range uiFiles {
			t.Run(side+" "+name, func(t *testing.T) {
				address, want := uiFile(t, body, name), readFile(t, "static/"+name)
				packed := page(address)
				packed.Header.Set("Accept-Encoding", "br, gzip;q=0.8")
				refuses := page(address)
				refuses.Header.Set("Accept-Encoding", "gzip;q=0, identity")

				// Act
				plain, small, whole := serve(mux, page(address)), serve(mux, packed), serve(mux, refuses)

				// Assert
				for _, rec := range []*httptest.ResponseRecorder{plain, small, whole} {
					h := rec.Header()
					if rec.Code != http.StatusOK || h.Get("Content-Type") != kind || h.Get("X-Content-Type-Options") != "nosniff" ||
						h.Get("Cache-Control") != "private, max-age=31536000, immutable" || h.Get("Vary") != "Accept-Encoding" ||
						h.Get("Content-Security-Policy") != strictHeader {
						t.Fatalf("code %d, headers %v", rec.Code, h)
					}
				}
				if plain.Body.String() != want || whole.Body.String() != want || plain.Header().Get("Content-Encoding")+whole.Header().Get("Content-Encoding") != "" {
					t.Fatal("not the file as it is")
				}
				if small.Header().Get("Content-Encoding") != "gzip" || small.Body.Len()*2 > len(want) {
					t.Fatalf("not packed: %d of %d bytes", small.Body.Len(), len(want))
				}
				z, err := gzip.NewReader(bytes.NewReader(small.Body.Bytes()))
				if err != nil {
					t.Fatal(err)
				}
				if got, err := io.ReadAll(z); err != nil || string(got) != want {
					t.Fatalf("does not unpack to the file: %v", err)
				}
				sum := sha256.Sum256([]byte(want))
				if !strings.Contains(address, "."+hex.EncodeToString(sum[:])[:12]+".") {
					t.Fatalf("%s is not named after its content", address)
				}
			})
		}
		t.Run(side+" other addresses", func(t *testing.T) {
			for _, path := range []string{"/admin/static/pronto-ui.js", "/admin/static/pronto-ui.000000000000.js", "/admin/static/", "/admin/static/../admin.go"} {
				// Act
				rec := serve(mux, page(path))

				// Assert
				if rec.Code == http.StatusOK || strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
					t.Errorf("%s: %d %v", path, rec.Code, rec.Header())
				}
			}
		})
	}
}

// Without personal sign-ins nothing of /admin is open, these files included.
func TestUI_FilesNeedThePasswordWithoutSignIn(t *testing.T) {
	// Arrange
	e := setup(t, nil)
	home := page("/admin")
	home.SetBasicAuth(Username, pw)
	address := uiFile(t, e.do(home).Body.String(), "pronto-ui.js")
	right, wrong := page(address), page(address)
	right.SetBasicAuth(Username, pw)
	wrong.SetBasicAuth(Username, "wrong")

	// Act
	in, none, bad := e.do(right), e.do(page(address)), e.do(wrong)

	// Assert
	if in.Code != http.StatusOK || none.Code != http.StatusUnauthorized || bad.Code != http.StatusUnauthorized {
		t.Fatalf("codes %d, %d, %d", in.Code, none.Code, bad.Code)
	}
	if h := bad.Header().Get("Cache-Control"); h != "no-store" || strings.Contains(bad.Body.String(), "customElements") {
		t.Fatalf("a refusal is kept (%q) or shows the file", h)
	}
}

func TestTeam_OneMenuPerPerson(t *testing.T) {
	// Arrange
	e := newTeamEnv(t)
	e.enrolled("second@example.com")
	staff := e.member("staff@example.com", people.RoleStaff, 3)
	staff.Name = `Som"<b>sri`
	invited := e.db.Add("invited@example.com", people.RoleStaff, "")
	invited.Accounts = []int64{3}

	for lang, want := range map[string][]string{
		"en": {`data-ask="Remove Som&#34;&lt;b&gt;sri?"`, `data-ask="Disable second@example.com?"`, `data-ask="Reset the code of second@example.com?"`, "More for staff@example.com", ">Cancel</button>"},
		"th": {`data-ask="นำ Som&#34;&lt;b&gt;sri ออก?"`, `data-ask="ปิดการใช้งาน second@example.com?"`, `data-ask="รีเซ็ตรหัสของ second@example.com?"`, "ตัวเลือกเพิ่มเติมสำหรับ staff@example.com", ">ยกเลิก</button>"},
	} {
		t.Run(lang, func(t *testing.T) {
			// Act
			r := page("/admin/team?account=3")
			r.AddCookie(&http.Cookie{Name: langCookie, Value: lang})
			body := e.open(t, r).Body.String()

			// Assert
			for _, w := range want {
				if !strings.Contains(body, w) {
					t.Errorf("no %s", w)
				}
			}
			menus := regexp.MustCompile(`(?s)<wa-dropdown [^>]*>.*?</wa-dropdown>`).FindAllString(body, -1)
			if len(menus) != 3 { // none for oneself
				t.Fatalf("%d menus, want 3", len(menus))
			}
			items, forms := map[string]bool{}, map[string]bool{}
			for _, menu := range menus {
				if !strings.Contains(menu[:strings.Index(menu, ">")], " hidden") {
					t.Error("a menu shows before the script has made it work")
				}
				for _, m := range regexp.MustCompile(`<wa-dropdown-item value="([^"]+)"`).FindAllStringSubmatch(menu, -1) {
					items[m[1]] = true
				}
			}
			// Each item sends one of the forms that work without script, after
			// asking. Resend does not ask, and stays a button outside the menu.
			for _, m := range regexp.MustCompile(`(?s)<form (?:id="([^"]+)" )?(method="post" action="/admin/team"[^>]*)>\s*<input type="hidden" name="action" value="(\w+)"`).FindAllStringSubmatch(body, -1) {
				if m[3] == "invite" {
					continue
				}
				if m[3] != "resend" {
					forms[m[1]] = true
				} else if button := `>` + map[string]string{"en": "Resend", "th": "ส่งอีกครั้ง"}[lang] + `<span class="visually-hidden">: invited@example.com`; !strings.Contains(body, button) {
					t.Error("no Resend button")
				}
				if asks := strings.Contains(m[2], "data-ask="); asks != (m[3] != "resend") {
					t.Errorf("%s asks first: %v", m[3], asks)
				}
			}
			if len(items) != 6 || len(forms) != 6 {
				t.Fatalf("%d items, %d forms, want 6", len(items), len(forms))
			}
			for id := range items {
				if !forms[id] {
					t.Errorf("the item %s sends no form", id)
				}
			}
			if strings.Contains(body, `Som"<b>sri`) {
				t.Error("a name is not escaped")
			}
		})
	}
}
