package profile

import (
	"strings"
	"unicode/utf8"
)

// negationWindow is how many characters before a particle are read for a
// word that forbids it ("ห้ามใช้ "ครับ"", "never ค่ะ").
const negationWindow = 20

// negations forbid the particle that follows them.
var negations = []string{"ห้าม", "ไม่ใช้", "ไม่ต้อง", "never", "don't", "do not", "avoid", "not "}

// SpeaksAsWoman reports whether the tone tells the bot to speak as a woman in
// Thai: it asks for ค่ะ/คะ more often than for ครับ. A particle the tone forbids
// does not count, so "ใช้ ค่ะ ห้ามใช้ ครับ" is a woman's voice. With no
// particle, or a tie, the answer is false: the shared fixed messages already
// speak as a man (ครับ). Issue: DEV-Johnstocker/chatwoot#1
func (p Profile) SpeaksAsWoman() bool {
	woman := particles(p.Tone, "ค่ะ") + particles(p.Tone, "คะ")
	man := particles(p.Tone, "ครับ")
	return woman > man
}

// particles counts the times tone asks for particle: not inside a longer word
// (คะแนน) and not right after a word that forbids it.
func particles(tone, particle string) int {
	n := 0
	for from := 0; ; {
		i := strings.Index(tone[from:], particle)
		if i < 0 {
			return n
		}
		at := from + i
		from = at + len(particle)
		if next, _ := utf8.DecodeRuneInString(tone[from:]); thaiLetter(next) {
			continue
		}
		if forbids(tone[:at]) {
			continue
		}
		n++
	}
}

// forbids reports whether the text just before a particle forbids it: one of
// the negations in the last negationWindow characters of the same sentence.
func forbids(before string) bool {
	if cut := strings.LastIndexAny(before, ".;\n"); cut >= 0 {
		before = before[cut+1:]
	}
	runes := []rune(before)
	if len(runes) > negationWindow {
		runes = runes[len(runes)-negationWindow:]
	}
	window := strings.ToLower(string(runes))
	for _, w := range negations {
		if strings.Contains(window, w) {
			return true
		}
	}
	return false
}

// thaiLetter reports a Thai consonant, vowel or tone mark.
func thaiLetter(r rune) bool {
	return r >= 0x0E01 && r <= 0x0E4E
}
