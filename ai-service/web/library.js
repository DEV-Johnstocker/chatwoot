// Takes the place of Web Awesome's two icon lists (build.mjs). Theirs fetch
// icons from fontawesome.com and turn text into HTML, which the pages forbid.
// Ours point into our own file; the page says where it is, because its address
// changes with its content. Issue: DEV-Johnstocker/chatwoot#1
const file = document.currentScript.dataset.icons
const from = (name) => ({ name, resolver: (icon) => `${file}#${icon}`, spriteSheet: true })

export const library_default_default = from('default')
export const library_system_default = from('system')
