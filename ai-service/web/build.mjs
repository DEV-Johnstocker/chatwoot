// Packs Web Awesome for the admin pages: npm ci && npm run build
// Writes the script, the styles and the icons to internal/admin/static, and
// SHA256SUMS over them and what they were made from. The Go tests check those
// sums, so a file changed by hand or a build forgotten fails CI without Node.
// Issue: DEV-Johnstocker/chatwoot#1
import { createHash } from 'node:crypto'
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import * as esbuild from 'esbuild'
import { iconFile } from './icons.mjs'

const web = dirname(fileURLToPath(import.meta.url))
const root = dirname(web)
const out = join(root, 'internal/admin/static')

// Web Awesome's own icon lists, by the source name each file carries: the file
// names are hashes. A list that is not found stops the build, because the pages
// would then ask fontawesome.com.
const theirLists = ['library.default.ts', 'library.system.ts']
const replaced = new Set()
const ownIcons = {
  name: 'own-icons',
  setup(build) {
    build.onLoad({ filter: /webawesome[\\/]dist[\\/]chunks[\\/].*\.js$/ }, ({ path }) => {
      const list = theirLists.find((name) => readFileSync(path, 'utf8').includes(`// src/components/icon/${name}`))
      if (!list) return undefined
      replaced.add(list)
      return { contents: `export * from ${JSON.stringify(join(web, 'library.js'))}`, resolveDir: web }
    })
  },
}

const common = { absWorkingDir: web, bundle: true, minify: true, write: false, metafile: true, charset: 'utf8', target: ['es2022', 'chrome111', 'safari16.4', 'firefox128'] }
const script = await esbuild.build({ ...common, entryPoints: ['entry.js'], format: 'iife', legalComments: 'eof', plugins: [ownIcons] })
const styles = await esbuild.build({ ...common, entryPoints: ['pronto.css'], legalComments: 'none' })
if (replaced.size !== theirLists.length) throw new Error(`icon lists replaced: ${[...replaced]}, want ${theirLists}`)

// The packages that ended up in the files. NOTICE must name each (Go test).
const packages = new Set()
for (const [file, { bytesInOutput }] of [script, styles].flatMap((r) => Object.values(r.metafile.outputs).flatMap((o) => Object.entries(o.inputs)))) {
  const name = file.match(/node_modules\/((?:@[^/]+\/)?[^/]+)\/(?!.*node_modules)/)?.[1]
  if (name && bytesInOutput > 0) packages.add(`${name}@${JSON.parse(readFileSync(join(web, 'node_modules', name, 'package.json'), 'utf8')).version}`)
}
const banner = `/*! Made by ai-service/web, do not edit. Licences: ai-service/NOTICE. Contains: ${[...packages].sort().join(', ')} */\n`

mkdirSync(out, { recursive: true })
writeFileSync(join(out, 'pronto-ui.js'), banner + script.outputFiles[0].text)
writeFileSync(join(out, 'pronto-ui.css'), banner + styles.outputFiles[0].text)
writeFileSync(join(out, 'pronto-icons.svg'), iconFile(join(root, 'internal/admin/navmenu.go')))

const made = ['pronto-icons.svg', 'pronto-ui.css', 'pronto-ui.js'].map((f) => `internal/admin/static/${f}`)
const from = ['build.mjs', 'entry.js', 'icons.mjs', 'library.js', 'package-lock.json', 'package.json', 'pronto.css', 'th.js'].map((f) => `web/${f}`)
const sums = [...made, ...from].map((f) => `${createHash('sha256').update(readFileSync(join(root, f))).digest('hex')}  ${f}\n`)
writeFileSync(join(web, 'SHA256SUMS'), sums.join(''))
