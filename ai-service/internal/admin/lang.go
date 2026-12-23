package admin

import (
	"fmt"
	"html/template"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The admin pages speak English or Thai. The English text is the key: tr
// returns the Thai line from the thai catalog (i18n_th.go) when the page is in
// Thai and the line has been translated, and the English text otherwise, so a
// page that is not translated yet still works. Issue: DEV-Johnstocker/chatwoot#1

const langCookie = "admin_lang"

const (
	langEN = "en"
	langTH = "th"
)

// langOf is the owner's choice from the switch, or else the browser's first
// language: Thai when it prefers Thai, English otherwise.
func langOf(r *http.Request) string {
	if c, err := r.Cookie(langCookie); err == nil && (c.Value == langEN || c.Value == langTH) {
		return c.Value
	}
	return preferredLang(r.Header.Get("Accept-Language"))
}

// preferredLang reads the highest-weighted language of an Accept-Language
// header (RFC 9110 §12.5.4). Ties keep the header's order.
func preferredLang(header string) string {
	best, bestQ := langEN, -1.0
	for _, part := range strings.Split(header, ",") {
		tag, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		q := 1.0
		if v, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
			if _, err := fmt.Sscanf(v, "%g", &q); err != nil {
				continue
			}
		}
		primary, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(tag)), "-")
		if primary == "" || primary == "*" || q <= bestQ {
			continue
		}
		bestQ = q
		best = langEN
		if primary == langTH {
			best = langTH
		}
	}
	return best
}

// setLang stores the language choice and returns to the page the switch was
// pressed on (only /admin paths, like the theme switch).
func (h *Handler) setLang(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	saveLang(w, r)
	http.Redirect(w, r, backTo(r.PostForm.Get("back"), r.PostForm.Get("account")), http.StatusSeeOther)
}

// saveLang keeps the parsed form's language choice in a cookie.
func saveLang(w http.ResponseWriter, r *http.Request) {
	c := &http.Cookie{Name: langCookie, Path: "/admin", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode}
	switch v := r.PostForm.Get("lang"); v {
	case langEN, langTH:
		c.Value, c.MaxAge = v, 365*24*60*60
	default: // follow the browser again
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// tr translates one English line into lang and fills in args (fmt verbs).
// A "|context" suffix tells apart lines that read the same in English but
// not in Thai ("Never|expires"); it is never shown.
func tr(lang, english string, args ...any) string {
	s, _, _ := strings.Cut(english, "|")
	if lang == langTH {
		if t, ok := thai[english]; ok {
			s = t
		}
	}
	switch {
	case len(args) == 0:
		return s
	case lang == langTH:
		s = spacedThai(s, args)
	default:
		s = fmt.Sprintf(s, args...)
	}
	return strings.ReplaceAll(s, "\x00", "") // a value may hold one, a page may not
}

// verb is one fmt verb as our lines use them: no argument numbers, no stars.
var verb = regexp.MustCompile(`%[-+# 0-9.]*[a-zA-Z%]`)

// spacedThai fills args into a Thai line. Thai is written without spaces
// between words, but a Latin word or a number next to Thai letters gets one:
// "เลือกแปลงในตาราง", "เลือก Plot ในตาราง". A business's own words decide which
// it is, so the line itself cannot. Only text values are spaced.
func spacedThai(format string, args []any) string {
	var b strings.Builder
	var last rune // the last letter written
	edge := false // a text value starts or ends here
	add := func(s string) {
		if s == "" {
			return
		}
		if first, _ := utf8.DecodeRuneInString(s); edge && needsSpace(last, first) {
			b.WriteByte(' ')
		}
		b.WriteString(s)
		last, _ = utf8.DecodeLastRuneInString(s)
		edge = false
	}
	end := 0
	for _, at := range verb.FindAllStringIndex(format, -1) {
		add(format[end:at[0]])
		end = at[1]
		v := format[at[0]:at[1]]
		if strings.HasSuffix(v, "%") {
			add("%")
			continue
		}
		var arg []any
		if len(args) > 0 {
			arg, args = args[:1], args[1:]
		}
		value := fmt.Sprintf(v, arg...)
		isText := false
		if len(arg) == 1 {
			_, isText = arg[0].(string)
		}
		edge = edge || isText
		add(value)
		edge = edge || isText
	}
	add(format[end:])
	return b.String()
}

// needsSpace reports a Thai letter next to a letter or number of another script.
func needsSpace(a, b rune) bool {
	thai := func(r rune) bool { return unicode.Is(unicode.Thai, r) }
	other := func(r rune) bool { return !thai(r) && (unicode.IsLetter(r) || unicode.IsDigit(r)) }
	return thai(a) && other(b) || other(a) && thai(b)
}

// thaiRun is Thai text with the spaces inside it.
var thaiRun = regexp.MustCompile(`\p{Thai}+(?:\s+\p{Thai}+)*`)

// markThai is s as HTML, escaped, with its Thai marked as Thai on an English
// page: a screen reader then reads a business's own words with a Thai voice.
func markThai(lang, s string) template.HTML {
	if lang == langTH {
		return template.HTML(template.HTMLEscapeString(s))
	}
	var b strings.Builder
	end := 0
	for _, at := range thaiRun.FindAllStringIndex(s, -1) {
		b.WriteString(template.HTMLEscapeString(s[end:at[0]]))
		b.WriteString(`<span lang="th">` + template.HTMLEscapeString(s[at[0]:at[1]]) + `</span>`)
		end = at[1]
	}
	b.WriteString(template.HTMLEscapeString(s[end:]))
	return template.HTML(b.String())
}

// thaiAttr marks a whole element, for one that can hold no other: an option.
func thaiAttr(lang, s string) template.HTMLAttr {
	if lang != langTH && thaiRun.MatchString(s) {
		return `lang="th"`
	}
	return ""
}

var thaiMonths = [...]string{"ม.ค.", "ก.พ.", "มี.ค.", "เม.ย.", "พ.ค.", "มิ.ย.", "ก.ค.", "ส.ค.", "ก.ย.", "ต.ค.", "พ.ย.", "ธ.ค."}

// stampIn is a short day and time ("12 Nov 03:52", or "12 พ.ย. 03:52").
func (h *Handler) stampIn(lang string, t time.Time) string {
	t = t.In(h.loc())
	if lang != langTH {
		return t.Format("2 Jan 15:04")
	}
	return fmt.Sprintf("%d %s %s", t.Day(), thaiMonths[t.Month()-1], t.Format("15:04"))
}

// dayIn is a date; Thai uses the Buddhist year, as Thai readers expect.
func (h *Handler) dayIn(lang string, t time.Time) string {
	t = t.In(h.loc())
	if lang != langTH {
		return t.Format("2 Jan 2006")
	}
	return fmt.Sprintf("%d %s %d", t.Day(), thaiMonths[t.Month()-1], t.Year()+543)
}

// dayMonthIn is a day of the last weeks, without the year: "23 Dec", "23 ธ.ค.".
func (h *Handler) dayMonthIn(lang string, t time.Time) string {
	t = t.In(h.loc())
	if lang != langTH {
		return t.Format("2 Jan")
	}
	return fmt.Sprintf("%d %s", t.Day(), thaiMonths[t.Month()-1])
}

// whenIn is a date and time.
func (h *Handler) whenIn(lang string, t time.Time) string {
	if lang != langTH {
		return h.when(t)
	}
	return h.dayIn(lang, t) + " " + t.In(h.loc()).Format("15:04")
}
