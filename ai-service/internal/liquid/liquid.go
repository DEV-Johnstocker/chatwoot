// Package liquid keeps text from being run as a template. Chatwoot renders the
// content of every outgoing message as a Liquid template, private notes
// included, with no limit on time or memory, and fills in the customer's
// details (app/models/concerns/liquidable.rb). The bot repeats what customers
// write, so a customer could have it run a loop that stops Chatwoot for every
// business.
//
// Issue: DEV-Johnstocker/chatwoot#1
package liquid

import "strings"

// Has reports whether s holds "{{" or "{%". What a person types is refused with
// it rather than changed behind their back.
func Has(s string) bool { return strings.Contains(s, "{{") || strings.Contains(s, "{%") }

// Plain is s with a space after each brace that could begin a template: "{{"
// becomes "{ {" and "{%" becomes "{ %". It stays readable and Chatwoot renders
// it to exactly itself. Give it the finished text, because joining two
// harmless pieces can form a pair.
//
// "{`" is broken too: Chatwoot puts "{% raw %}" in front of `code`, and a brace
// just before it would make "{{% raw %}" of the two. "{% raw %}" is not used
// here for the same reason that it does not protect Chatwoot: text can end it.
func Plain(s string) string {
	if !strings.Contains(s, "{") {
		return s
	}
	var out strings.Builder
	for i := range len(s) {
		out.WriteByte(s[i])
		if s[i] == '{' && i+1 < len(s) && strings.IndexByte("{%`", s[i+1]) >= 0 {
			out.WriteByte(' ')
		}
	}
	return out.String()
}
