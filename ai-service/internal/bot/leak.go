package bot

import (
	"regexp"
	"strings"
	"unicode"
)

// Models sometimes send their own working notes with the answer: a draft label
// ("ตอบว่า: …") or an English note to themselves ("Let me reply in Thai only,
// customer wrote Thai."). A customer who wrote Thai must never see either.
// Issue: DEV-Johnstocker/chatwoot#1
var (
	// draftLabel is a label the model put in front of its answer.
	draftLabel = regexp.MustCompile(`(?i)^\s*(ตอบว่า|คำตอบ|final answer|answer|reply)\s*[:：]\s*`)
	// nonThaiRun is a stretch of one line with no Thai letters in it.
	nonThaiRun = regexp.MustCompile(`[^\p{Thai}\n]+`)
	// latinWord counts English words in a run.
	latinWord = regexp.MustCompile(`[A-Za-z][A-Za-z']*`)
	// planningWords are what a note to itself says, never a reply to a customer.
	planningWords = regexp.MustCompile(`(?i)\b(let me|let's|i will|i'll|i should|i need|i must|i'm going|i am going|the customer|customer (wrote|asked|said|is|wants)|reply in|respond in|answer in|in thai only|note:|draft)\b`)
)

// minPlanningWords keeps short English phrases (product names, "Auto Cut")
// out of reach: a working note is a sentence.
const minPlanningWords = 4

// dropPlanningLeak removes a draft label and English working notes from a
// reply to a customer who wrote Thai, and reports whether it removed any.
// When the reply opens with a draft label, the model wrote a draft, a note and
// then the answer it meant to send, so only the text after the last note is
// kept. Otherwise each note is cut out and the rest stays.
func dropPlanningLeak(reply, customer string) (string, bool) {
	if !strings.ContainsFunc(customer, isThai) {
		return reply, false
	}
	labelled := draftLabel.MatchString(reply)
	body := draftLabel.ReplaceAllString(reply, "")
	notes := planningNotes(body)
	if !labelled && len(notes) == 0 {
		return reply, false
	}
	if labelled && len(notes) > 0 {
		if final := body[notes[len(notes)-1][1]:]; strings.ContainsFunc(final, isThai) {
			return tidySpaces(final), true
		}
	}
	return tidySpaces(cutRanges(body, notes)), true
}

// planningNotes finds the [start, end) ranges of English working notes.
func planningNotes(s string) [][]int {
	var notes [][]int
	for _, r := range nonThaiRun.FindAllStringIndex(s, -1) {
		run := s[r[0]:r[1]]
		if strings.Contains(run, "http") || len(latinWord.FindAllString(run, -1)) < minPlanningWords {
			continue
		}
		if planningWords.MatchString(run) {
			notes = append(notes, r)
		}
	}
	return notes
}

// cutRanges replaces each range with one space.
func cutRanges(s string, ranges [][]int) string {
	var b strings.Builder
	last := 0
	for _, r := range ranges {
		b.WriteString(s[last:r[0]])
		b.WriteString(" ")
		last = r[1]
	}
	b.WriteString(s[last:])
	return b.String()
}

func isThai(r rune) bool { return unicode.Is(unicode.Thai, r) }
