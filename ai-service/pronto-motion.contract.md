# Pronto movement: shared rules — contract

One set of movement rules for every `/admin` page, and colour that glides
in behind the sign-in card. Issue: DEV-Johnstocker/chatwoot#1. Decisions: `docs/decisions.md`
("Movement on the pages").

## Scope

| Part | Where |
|---|---|
| Styles: buttons, cards, menu mark, what opens or arrives, page to page | `internal/admin/motion.html` |
| Rows that slide, colour on what changed, a pressed button that works | `internal/admin/static/pronto-motion.js` |
| The Inbox: sliding rows, the dot, new messages, a reader who scrolled up, a hand in the list | `redraw` and around it in `internal/admin/static/admin.js` |
| What a form of the page may change (`data-mark`) | `internal/admin/inventory.html` |

A new page gets the styles by its class names. To mark what a save changed, give
the element `data-mark="NAME"`, a name that stays the same from page to page.

## Exclusions

- "The bot is writing" in the Inbox (no record of it exists for the page).
- Dots shared between tabs, devices or people.
- Changes to what a form does or who may use it.

## Acceptance gates

1. `go test ./internal/admin -run TestMotion`: loaded on every page and on both
   addresses, nothing moves outside the one block for devices that allow it, no
   unsafe sinks, the background rests within five seconds.
2. The whole suite, `go vet` and `gofmt` as in `AGENTS.md`.
3. In a browser at 1280 px light, 390 px dark in Thai, and 1280 px with reduced
   motion: no errors and no sideways scroll; the background glides
   in and rests; a chat that comes to need a person is coloured and keeps its
   dot over a reload until opened; a bot's chat gets none; a reader who scrolled
   up stays there and is told; the list waits for a hand in it; a pressed button
   works until the next page; only the changed row is coloured. With reduced
   motion the same marks appear and nothing is played.

## Evidence

2026-12-24, LOCAL, against a stand-in for Chatwoot with invented people: gates
1 and 2 pass (615 tests of the admin pages, 57 other packages with the race
detector). Gate 3 passes in Chrome: 86 checks in the three settings.
A first review found six faults, among them a dot that any
form took away and no dot in the view "Needs a person"; they are fixed, with 15
checks in Chrome for the dots. A design review found eight, seven are fixed (a
row that looked broken on a phone, the focus lost after a save, no dot when a
waiting customer writes again, a jump when the background stops, and three
small ones), with 20 checks. Left: after a change to a plot far down, the page
opens at the top; the message names the plot. Not tried:
Safari, Firefox, a real phone, a screen reader, a real Chatwoot.

2026-12-25: the owner found the button that stopped the background needless, so
the colour now glides in for 4.5 seconds and rests. Gates 1 and 2 pass again
(615 and 57). Gate 3: 88 checks in Chrome in the three settings.
