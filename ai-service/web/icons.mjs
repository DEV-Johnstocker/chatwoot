// The icon file: the menu's own icons, read from navmenu.go so there is one
// list, and the few the parts draw themselves, in the same style.
// Issue: DEV-Johnstocker/chatwoot#1
import { readFileSync } from 'node:fs'

const partIcons = {
  'check': 'M5 12.5l4.5 4.5L19 7.5',
  'chevron-down': 'M5 9l7 7 7-7',
  'chevron-right': 'M9 5l7 7-7 7',
  'more': 'M5 12h.01 M12 12h.01 M19 12h.01',
  'xmark': 'M6 6l12 12 M18 6L6 18',
}

function menuIcons(goFile) {
  const table = readFileSync(goFile, 'utf8').match(/var navIconPaths = map\[string\]string\{([\s\S]*?)\n\}/)
  if (!table) throw new Error(`no navIconPaths in ${goFile}`)
  return Object.fromEntries([...table[1].matchAll(/"([\w-]+)":\s*"([^"]+)"/g)].map((m) => [m[1], m[2]]))
}

export function iconFile(goFile) {
  const symbols = Object.entries({ ...menuIcons(goFile), ...partIcons }).map(([name, d]) =>
    `<symbol id="${name}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="${name === 'more' ? 3 : 1.9}" stroke-linecap="round" stroke-linejoin="round"><path d="${d}"/></symbol>`)
  return `<svg xmlns="http://www.w3.org/2000/svg">\n${symbols.join('\n')}\n</svg>\n`
}
