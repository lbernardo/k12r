// vite build empties dist/; the embedded Go package needs dist/.gitkeep to exist.
import { writeFileSync } from 'node:fs'

writeFileSync(new URL('../dist/.gitkeep', import.meta.url), '')
