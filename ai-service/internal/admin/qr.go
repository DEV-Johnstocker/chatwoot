// The QR code of the one-time code set-up. The link in it holds the person's
// secret, so it is drawn here, inside the page: never by an outside service,
// and never as an image with an address of its own.
// Issue: DEV-Johnstocker/chatwoot#1
package admin

import (
	"fmt"
	"html/template"
	"strings"

	"rsc.io/qr"
)

// qrQuiet is the empty border scanners need, in modules (ISO/IEC 18004).
const qrQuiet = 4

// qrSVG draws text as black on white in either theme: scanners expect that, and
// many cannot read a light code on a dark page. The page gives it its text
// alternative. Only numbers from the encoder reach the markup.
func qrSVG(text string) (template.HTML, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", err
	}
	var dark strings.Builder
	for y := range code.Size {
		for x := 0; x < code.Size; x++ {
			start := x
			for code.Black(x, y) {
				x++
			}
			if x > start {
				fmt.Fprintf(&dark, "M%d %dh%dv1h-%dz", start+qrQuiet, y+qrQuiet, x-start, x-start)
			}
		}
	}
	side := code.Size + 2*qrQuiet
	return template.HTML(fmt.Sprintf(`<svg viewBox="0 0 %d %d" aria-hidden="true" shape-rendering="crispEdges"><path fill="#fff" d="M0 0h%dv%dH0z"/><path fill="#000" d="%s"/></svg>`,
		side, side, side, side, dark.String())), nil
}
