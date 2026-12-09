// A go.mod inside node_modules makes it a separate Go module, so `go list ./...`
// and `go vet ./...` never wander into npm packages that ship .go files.
import { existsSync, writeFileSync } from 'node:fs'

const dir = new URL('../node_modules/', import.meta.url)
if (existsSync(dir)) {
  writeFileSync(new URL('go.mod', dir), 'module k12r.invalid/node_modules\n')
}
