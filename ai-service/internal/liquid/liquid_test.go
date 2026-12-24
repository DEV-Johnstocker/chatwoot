package liquid

import (
	"encoding/json"
	"math/rand/v2"
	"os"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

var cases = map[string]string{
	"": "",
	"สวัสดีค่ะ 1,900 บาท":    "สวัสดีค่ะ 1,900 บาท",
	"{one} } }} %} { a":      "{one} } }} %} { a",
	"{":                      "{",
	"{{contact.email}}":      "{ {contact.email}}",
	"{% for i in (1..3) %}":  "{ % for i in (1..3) %}",
	"{{{x}}}":                "{ { {x}}}",
	"{{{{":                   "{ { { {",
	"{{%":                    "{ { %",
	"{{-x-}}{%-y-%}":         "{ {-x-}}{ %-y-%}",
	"{ {x}} { %y%}":          "{ {x}} { %y%}",
	"{{ไทย}}{%ไทย%}":         "{ {ไทย}}{ %ไทย%}",
	"`{{x}}`":                "`{ {x}}`",
	"{`a`}":                  "{ `a`}",
	"{`{%`":                  "{ `{ %`",
	"{% endraw %}{{x}}":      "{ % endraw %}{ {x}}",
	"{% raw %}":              "{ % raw %}",
	"{%":                     "{ %",
	"{{":                     "{ {",
	"{\n{x}}":                "{\n{x}}",
	"{\u200b{x}}":            "{\u200b{x}}",
	`{\{x}} {\%x%}`:          `{\{x}} {\%x%}`,
	"&#123;{x}} {&#123;x}}":  "&#123;{x}} {&#123;x}}",
	"\\1 \\0 `\\1` {{\\1}} ": "\\1 \\0 `\\1` { {\\1}} ",
}

func TestPlain_NothingIsLeftToRun(t *testing.T) {
	for in, want := range cases {
		if got := Plain(in); got != want {
			t.Errorf("Plain(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPlain_AfterJoiningOrCutting(t *testing.T) {
	// Arrange: each piece alone is harmless.
	pieces := []string{"{", "{x}}", "{", "% for i in (1..3) %}", "a{", "`b`"}

	// Act
	got := Plain(strings.Join(pieces, ""))
	again := Plain(got)

	// Assert
	if starts.MatchString(got) || again != got {
		t.Errorf("joined = %q, again = %q", got, again)
	}
	for i := range got { // whatever is cut off the end or the start
		if starts.MatchString(got[:i]) || starts.MatchString(got[i:]) {
			t.Errorf("cut at %d leaves a pair in %q", i, got)
		}
	}
}

var (
	starts = regexp.MustCompile("\\{[{%`]")
	code   = regexp.MustCompile("(?s)`(.*?)`") // modified_liquid_content in Chatwoot
)

// As Chatwoot changes the text before it renders it, the only template parts
// are the ones Chatwoot adds.
func TestPlain_AsChatwootWrapsIt(t *testing.T) {
	for _, in := range generated(20000) {
		// Act
		out := Plain(in)
		wrapped := code.ReplaceAllString(out, "{% raw %}`$1`{% endraw %}")

		// Assert
		rest := strings.NewReplacer("{% raw %}`", "", "`{% endraw %}", "").Replace(wrapped)
		if starts.MatchString(rest) || strings.Contains(wrapped, "{{") {
			t.Fatalf("%q became %q, wrapped %q", in, out, wrapped)
		}
		if strings.ReplaceAll(out, " ", "") != strings.ReplaceAll(in, " ", "") || !utf8.ValidString(out) {
			t.Fatalf("%q became %q: more than spaces changed", in, out)
		}
	}
}

// generated is text made of the pieces that matter to Liquid.
func generated(n int) []string {
	parts := []string{"{", "{", "{", "}", "}", "%", "%", "`", "`", "-", " ", "\n", "\\", "\r\n",
		"raw", "endraw", "for i in (1..2)", "endfor", "assign x = 1", "contact.name", "#", "ก", "\u200b", "'", "\"", "|"}
	r := rand.New(rand.NewPCG(1, 2))
	out := make([]string, n)
	for i := range out {
		for range 1 + r.IntN(14) {
			out[i] += parts[r.IntN(len(parts))]
		}
	}
	return out
}

// TestPlain_WriteCases writes the cases for a check with the real Liquid gem,
// which CI does not have: LIQUID_CASES=<file> go test ./internal/liquid.
func TestPlain_WriteCases(t *testing.T) {
	path := os.Getenv("LIQUID_CASES")
	if path == "" {
		t.Skip("LIQUID_CASES is not set")
	}
	list := generated(20000)
	for in := range cases {
		list = append(list, in)
	}
	type pair struct{ In, Out string }
	pairs := make([]pair, len(list))
	for i, in := range list {
		pairs[i] = pair{in, Plain(in)}
	}
	raw, err := json.Marshal(pairs)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}
