// Builds index.html from src/template.html and the two translations.
// Usage: node docs/site/build.mjs   (or: make docs-site)
import { readFileSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = dirname(fileURLToPath(import.meta.url))
const read = (f) => readFileSync(join(root, f), 'utf8')

const diagram = read('src/diagram.html').trim()
// Marker ids are document-wide: give each translation its own copy.
const doc = (f, tag) =>
  read(f).trim().replaceAll('<!--DIAGRAM-->', diagram.replaceAll('id="ar"', `id="ar-${tag}"`).replaceAll('#ar)', `#ar-${tag})`))

const out = read('src/template.html')
  .replace('<!--EN-->', () => doc('src/en.html', 'en'))
  .replace('<!--PT-->', () => doc('src/pt-BR.html', 'pt'))

writeFileSync(join(root, 'index.html'), out)
console.log(`docs/site/index.html written (${out.length} bytes)`)
