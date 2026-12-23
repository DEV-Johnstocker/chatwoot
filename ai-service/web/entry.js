// What goes into the packed file: only the parts a page uses. A part added here
// may bring new texts (th.js) and icons (icons.mjs); the Go tests name the ones
// that are missing. Issue: DEV-Johnstocker/chatwoot#1
import './th.js'
import '@awesome.me/webawesome/dist/components/dropdown/dropdown.js'
import '@awesome.me/webawesome/dist/components/dropdown-item/dropdown-item.js'
import '@awesome.me/webawesome/dist/components/dialog/dialog.js'
