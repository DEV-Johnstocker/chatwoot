// The shared movement rules: motion.html (styles) and static/pronto-motion.js.
// How they look is checked in a browser (../../pronto-motion.contract.md);
// these tests keep what a later page could break without anybody noticing.
// Issue: DEV-Johnstocker/chatwoot#1
package admin

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
)

func TestMotion_LoadsBeforeOurScriptOnEveryPage(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	owner := e.member("owner@example.com", people.RoleOwner, 3)
	tag := `<script src="` + uiPath("motion") + `" defer></script>`

	for name, body := range map[string]string{
		"sign-in":   serve(e.app, page("/admin/signin")).Body.String(),
		"inventory": e.open(t, owner, page("/admin/inventory")).Body.String(),
		"inbox":     e.open(t, owner, page("/admin/inbox")).Body.String(),
	} {
		// Act
		rules, own := strings.Index(body, tag), strings.Index(body, `src="/admin/static/admin.js"`)

		// Assert
		if rules < 0 || own < rules {
			t.Errorf("%s: motion at %d, admin.js at %d", name, rules, own)
		}
	}
	for side, mux := range map[string]*http.ServeMux{"team": e.mux, "client": e.app} {
		if rec := serve(mux, page(uiPath("motion"))); rec.Code != http.StatusOK || rec.Header().Get("Content-Security-Policy") != csp {
			t.Errorf("%s: %d %v", side, rec.Code, rec.Header())
		}
	}
}

// Whoever asks their device for less movement gets none of it: all that moves
// stands inside one media query, and the script asks before it plays.
func TestMotion_NothingMovesWhenLessMotionIsWanted(t *testing.T) {
	// Arrange
	src := readFile(t, "motion.html")
	const open = "@media (prefers-reduced-motion: no-preference) {"
	start := strings.Index(src, open)
	if start < 0 || strings.Count(src, open) != 1 {
		t.Fatal("want one block for movement")
	}
	end, depth := start+len(open), 1
	for ; depth > 0 && end < len(src); end++ {
		switch src[end] {
		case '{':
			depth++
		case '}':
			depth--
		}
	}

	// Act
	still := regexp.MustCompile(`(?s)/\*.*?\*/|\{\{/\*.*?\*/\}\}`).ReplaceAllString(src[:start]+src[end:], "")
	moves := regexp.MustCompile(`animation\s*:|transition\s*:|transform\s*:|@keyframes|@view-transition`).FindAllString(still, -1)

	// Assert
	if len(moves) > 0 {
		t.Errorf("moves for everybody: %v", moves)
	}
	if js := readFile(t, "static/pronto-motion.js"); !strings.Contains(js, "(prefers-reduced-motion: reduce)") || strings.Count(js, ".animate(") != 1 {
		t.Error("the script must play everything through one function that asks first")
	}
}

func TestMotion_ScriptHasNoUnsafeSinks(t *testing.T) {
	// Arrange
	banned := regexp.MustCompile(`innerHTML|outerHTML|insertAdjacentHTML|document\.write|\beval\(|new Function|cssText`)

	// Act
	found := banned.FindAllString(readFile(t, "static/pronto-motion.js"), -1)

	// Assert
	if len(found) > 0 {
		t.Errorf("pronto-motion.js uses %v", found)
	}
}

// The moving colour behind the sign-in card goes on for longer than five
// seconds, so a person must be able to stop it (WCAG 2.2.2).
func TestMotion_SignInBackgroundCanBeStopped(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	thai := page("/admin/signin")
	thai.AddCookie(&http.Cookie{Name: "admin_lang", Value: "th"})
	plays := map[string]string{"Pause background": "Play background", "หยุดพื้นหลัง": "เล่นพื้นหลัง"}

	for want, r := range map[string]*http.Request{"Pause background": page("/admin/signin"), "หยุดพื้นหลัง": thai} {
		// Act
		body := serve(e.app, r).Body.String()

		// Assert
		if !strings.Contains(body, `<div class="aura" aria-hidden="true">`) ||
			!strings.Contains(body, `<button type="button" class="small aura-stop" data-play="`+plays[want]+`" hidden>`+want+`</button>`) {
			t.Errorf("no background or no way to stop it: %s", want)
		}
	}
}

func TestMotion_InventoryNamesWhatMayChange(t *testing.T) {
	// Arrange
	src := readFile(t, "inventory.html")

	// Act and Assert
	for _, want := range []string{`<tr data-mark="item-{{.ID}}">`, `<li data-mark="count-all">`, `<li data-mark="count-{{.Status}}">`} {
		if !strings.Contains(src, want) {
			t.Errorf("inventory.html lacks %s", want)
		}
	}
}

// The dots of the Inbox need these marks in the page. Without one of them no
// page fails: a dot is only wrong, missing or shown for another business.
func TestMotion_InboxHasTheMarksTheDotsNeed(t *testing.T) {
	// Arrange
	page, script := readFile(t, "inbox.html"), readFile(t, "static/admin.js")

	for mark, use := range map[string]string{
		`data-account="{{.AccountID}}"`: `main.dataset.account`,
		`data-calls="{{.}}"`:            `row.dataset.calls`,
		`data-list-off`:                 `[data-list-off]`,
		`data-part="problem"`:           `[data-part="problem"]`,
		`data-pages="before"`:           `[data-pages="before"]`,
		`data-pages="next"`:             `[data-pages="next"]`,
	} {
		// Act
		inPage, inScript := strings.Contains(page, mark), strings.Contains(script, use)

		// Assert
		if !inPage || !inScript {
			t.Errorf("%s: in the page %v, used by the script %v", mark, inPage, inScript)
		}
	}
}
