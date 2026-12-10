# k12r Fase 4b — Console web (SPA) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Entregar o console web do k12r: uma SPA React embutida no binário que substitui as páginas html/template e cobre login com MFA, Overview, Clusters, Users, Groups, Permissions (com preview), Audit Log, Meu perfil e Settings sobre a API da Fase 4a.

**Architecture:** A SPA vive em `web/` (React 19 + Vite 8 + Tailwind 4, yarn). `vite build` gera `web/dist`, que o pacote Go `web` embute com `//go:embed`. O `internal/api` serve os arquivos estáticos e devolve `index.html` para toda rota que não é API. Os templates HTML e os handlers de formulário saem. Erros do OIDC passam a redirecionar para `/login?error=…`. A SPA fala só JSON com `/api/v1/*`, com sessão por cookie e header `X-CSRF-Token`.

**Tech Stack:** React 19.3, react-router 7.18 (data router), @tanstack/react-query 5, Tailwind CSS 4 (CSS-first `@theme`), Radix (dialog, dropdown-menu, tabs), cmdk, lucide-react, `yaml`, `qrcode`, `@peculiar/x509` + WebCrypto, IBM Plex via @fontsource. Testes: Vitest 5 + Testing Library + jsdom, e Playwright para smoke. TypeScript 5.9. Go 1.26 para o servidor.

**Spec:** `docs/superpowers/specs/2026-12-08-k12r-design.md` (seções 5, 6 e 7). Depende do plano `docs/superpowers/plans/2026-12-08-k12r-phase4a-management-api.md`, que precisa estar implementado antes.

## Global Constraints

- Node: sempre **yarn** (`yarn`, `yarn add`, `yarn add -D`, `yarn install --frozen-lockfile`). Nunca `npm`/`npx`: use `yarn <bin>` para rodar binários locais.
- Go 1.26 (`go.mod` já declara). Nada de novas dependências Go.
- Commits em inglês, terminando com `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
- Versões (fixe com `^` na versão abaixo): react/react-dom `^19.3.1`, react-router `^7.18.7` (não use a 8.x), typescript `^5.9.3` (não use a 7.x), vite `^8.4.2`, @vitejs/plugin-react `^6.3.1`, tailwindcss e @tailwindcss/vite `^4.3.5`, @tanstack/react-query `^5.108.7`, @radix-ui/react-dialog `^1.3.4`, @radix-ui/react-dropdown-menu `^2.2.4`, @radix-ui/react-tabs `^1.2.4`, cmdk `^1.1.1`, lucide-react `^1.89.0`, clsx `^2.1.1`, yaml `^2.9.1`, qrcode `^1.5.4`, @types/qrcode `^1.5.6`, @peculiar/x509 `^3.1.0`, @fontsource/ibm-plex-sans `^5.3.1`, @fontsource/ibm-plex-sans-condensed `^5.3.1`, @fontsource/ibm-plex-mono `^5.3.2`, vitest `^5.1.2`, jsdom `^31.0.1`, @testing-library/react `^16.3.3`, @testing-library/user-event `^14.6.14`, @testing-library/jest-dom `^8.0.0`, @playwright/test `^1.65.2`, @types/react `^19.3.3`, @types/react-dom `^19.3.0`.
- Node 26 (arquivo `web/.nvmrc`). `yarn.lock` é versionado e o CI usa `--frozen-lockfile`.
- Os testes Go (`make test`) **não** dependem de Node: sem `web/dist/index.html`, o servidor serve uma página que manda rodar `make web-build`.
- Nada carregado de CDN: fontes, ícones e QR code são locais. A CSP proíbe script inline (`script-src 'self'`). Estilo inline é permitido (`style-src 'self' 'unsafe-inline'`) só porque o Radix injeta um `<style>` para travar o scroll dos dialogs. Mesmo assim, escreva estilos só com classes Tailwind, nunca com `style=`.
- Copy da interface em inglês, sentence case, verbos ativos ("Add cluster", "Delete user"). Erros dizem o que houve e o que fazer.
- Status sempre como cor **e** texto. Ações destrutivas pedem que se digite o nome do objeto.
- Antes de baixar navegadores do Playwright (`yarn playwright install chromium`, ~150 MB) pergunte ao usuário.

## Decisões desta fase

1. **SPA embutida.** `web/embed.go` (pacote `web`) embute `web/dist` com `//go:embed all:dist`. `web/dist/.gitkeep` é versionado e recriado depois de cada build (`scripts/keep-dist.mjs`). Assim o `go build` funciona sem Node.
2. **Servir a SPA.** Um handler sem método em `/` (o padrão menos específico do mux) faz quatro coisas:
   - `/api/…` desconhecido → 404 JSON;
   - método que não é GET/HEAD → 405;
   - arquivo existente em `dist` → serve, com `immutable` em `/assets/` e `no-cache` no resto;
   - qualquer outro caminho → `index.html` com `no-store`.

   Todas as respostas levam a CSP `default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'`.
3. **Fim das páginas HTML.** Saem:
   - `GET/POST /login`, `GET/POST /login/mfa`, `GET /` (home) e `POST /logout`;
   - `pages.go` e `templates/`.

   `safeNext`, `sameOrigin`, `oidcEnabled`, `checkLocalLogin` e `startSession` vão para `login.go`. O campo `Next` de `mfaChallenge` e o parâmetro `next` de `passwordStep` saem, porque só as páginas HTML os usavam.
4. **OIDC.** Toda falha no callback redireciona (303) para `/login?error=<código>&next=<next>`. Códigos:
   - `sso_expired`: cookie de fluxo ausente, inválido ou com `state` errado;
   - `sso_denied`: conta recusada (403);
   - `sso_failed`: erro do IdP, troca de código falhou ou erro interno.

   O audit continua gravando o status real (401/403/500).
5. **`/cli/login`** continua redirecionando para `/login?next=/cli/login?...`. A SPA trata `next` com a mesma regra do Go (`safeNext`). Destinos que são rotas do servidor (`/cli/`, `/auth/`) são abertos com navegação completa (`window.location.assign`).
6. **Login na SPA.** A tela de login usa:
   - `POST /api/v1/auth/login` → `ok` | `mfa_required` | `mfa_enrollment_required` (com `enrollment {secret, uri}`);
   - `POST /api/v1/auth/mfa {code}` para o segundo fator.

   O QR code do cadastro é gerado localmente (`qrcode` → SVG → `data:` URL; a CSP permite `img-src data:`).
7. **Sem Monaco nesta fase.** Ele chega com Resources na Fase 6. O preview de objetos usa `yaml.stringify` num `<pre>` mono. O editor de RolePermission é um formulário estruturado.
8. **Formulários sem biblioteca.** Usamos estado React e validação mínima no cliente (obrigatórios, nome DNS-1123); o servidor valida o resto. Um 422 traz `details.causes[] {field, message}`, que `ApiError.field()` liga ao campo.
9. **kubeconfig no navegador.** O navegador gera:
   - um par ECDSA P-256 (WebCrypto, chave exportável);
   - um CSR com `@peculiar/x509`, enviado em `POST /api/v1/certificates`;
   - um kubeconfig com um contexto `k12r-<cluster>` por cluster acessível, certificado e chave embutidos (`*-data`) e usuário `k12r@<host>[-<porta>]`, como a CLI.

   A chave privada não sai do navegador. O download é feito por Blob.
10. **Testes.** Vitest + Testing Library cobrem a lógica: cliente HTTP, `safeNext`, regras/conversão do editor, filtros do audit, kubeconfig, ConfirmDialog, TagInput, nav por papel e fluxo de login. As chamadas HTTP passam pelo mock `mockApi`.

    O Playwright faz um smoke contra `vite preview`, com a API simulada por `page.route`. O E2E completo contra o manager real fica para a Fase 7.
11. **Dev.** `yarn dev` (porta 5173) faz proxy de `/api`, `/auth`, `/cli`, `/ca.crt` e `/k8s` para `https://localhost:8443` (`K12R_API` sobrescreve), com `secure: false`. O header `Origin` é reescrito para o alvo, porque o login JSON exige Origin igual ao `--external-url`.

    O manager deve rodar com `--external-url https://localhost:8443`. O SSO em dev funciona só abrindo direto `https://localhost:8443`.
12. **Sem ESLint.** A barreira de qualidade é `tsc` estrito + testes. (YAGNI; dá para adicionar depois.)
13. **`node_modules` fora do módulo Go.** Um `postinstall` cria `web/node_modules/go.mod`, para que `go list ./...` e `go vet ./...` ignorem pacotes npm que tragam arquivos `.go`.

## Direção visual — "Operacional sóbrio"

Console de operação: denso, frio e calmo. Toda a ousadia fica num único elemento, a **trilha de acesso**.

**Paleta** (tokens CSS em `web/src/styles/index.css`, expostos ao Tailwind via `@theme inline`):

| Token | Light | Dark | Uso |
|---|---|---|---|
| `paper` | `#F4F6F9` | `#0B1020` | fundo da página |
| `surface` | `#FFFFFF` | `#121A2C` | tabelas, painéis, inputs |
| `raised` | `#EBEEF4` | `#18223A` | hover de linha, trilho de nav ativo |
| `ink` | `#0E1726` | `#DCE3EE` | texto principal |
| `muted` | `#56627A` | `#8D99B0` | texto secundário, cabeçalho de tabela |
| `line` | `#D9DEE7` | `#222C42` | bordas de 1px |
| `accent` | `#3B4BF2` | `#8C97FF` | **o único acento**: ação primária, foco, link, nav ativa |
| `accent-ink` | `#FFFFFF` | `#0B1020` | texto sobre o acento |
| `accent-soft` | `#E6E8FE` | `#1E2550` | fundo de seleção/chip ativo |
| `ok` | `#1F8A5F` | `#3CC68E` | Connected, Active, 2xx |
| `warn` | `#A86E00` | `#E2A93B` | Pending, 4xx |
| `danger` | `#C8323E` | `#F06A73` | Disconnected, 403, 5xx, ações destrutivas |
| `idle` | `#8A94A8` | `#6B7690` | desconhecido, desativado |

**Tipografia:**
- IBM Plex Sans Condensed 600 só nos títulos de página (24px, `tracking-tight`);
- IBM Plex Sans 400/500/600 no corpo (13px base nas tabelas, 14px em formulários);
- IBM Plex Mono 400/500 em tudo que é identificador do Kubernetes: nomes de objetos, verbos, recursos, namespaces, IDs, YAML e comandos.

A regra é: se dá para colar no `kubectl`, é mono.

**Layout:**

```
┌──────┬───────────────────────────────────────────────────────────┐
│ k12r │  ⌘K Search clusters and pages…              ◐  alice ▾    │  top bar 48px
│──────│───────────────────────────────────────────────────────────│
│ ▣ Ov │  Clusters                                    [Add cluster] │  page header
│ ▤ Cl │  4 clusters · 3 connected                                  │  (title + 1 linha)
│ ◉ Us │  ┌ filter ───────────┐                                     │
│ ◎ Gr │  NAME        STATUS        KUBERNETES  AGENT   HEARTBEAT   │  tabela densa,
│ ⚿ Pe │  dev         ● Connected   v1.36.2     0.4.0   12s ago     │  linhas de 36px
│ ☰ Au │  prod-br     ● Disconnect… v1.35.1     0.4.0   4m ago      │
│      │                                                            │
│ ⚙ Se │                                                            │
└──────┴───────────────────────────────────────────────────────────┘
 trilho de 56px com ícones e rótulo em tooltip; ≥1280px mostra rótulos (200px)
```

**Assinatura — a trilha de acesso.** Toda resposta a "por que esta pessoa tem acesso?" aparece como uma cadeia mono com separadores `→`. Cada segmento ganha um prefixo do tipo em `muted` e o último segmento em `accent`:

```
user alice → group devs → permission dev-edit → cluster dev
```

Ela aparece em quatro lugares: permissões efetivas do usuário, aba Access do cluster, preview da RolePermission e Overview. É o único elemento com cor de acento fora de botões e links.

**Movimento:** só transições de 120ms em hover, foco e abertura de drawer/dialog, desligadas em `prefers-reduced-motion`. Sem animação de entrada de página.

**Foco:** anel de 2px `accent` com offset de 2px, sempre visível no teclado (`focus-visible`).

## Mapa de arquivos

**Go:**
- Create `web/embed.go`: pacote `web`, `Dist() fs.FS`
- Create `web/dist/.gitkeep`
- Create `internal/api/spa.go` e `internal/api/spa_test.go`
- Modify `internal/api/server.go`: `Config.Web`, rotas
- Modify `internal/api/login.go`: recebe helpers de `pages.go`, remove HTML
- Modify `internal/api/login_test.go`: remove teste das páginas e ganha `TestAPILoginRecordsLastLogin`
- Modify `internal/api/oidc.go` e `internal/api/oidc_test.go`
- Delete `internal/api/pages.go`, `internal/api/pages_test.go` e `internal/api/templates/`
- Modify `internal/integration/access_test.go`: `stack.login` via JSON
- Modify `Dockerfile` e `.dockerignore`: estágio Node
- Modify `.gitignore`
- Modify `Makefile`: alvos `web-*`
- Create `.github/workflows/web.yml`
- Modify `README.md`

**Web:**
- `web/package.json`, `web/yarn.lock`, `web/.nvmrc`, `web/index.html`, `web/tsconfig.json`, `web/vite.config.ts`, `web/playwright.config.ts`
- `web/public/favicon.svg`
- `web/scripts/keep-dist.mjs`, `web/scripts/fence-node-modules.mjs`
- `web/src/main.tsx`: fontes, tema, `<App/>`
- `web/src/styles/index.css`: tokens e base
- `web/src/app/`:
  - `App.tsx`: providers e reação a 401
  - `router.tsx`: `routes` e `appRoutes`
  - `Shell.tsx`: trilho, top bar, `<Outlet/>`
  - `nav.ts`: itens e filtro por papel
  - `CommandPalette.tsx`: ⌘K
  - `UserMenu.tsx`, `ThemeToggle.tsx`, `NotFound.tsx`
- `web/src/lib/`:
  - `api.ts`, `types.ts`, `queryClient.ts`
  - `auth.tsx`: sessão, guardas de rota e `next`
  - `resources.ts`: hooks de CRUD
  - `theme.ts`, `time.ts`, `names.ts`, `labels.ts`, `download.ts`
  - `kubeconfig.ts`
- `web/src/ui/`:
  - `cn.ts`, `menu.ts`, `Mark.tsx`, `Button.tsx`, `Field.tsx`, `Status.tsx`, `DataTable.tsx`
  - `Dialog.tsx`, `ConfirmDialog.tsx`, `Drawer.tsx`, `TagInput.tsx`, `Tabs.tsx`, `Toast.tsx`
  - `CopyButton.tsx`, `CodeBlock.tsx`, `AccessPath.tsx`
  - `PageHeader.tsx`, `Section.tsx`, `EmptyState.tsx`, `ErrorBanner.tsx`, `Loading.tsx`
- `web/src/features/`:
  - `auth/`: `LoginPage.tsx`, `CodeInput.tsx`, `TotpEnrollment.tsx`, `messages.ts`
  - `kubeconfig/KubeconfigButton.tsx`
  - `overview/OverviewPage.tsx`
  - `clusters/`: `ClustersPage.tsx`, `ClusterDetailPage.tsx`, `ClusterFormPage.tsx`, `AgentInstall.tsx`, `agent.ts`
  - `users/`: `UsersPage.tsx`, `UserDetailPage.tsx`, `UserFormPage.tsx`, `SetPasswordDialog.tsx`, `AccountActions.tsx`
  - `groups/`: `GroupsPage.tsx`, `GroupDetailPage.tsx`, `GroupFormPage.tsx`
  - `permissions/`: `rules.ts`, `RulesEditor.tsx`, `PreviewResult.tsx`, `PermissionsPage.tsx`, `PermissionDetailPage.tsx`, `PermissionFormPage.tsx`
  - `audit/`: `filters.ts`, `AuditPage.tsx`, `AuditFilters.tsx`, `AuditEventDrawer.tsx`
  - `profile/`: `ProfilePage.tsx`, `PasswordSection.tsx`, `MfaSection.tsx`, `SessionsSection.tsx`
  - `settings/SettingsPage.tsx`
- `web/src/test/`: `setup.ts`, `mockApi.ts`, `render.tsx`, `fixtures.ts`
- `web/e2e/smoke.spec.ts`
- Os testes (`*.test.ts[x]`) ficam ao lado do código que testam.
---
### Task 1: Scaffold de `web/` — Vite, Tailwind, tokens, tema e embed

**Files:**
- Create: `web/package.json`, `web/.nvmrc`, `web/index.html`, `web/tsconfig.json`, `web/vite.config.ts`
- Create: `web/public/favicon.svg`, `web/scripts/keep-dist.mjs`, `web/scripts/fence-node-modules.mjs`
- Create: `web/src/main.tsx`, `web/src/styles/index.css`, `web/src/lib/theme.ts`, `web/src/lib/theme.test.ts`, `web/src/test/setup.ts`
- Create: `web/embed.go`, `web/dist/.gitkeep`
- Modify: `.gitignore`, `Makefile`

**Interfaces:**
- Consumes: nada.
- Produces:
  - `web.Dist() fs.FS` (Go): raiz com `index.html`, `assets/…` e arquivos de `public/`
  - `web/src/lib/theme.ts`:
    - `type ThemePreference = 'light' | 'dark' | 'system'` e `type Theme = 'light' | 'dark'`
    - `readPreference(): ThemePreference`, `resolveTheme(pref, prefersDark: boolean): Theme`
    - `applyTheme(pref?): Theme`, `setPreference(pref): Theme`, `watchSystemTheme(): () => void`
  - Classes Tailwind dos tokens: `bg-paper`, `bg-surface`, `bg-raised`, `text-ink`, `text-muted`, `border-line`, `bg-accent`, `text-accent`, `text-accent-ink`, `bg-accent-soft`, `text-ok`, `text-warn`, `text-danger`, `text-idle`, `bg-scrim`, `font-display`, `font-mono`, `text-2xs`
  - scripts yarn: `dev`, `typecheck`, `test`, `build`, `preview` (o `e2e` entra na Task 13)
  - alvos make: `web-install`, `web-build`, `web-test`, `web-dev`, `web-e2e`

- [ ] **Step 1: Create the package and install dependencies**

`web/package.json`:

```json
{
  "name": "k12r-web",
  "version": "0.0.0",
  "private": true,
  "type": "module",
  "engines": {
    "node": ">=26"
  },
  "scripts": {
    "postinstall": "node scripts/fence-node-modules.mjs",
    "dev": "vite",
    "typecheck": "tsc -p tsconfig.json",
    "test": "vitest run",
    "build": "tsc -p tsconfig.json && vite build && node scripts/keep-dist.mjs",
    "preview": "vite preview --port 4173 --strictPort"
  }
}
```

`web/.nvmrc`:

```
26
```

`web/scripts/fence-node-modules.mjs`:

```js
// A go.mod inside node_modules makes it a separate Go module, so `go list ./...`
// and `go vet ./...` never wander into npm packages that ship .go files.
import { existsSync, writeFileSync } from 'node:fs'

const dir = new URL('../node_modules/', import.meta.url)
if (existsSync(dir)) {
  writeFileSync(new URL('go.mod', dir), 'module k12r.invalid/node_modules\n')
}
```

`web/scripts/keep-dist.mjs`:

```js
// vite build empties dist/; the embedded Go package needs dist/.gitkeep to exist.
import { writeFileSync } from 'node:fs'

writeFileSync(new URL('../dist/.gitkeep', import.meta.url), '')
```

Instale (de dentro de `web/`):

```bash
cd web
yarn add react@^19.3.1 react-dom@^19.3.1 react-router@^7.18.7 @tanstack/react-query@^5.108.7 \
  @radix-ui/react-dialog@^1.3.4 @radix-ui/react-dropdown-menu@^2.2.4 @radix-ui/react-tabs@^1.2.4 \
  cmdk@^1.1.1 lucide-react@^1.89.0 clsx@^2.1.1 yaml@^2.9.1 qrcode@^1.5.4 @peculiar/x509@^3.1.0 \
  @fontsource/ibm-plex-sans@^5.3.1 @fontsource/ibm-plex-sans-condensed@^5.3.1 @fontsource/ibm-plex-mono@^5.3.2
yarn add -D typescript@^5.9.3 vite@^8.4.2 @vitejs/plugin-react@^6.3.1 tailwindcss@^4.3.5 @tailwindcss/vite@^4.3.5 \
  vitest@^5.1.2 jsdom@^31.0.1 @testing-library/react@^16.3.3 @testing-library/user-event@^14.6.14 \
  @testing-library/jest-dom@^8.0.0 @types/react@^19.3.3 @types/react-dom@^19.3.0 @types/qrcode@^1.5.6 @types/node
cd ..
```

Expected: `web/yarn.lock` criado e `web/node_modules/go.mod` presente.

- [ ] **Step 2: Add the TypeScript, Vite and HTML entry files**

`web/tsconfig.json`:

```json
{
  "compilerOptions": {
    "target": "ES2023",
    "lib": ["ES2023", "DOM", "DOM.Iterable"],
    "module": "ESNext",
    "moduleResolution": "bundler",
    "jsx": "react-jsx",
    "strict": true,
    "noEmit": true,
    "isolatedModules": true,
    "skipLibCheck": true,
    "noUnusedLocals": true,
    "noUnusedParameters": true,
    "noFallthroughCasesInSwitch": true,
    "noUncheckedIndexedAccess": true,
    "types": ["vite/client", "vitest/globals", "node"],
    "paths": { "@/*": ["./src/*"] }
  },
  "include": ["src", "e2e", "vite.config.ts", "playwright.config.ts"]
}
```

`web/vite.config.ts`:

```ts
/// <reference types="vitest/config" />
import { fileURLToPath, URL } from 'node:url'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// The manager the dev server talks to. It must run with --external-url set to
// this address: the JSON login only accepts requests whose Origin matches it.
const target = process.env.K12R_API ?? 'https://localhost:8443'
const proxied = ['/api', '/auth', '/cli', '/ca.crt', '/k8s']

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    assetsDir: 'assets',
    // The polyfill is an inline script, which the CSP forbids.
    modulePreload: { polyfill: false },
  },
  server: {
    port: 5173,
    strictPort: true,
    proxy: Object.fromEntries(
      proxied.map((path) => [path, { target, changeOrigin: true, secure: false, headers: { origin: target } }]),
    ),
  },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./src/test/setup.ts'],
    include: ['src/**/*.test.{ts,tsx}'],
    css: false,
  },
})
```

`web/index.html`:

```html
<!doctype html>
<html lang="en">
  <head>
    <meta charset="UTF-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1.0" />
    <meta name="color-scheme" content="light dark" />
    <link rel="icon" type="image/svg+xml" href="/favicon.svg" />
    <title>k12r</title>
  </head>
  <body>
    <div id="root"></div>
    <script type="module" src="/src/main.tsx"></script>
  </body>
</html>
```

`web/public/favicon.svg` (os três nós da trilha de acesso, no acento):

```svg
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32">
  <rect width="32" height="32" rx="7" fill="#0E1726"/>
  <path d="M8 16h16" stroke="#8C97FF" stroke-width="2.5" stroke-linecap="round"/>
  <circle cx="8" cy="16" r="3.5" fill="#DCE3EE"/>
  <circle cx="16" cy="16" r="3.5" fill="#DCE3EE"/>
  <circle cx="24" cy="16" r="3.5" fill="#8C97FF"/>
</svg>
```

- [ ] **Step 3: Add the design tokens**

`web/src/styles/index.css`:

```css
@import "tailwindcss";

@custom-variant dark (&:where([data-theme="dark"], [data-theme="dark"] *));

:root {
  --paper: #f4f6f9;
  --surface: #ffffff;
  --raised: #ebeef4;
  --ink: #0e1726;
  --muted: #56627a;
  --line: #d9dee7;
  --accent: #3b4bf2;
  --accent-ink: #ffffff;
  --accent-soft: #e6e8fe;
  --ok: #1f8a5f;
  --warn: #a86e00;
  --danger: #c8323e;
  --idle: #8a94a8;
  --scrim: rgb(14 23 38 / 0.45);
  color-scheme: light;
}

[data-theme="dark"] {
  --paper: #0b1020;
  --surface: #121a2c;
  --raised: #18223a;
  --ink: #dce3ee;
  --muted: #8d99b0;
  --line: #222c42;
  --accent: #8c97ff;
  --accent-ink: #0b1020;
  --accent-soft: #1e2550;
  --ok: #3cc68e;
  --warn: #e2a93b;
  --danger: #f06a73;
  --idle: #6b7690;
  --scrim: rgb(2 4 10 / 0.6);
  color-scheme: dark;
}

/* Only the k12r palette exists: Tailwind's default colors are removed. */
@theme {
  --color-*: initial;
  --font-sans: "IBM Plex Sans", ui-sans-serif, system-ui, sans-serif;
  --font-mono: "IBM Plex Mono", ui-monospace, "SFMono-Regular", monospace;
  --font-display: "IBM Plex Sans Condensed", "IBM Plex Sans", ui-sans-serif, sans-serif;
  --text-2xs: 0.6875rem;
  --text-2xs--line-height: 1rem;
}

@theme inline {
  --color-paper: var(--paper);
  --color-surface: var(--surface);
  --color-raised: var(--raised);
  --color-ink: var(--ink);
  --color-muted: var(--muted);
  --color-line: var(--line);
  --color-accent: var(--accent);
  --color-accent-ink: var(--accent-ink);
  --color-accent-soft: var(--accent-soft);
  --color-ok: var(--ok);
  --color-warn: var(--warn);
  --color-danger: var(--danger);
  --color-idle: var(--idle);
  --color-scrim: var(--scrim);
}

@layer base {
  body {
    @apply bg-paper font-sans text-sm text-ink antialiased;
  }
  :focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
  }
  ::selection {
    background: var(--accent-soft);
  }
  @media (prefers-reduced-motion: reduce) {
    *,
    ::before,
    ::after {
      transition-duration: 0ms !important;
      animation-duration: 0ms !important;
    }
  }
}
```

- [ ] **Step 4: Write the failing theme test**

`web/src/test/setup.ts`:

```ts
import '@testing-library/jest-dom/vitest'

// Tests run in jsdom by default; files marked `@vitest-environment node`
// (WebCrypto) have no window.
const browser = typeof window !== 'undefined'

// jsdom lacks these browser APIs; cmdk and the theme code need them.
if (browser) {
  if (!window.matchMedia) {
    window.matchMedia = (query: string) =>
      ({
        matches: false,
        media: query,
        onchange: null,
        addEventListener() {},
        removeEventListener() {},
        addListener() {},
        removeListener() {},
        dispatchEvent: () => false,
      }) as MediaQueryList
  }
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  }
  Element.prototype.scrollIntoView ??= function scrollIntoView() {}
}

afterEach(() => {
  if (browser) localStorage.clear()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})
```

`web/src/lib/theme.test.ts`:

```ts
import { applyTheme, readPreference, resolveTheme, setPreference } from './theme'

function prefersDark(matches: boolean) {
  vi.spyOn(window, 'matchMedia').mockReturnValue({
    matches,
    addEventListener() {},
    removeEventListener() {},
  } as unknown as MediaQueryList)
}

test('resolves the system preference', () => {
  expect(resolveTheme('system', true)).toBe('dark')
  expect(resolveTheme('system', false)).toBe('light')
  expect(resolveTheme('light', true)).toBe('light')
  expect(resolveTheme('dark', false)).toBe('dark')
})

test('reads only known preferences', () => {
  expect(readPreference()).toBe('system')
  localStorage.setItem('k12r.theme', 'dark')
  expect(readPreference()).toBe('dark')
  localStorage.setItem('k12r.theme', 'sepia')
  expect(readPreference()).toBe('system')
})

test('applies and stores the preference', () => {
  prefersDark(true)
  expect(applyTheme()).toBe('dark')
  expect(document.documentElement.dataset.theme).toBe('dark')

  expect(setPreference('light')).toBe('light')
  expect(localStorage.getItem('k12r.theme')).toBe('light')
  expect(document.documentElement.dataset.theme).toBe('light')

  setPreference('system')
  expect(localStorage.getItem('k12r.theme')).toBeNull()
  expect(document.documentElement.dataset.theme).toBe('dark')
})
```

- [ ] **Step 5: Run the test to verify it fails**

Run: `cd web && yarn test src/lib/theme.test.ts; cd ..`
Expected: FAIL — `Failed to resolve import "./theme"`.

- [ ] **Step 6: Implement the theme and the entry point**

`web/src/lib/theme.ts`:

```ts
export type ThemePreference = 'light' | 'dark' | 'system'
export type Theme = 'light' | 'dark'

const KEY = 'k12r.theme'

export function readPreference(): ThemePreference {
  const v = localStorage.getItem(KEY)
  return v === 'light' || v === 'dark' ? v : 'system'
}

export function resolveTheme(pref: ThemePreference, prefersDark: boolean): Theme {
  if (pref === 'system') return prefersDark ? 'dark' : 'light'
  return pref
}

const darkQuery = () => window.matchMedia('(prefers-color-scheme: dark)')

export function applyTheme(pref: ThemePreference = readPreference()): Theme {
  const theme = resolveTheme(pref, darkQuery().matches)
  document.documentElement.dataset.theme = theme
  return theme
}

export function setPreference(pref: ThemePreference): Theme {
  if (pref === 'system') localStorage.removeItem(KEY)
  else localStorage.setItem(KEY, pref)
  return applyTheme(pref)
}

// watchSystemTheme follows OS changes while the preference is "system".
export function watchSystemTheme(): () => void {
  const query = darkQuery()
  const onChange = () => {
    if (readPreference() === 'system') applyTheme('system')
  }
  query.addEventListener('change', onChange)
  return () => query.removeEventListener('change', onChange)
}
```

`web/src/main.tsx` (provisório; a Task 3 troca o conteúdo por `<App/>`):

```tsx
import '@fontsource/ibm-plex-sans/400.css'
import '@fontsource/ibm-plex-sans/500.css'
import '@fontsource/ibm-plex-sans/600.css'
import '@fontsource/ibm-plex-sans-condensed/600.css'
import '@fontsource/ibm-plex-mono/400.css'
import '@fontsource/ibm-plex-mono/500.css'
import './styles/index.css'

import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { applyTheme, watchSystemTheme } from '@/lib/theme'

applyTheme()
watchSystemTheme()

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <main className="p-8">
      <h1 className="font-display text-2xl font-semibold tracking-tight">k12r</h1>
    </main>
  </StrictMode>,
)
```

- [ ] **Step 7: Run the tests and the build**

Run: `cd web && yarn test && yarn build && ls dist dist/assets && cd ..`
Expected: 3 testes PASS; `dist/` com `index.html`, `favicon.svg`, `.gitkeep` e `assets/` (JS, CSS e as fontes `.woff2`).

- [ ] **Step 8: Embed the build in Go**

`web/embed.go`:

```go
// Package web embeds the built web console (web/dist).
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built console: index.html, assets/ and the public files.
// Without a build it only holds .gitkeep.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
```

Crie `web/dist/.gitkeep` vazio (o build já o recriou) e acrescente ao fim de `.gitignore`:

```gitignore

# Web console
web/node_modules/
web/dist/*
!web/dist/.gitkeep
web/test-results/
web/playwright-report/
```

No `Makefile`, depois do alvo `run`, acrescente:

```makefile
##@ Web console

WEB_DIR ?= web

.PHONY: web-install
web-install: ## Install the web console dependencies with yarn.
	cd $(WEB_DIR) && yarn install --frozen-lockfile

.PHONY: web-build
web-build: web-install ## Build the web console into web/dist (embedded by go build).
	cd $(WEB_DIR) && yarn build

.PHONY: web-test
web-test: web-install ## Typecheck and unit test the web console.
	cd $(WEB_DIR) && yarn typecheck && yarn test

.PHONY: web-dev
web-dev: ## Run the web console dev server against https://localhost:8443.
	cd $(WEB_DIR) && yarn dev

.PHONY: web-e2e
web-e2e: web-build ## Run the Playwright smoke tests of the web console.
	cd $(WEB_DIR) && yarn e2e
```

- [ ] **Step 9: Verify Go still builds without and with the console**

Run: `go build ./... && go vet ./web/ && git status --short web/ | head`
Expected: sem erros. `git status` mostra os fontes de `web/` e `web/dist/.gitkeep`, mas não `node_modules` nem os arquivos gerados em `dist/`.

- [ ] **Step 10: Commit**

```bash
git add .gitignore Makefile web/package.json web/yarn.lock web/.nvmrc web/index.html web/tsconfig.json web/vite.config.ts \
  web/public web/scripts web/src web/embed.go web/dist/.gitkeep
git commit -m "feat(web): scaffold the web console with Vite, Tailwind and design tokens

The console builds into web/dist, which the web package embeds so the
manager binary serves it. Light and dark themes follow the OS unless
the user picks one.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 2: Servidor — servir a SPA, remover as páginas HTML e redirecionar erros do SSO

**Files:**
- Create: `internal/api/spa.go`
- Create: `internal/api/spa_test.go`
- Modify: `internal/api/server.go`
- Modify: `internal/api/login.go`
- Modify: `internal/api/login_test.go`
- Modify: `internal/api/oidc.go`
- Modify: `internal/api/oidc_test.go`
- Modify: `internal/integration/access_test.go`
- Delete: `internal/api/pages.go`, `internal/api/pages_test.go`, `internal/api/templates/`
- Modify: `Dockerfile`, `.dockerignore`
- Create: `.github/workflows/web.yml`

**Interfaces:**
- Consumes: `web.Dist()` (Task 1). Da 4a: `jsonPost`, `passwordStep`, `mfaStep`, `failLogin`, `finishAPILogin`, `mfaChallenge` e os helpers de teste `jsonReq`, `decode`, `cookie`, `loginJSON`, `password`, `now`.
- Produces:
  - `api.Config.Web fs.FS`: a build do console; `nil` → `web.Dist()`
  - `(*Server).handleConsole`, registrado como `"/"`:
    - `/api/*` desconhecido → 404 `not_found`;
    - método que não é GET/HEAD → 405 `method_not_allowed`;
    - arquivo existente da build → servido (`/assets/*` com `immutable`, o resto com `no-cache`);
    - qualquer outro caminho → `index.html` (`no-store`), ou a página "console not built".
  - `loginError(w, r, next, code string)`: 303 para `/login?error=<code>[&next=<next>]`, com códigos `sso_expired`, `sso_denied` e `sso_failed`
  - Rotas removidas: `GET /`, `GET /login`, `POST /login`, `GET /login/mfa`, `POST /login/mfa`, `POST /logout`

- [ ] **Step 1: Write the failing SPA tests**

`internal/api/spa_test.go`:

```go
package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
)

func consoleEnv(t *testing.T, ui fstest.MapFS) *env {
	return newEnv(t, func(c *api.Config) { c.Web = ui })
}

func TestConsoleServesIndexForClientRoutes(t *testing.T) {
	e := consoleEnv(t, fstest.MapFS{
		"index.html":         {Data: []byte(`<!doctype html><div id="root"></div>`)},
		"assets/app-1a2b.js": {Data: []byte(`console.log("k12r")`)},
		"favicon.svg":        {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)},
		".gitkeep":           {},
	})
	for _, path := range []string{"/", "/login?next=%2Fcli%2Flogin", "/clusters/dev", "/index.html", "/.gitkeep"} {
		rec := e.do(httptest.NewRequest("GET", path, nil))
		h := rec.Header()
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `id="root"`) ||
			h.Get("Cache-Control") != "no-store" || h.Get("X-Frame-Options") != "DENY" ||
			!strings.Contains(h.Get("Content-Security-Policy"), "script-src 'self';") {
			t.Fatalf("%s: %d %v\n%s", path, rec.Code, h, rec.Body)
		}
	}

	rec := e.do(httptest.NewRequest("GET", "/assets/app-1a2b.js", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != `console.log("k12r")` ||
		rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		!strings.Contains(rec.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("asset: %d %v", rec.Code, rec.Header())
	}
	rec = e.do(httptest.NewRequest("GET", "/favicon.svg", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-cache" ||
		!strings.HasPrefix(rec.Header().Get("Content-Type"), "image/svg+xml") {
		t.Fatalf("favicon: %d %v", rec.Code, rec.Header())
	}
	for _, path := range []string{"/assets/missing.js", "/assets/", "/assets"} {
		if rec := e.do(httptest.NewRequest("GET", path, nil)); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, rec.Code)
		}
	}
	if rec := e.do(httptest.NewRequest("HEAD", "/users", nil)); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD: %d len=%d", rec.Code, rec.Body.Len())
	}
}

func TestConsoleLeavesAPIAndFormsAlone(t *testing.T) {
	e := consoleEnv(t, fstest.MapFS{"index.html": {Data: []byte(`<div id="root"></div>`)}})
	rec := e.do(httptest.NewRequest("GET", "/api/v1/does-not-exist", nil))
	if rec.Code != http.StatusNotFound || decode[apitypes.Error](t, rec).Code != "not_found" {
		t.Fatalf("unknown API path: %d %s", rec.Code, rec.Body)
	}
	// The old HTML form endpoints are gone.
	for _, path := range []string{"/login", "/login/mfa", "/logout"} {
		rec := e.do(httptest.NewRequest("POST", path, strings.NewReader("username=alice")))
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("POST %s: %d", path, rec.Code)
		}
	}
	if rec := e.do(httptest.NewRequest("GET", "/api/v1/auth/providers", nil)); rec.Code != http.StatusOK {
		t.Fatalf("real API routes still win: %d", rec.Code)
	}
}

func TestConsoleWithoutBuild(t *testing.T) {
	e := consoleEnv(t, fstest.MapFS{".gitkeep": {}})
	rec := e.do(httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "make web-build") {
		t.Fatalf("missing build: %d\n%s", rec.Code, rec.Body)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/api/ -run Console`
Expected: FAIL — `c.Web undefined (type *api.Config has no field or method Web)`.

- [ ] **Step 3: Implement the console handler**

`internal/api/spa.go`:

```go
package api

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// consoleCSP allows only the console's own files. Inline styles are allowed
// because Radix injects a <style> element to lock scrolling behind dialogs.
const consoleCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; " +
	"base-uri 'none'; form-action 'self'"

// consoleMissing is served when the binary was built without the console.
const consoleMissing = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>k12r</title></head>
<body><h1>k12r</h1>
<p>The web console is not part of this build. Run <code>make web-build</code> and build k12r again.</p>
<p>The API under <code>/api/v1</code> and the CLI keep working.</p>
</body></html>
`

// handleConsole serves the single-page web console: files of the build as
// they are, and index.html for every other path so client routes survive a
// reload. Unknown API paths get a JSON 404 instead of the page.
func (s *Server) handleConsole(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusNotFound, "not_found", "no such API endpoint")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "only GET and HEAD are allowed here")
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", consoleCSP)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "same-origin")

	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name != "" && name != "index.html" && fs.ValidPath(name) && !strings.HasPrefix(path.Base(name), ".") {
		if st, err := fs.Stat(s.cfg.Web, name); err == nil && !st.IsDir() {
			if strings.HasPrefix(name, "assets/") {
				h.Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				h.Set("Cache-Control", "no-cache")
			}
			http.ServeFileFS(w, r, s.cfg.Web, name)
			return
		}
	}
	if name == "assets" || strings.HasPrefix(name, "assets/") {
		http.NotFound(w, r)
		return
	}
	s.serveIndex(w, r)
}

func (s *Server) serveIndex(w http.ResponseWriter, r *http.Request) {
	body, err := fs.ReadFile(s.cfg.Web, "index.html")
	if err != nil {
		body = []byte(consoleMissing)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}
```

Em `internal/api/server.go`:

1. Importe `"io/fs"` e `webui "github.com/lbernardo/k12r/web"`.
2. No `Config`, depois de `RequireAdminMFA`, acrescente:

```go
	// Web is the built web console; nil uses the one embedded in the binary.
	Web fs.FS
```

3. Em `New`, junto aos outros defaults:

```go
	if cfg.Web == nil {
		cfg.Web = webui.Dist()
	}
```

4. Em `routes()`:
   - apague as linhas de `GET /{$}` (`handleHome`), `GET /login` (`handleLoginPage`), `POST /login` (`handleLogin`), `POST /logout` (`handleLogoutForm`), `GET /login/mfa` (`handleMFAPage`) e `POST /login/mfa` (`handleMFAForm`);
   - acrescente por último:

```go
	// Everything else is the web console. "/" is the least specific pattern,
	// so every route above wins over it.
	s.mux.HandleFunc("/", s.handleConsole)
```

- [ ] **Step 4: Remove the HTML pages**

1. Mova de `internal/api/pages.go` para o fim de `internal/api/login.go`, sem mudar o código:
   - `oidcEnabled`, `safeNext`, `sameOrigin`, `checkLocalLogin` e `startSession`;
   - os imports de que eles precisam: `crypto/subtle` só se `checkLocalLogin` o usar, `metav1`, `client`, `auth`, `audit` e `v1alpha1` se ainda faltarem.
2. Em `login.go`, apague `handleLogin`, `renderMFA`, `signInChallenge`, `handleMFAPage`, `handleMFAForm` e o tipo `mfaPage`. Tire `Next string` de `mfaChallenge` e o parâmetro `next` de `passwordStep`. Na chamada em `handleAPILogin`, remova o argumento `""`.
3. Apague `internal/api/pages.go`, `internal/api/pages_test.go` e o diretório `internal/api/templates/`:

```bash
git rm -q internal/api/pages.go internal/api/pages_test.go
git rm -rq internal/api/templates
```

4. Em `internal/api/login_test.go`:
   - apague `TestLoginPagesMFAStep`;
   - acrescente os testes abaixo, que preservam o que `TestLocalLogin` e `TestLoginRefusals` cobriam;
   - remova os imports que ficarem sem uso (`regexp`, `net/url`).

```go
func TestAPILoginRecordsLastLogin(t *testing.T) {
	e := newEnv(t)
	e.setPassword("alice", password)

	rec := e.do(loginJSON(t, "alice"))
	c := cookie(rec, auth.SessionCookie)
	if rec.Code != http.StatusOK || c == nil || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("login: %d cookie=%+v", rec.Code, c)
	}
	var alice v1alpha1.User
	_ = e.client.Get(context.Background(), types.NamespacedName{Name: "alice"}, &alice)
	if alice.Status.LastLogin == nil || !alice.Status.LastLogin.Time.Equal(now) {
		t.Fatalf("lastLogin = %v", alice.Status.LastLogin)
	}
	if alice.Status.Groups == nil {
		t.Fatal("the status patch must not wipe computed fields")
	}
}

func TestAPILoginRefusesUnusableAccounts(t *testing.T) {
	e := newEnv(t)
	e.setPassword("carol", password) // disabled
	for _, name := range []string{"carol", "dave", "ghost"} { // disabled, OIDC, unknown
		rec := e.do(loginJSON(t, name))
		if rec.Code != http.StatusUnauthorized || decode[apitypes.Error](t, rec).Code != "invalid_credentials" {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if e.sessions.Count() != 0 {
		t.Fatal("a refused login created a session")
	}
}
```

- [ ] **Step 5: Redirect SSO errors to the console**

Em `internal/api/oidc.go`, importe `"net/url"` e acrescente:

```go
// loginError sends the browser back to the console's sign-in page, which
// explains the error code: sso_expired, sso_denied or sso_failed.
func loginError(w http.ResponseWriter, r *http.Request, next, code string) {
	q := url.Values{"error": {code}}
	if next != "" && next != "/" {
		q.Set("next", next)
	}
	http.Redirect(w, r, "/login?"+q.Encode(), http.StatusSeeOther)
}
```

Em `handleOIDCCallback`:

1. Troque as duas chamadas `s.renderLogin(w, http.StatusBadRequest, "/", "Your sign-in session expired, try again.")` por `loginError(w, r, "", "sso_expired")`.
2. Troque o `fail` por:

```go
	fail := func(status int, username, reason string) {
		s.record(r, audit.TypeLoginFailed, username, status, map[string]any{"method": "oidc", "reason": reason})
		code := "sso_failed"
		if status == http.StatusForbidden {
			code = "sso_denied"
		}
		loginError(w, r, f.Next, code)
	}
```

3. Na falha de `startSession`, troque `s.renderLogin(w, http.StatusInternalServerError, f.Next, "Sign-in failed, try again.")` por `loginError(w, r, f.Next, "sso_failed")`.

- [ ] **Step 6: Rewrite the OIDC tests for redirects**

Substitua `internal/api/oidc_test.go` inteiro por:

```go
package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"testing"

	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/auth/oidctest"
)

func newOIDCEnv(t *testing.T, idp *oidctest.Provider, autoProvision bool) (*env, string) {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	base := "http://" + srv.Listener.Addr().String()
	o, err := auth.NewOIDC(context.Background(), auth.OIDCConfig{
		IssuerURL: idp.Issuer(), ClientID: "k12r", ClientSecret: "s3cret",
		RedirectURL: base + "/auth/oidc/callback", AutoProvision: autoProvision,
	})
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, func(c *api.Config) {
		c.ExternalURL = mustURL(t, base)
		c.OIDC = o
	})
	srv.Config.Handler = e.server
	srv.Start()
	t.Cleanup(srv.Close)
	return e, base
}

// ssoLogin drives a browser through /auth/oidc/start and returns the browser,
// with whatever session it got, and the console URL it landed on.
func ssoLogin(t *testing.T, base string) (*http.Client, *url.URL) {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	resp, err := browser.Get(base + "/auth/oidc/start?next=/clusters")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("landed on %s with %d", resp.Request.URL, resp.StatusCode)
	}
	return browser, resp.Request.URL
}

func whoAmI(t *testing.T, browser *http.Client, base string) string {
	t.Helper()
	resp, err := browser.Get(base + "/api/v1/me")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var me apitypes.Me
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&me) != nil {
		t.Fatalf("GET /api/v1/me: %d", resp.StatusCode)
	}
	return me.Username
}

func TestOIDCAutoProvisionsUser(t *testing.T) {
	idp := oidctest.New(t)
	e, base := newOIDCEnv(t, idp, true)

	if got := decode[apitypes.AuthProviders](t, e.do(httptest.NewRequest("GET", "/api/v1/auth/providers", nil))); !got.OIDC {
		t.Fatal("providers must offer SSO when OIDC is configured")
	}
	browser, landed := ssoLogin(t, base)
	if landed.Path != "/clusters" || whoAmI(t, browser, base) != "erin-example-com" {
		t.Fatalf("landed on %s", landed)
	}
	var u v1alpha1.User
	if err := e.client.Get(context.Background(), types.NamespacedName{Name: "erin-example-com"}, &u); err != nil {
		t.Fatal(err)
	}
	if u.Spec.Email != "erin@example.com" || u.Spec.AuthProvider != v1alpha1.AuthProviderOIDC ||
		len(u.Status.IdPGroups) != 1 || u.Status.IdPGroups[0] != "acme:eng" || u.Status.LastLogin == nil {
		t.Fatalf("provisioned user = %+v", u)
	}
	if ev, ok := e.audit.last(audit.TypeLogin); !ok || ev.Details["method"] != "oidc" {
		t.Fatalf("login event = %+v", ev)
	}
}

func TestOIDCMatchesExistingUserByEmail(t *testing.T) {
	idp := oidctest.New(t)
	idp.Email = "DAVE@acme.com"
	_, base := newOIDCEnv(t, idp, true)
	if browser, landed := ssoLogin(t, base); landed.Path != "/clusters" || whoAmI(t, browser, base) != "dave" {
		t.Fatalf("dave landed on %s", landed)
	}
}

func TestOIDCRefusals(t *testing.T) {
	denied := func(t *testing.T, landed *url.URL) {
		t.Helper()
		q := landed.Query()
		if landed.Path != "/login" || q.Get("error") != "sso_denied" || q.Get("next") != "/clusters" {
			t.Fatalf("landed on %s", landed)
		}
	}

	idp := oidctest.New(t)
	idp.Email = "alice@acme.com" // a local account
	e, base := newOIDCEnv(t, idp, true)
	_, landed := ssoLogin(t, base)
	denied(t, landed)
	if e.sessions.Count() != 0 {
		t.Fatal("no session may be created")
	}
	if ev, ok := e.audit.last(audit.TypeLoginFailed); !ok || ev.StatusCode != http.StatusForbidden {
		t.Fatalf("refusal not audited: %+v", ev)
	}

	idp2 := oidctest.New(t)
	idp2.Email = "stranger@example.com"
	_, base2 := newOIDCEnv(t, idp2, false)
	_, landed = ssoLogin(t, base2)
	denied(t, landed)

	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noRedirect.Get(base + "/auth/oidc/callback?state=forged&code=x")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login?error=sso_expired" {
		t.Fatalf("callback without flow cookie: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}
```

- [ ] **Step 7: Switch the integration login to the JSON API**

Em `internal/integration/access_test.go`, substitua o corpo da goroutine de `open` em `stack.login` por:

```go
		go func() {
			// /cli/login → 303 /login?next=… (no session yet): the console's sign-in page.
			resp, err := browser.Get(loginURL)
			if err != nil {
				t.Errorf("open login page: %v", err)
				return
			}
			resp.Body.Close()
			next, err := url.Parse(resp.Request.URL.Query().Get("next"))
			if err != nil || next.Path != "/cli/login" {
				t.Errorf("login page next = %q", resp.Request.URL.Query().Get("next"))
				return
			}
			// The console signs in with JSON…
			body, _ := json.Marshal(apitypes.LoginRequest{Username: username, Password: password})
			req, _ := http.NewRequest(http.MethodPost, s.url.JoinPath("api/v1/auth/login").String(), bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, err = browser.Do(req)
			if err != nil || resp.StatusCode != http.StatusOK {
				t.Errorf("sign in: %v %v", err, resp)
				return
			}
			resp.Body.Close()
			// …and opens next: /cli/login → 303 http://127.0.0.1:<port>/callback.
			resp, err = browser.Get(s.url.ResolveReference(next).String())
			if err != nil {
				t.Errorf("finish CLI login: %v", err)
				return
			}
			resp.Body.Close()
		}()
```

Acrescente os imports que faltarem (`bytes`, `encoding/json`, `github.com/lbernardo/k12r/internal/apitypes`). Atualize o comentário de `login` para "signs in like the web console would, and runs the CLI flow".

- [ ] **Step 8: Run the Go tests**

Run: `go build ./... && go test ./internal/api/... && go test ./internal/integration/ -run Access -count=1`
Expected: PASS. A integração usa testcontainers e envtest, como nas fases anteriores.

- [ ] **Step 9: Build the console into the image and add the web CI job**

`Dockerfile` (substitua inteiro):

```dockerfile
# Build the web console
FROM --platform=$BUILDPLATFORM node:26-alpine AS web
WORKDIR /web
COPY web/package.json web/yarn.lock web/.nvmrc ./
COPY web/scripts ./scripts
RUN yarn install --frozen-lockfile
COPY web/ ./
RUN yarn build

# Build the manager binary
FROM golang:1.26 AS builder
ARG TARGETOS
ARG TARGETARCH

WORKDIR /workspace
# Copy the Go Modules manifests
COPY go.mod go.mod
COPY go.sum go.sum
# cache deps before building and copying source so that we don't need to re-download as much
# and so that source changes don't invalidate our downloaded layer
RUN go mod download

# Copy the Go source (relies on .dockerignore to filter)
COPY . .
# The console is embedded by the web package.
COPY --from=web /web/dist ./web/dist

# Build
# the GOARCH has no default value to allow the binary to be built according to the host where the command
# was called. For example, if we call make docker-build in a local env which has the Apple Silicon M1 SO
# the docker BUILDPLATFORM arg will be linux/arm64 when for Apple x86 it will be linux/amd64. Therefore,
# by leaving it empty we can ensure that the container and binary shipped on it will have the same platform.
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build -a -o k12r ./cmd/k12r

# Use distroless as minimal base image to package the manager binary
# Refer to https://github.com/GoogleContainerTools/distroless for more details
FROM gcr.io/distroless/static:nonroot
WORKDIR /
COPY --from=builder /workspace/k12r .
USER 65532:65532

ENTRYPOINT ["/k12r", "manager"]
```

`.dockerignore` (substitua inteiro):

```
# More info: https://docs.docker.com/engine/reference/builder/#dockerignore-file
# Ignore everything by default and re-include only needed files
**

# Re-include Go source files (but not *_test.go)
!**/*.go
**/*_test.go

# Re-include Go module files
!go.mod
!go.sum

# Re-include the web console sources (built in its own stage)
!web/package.json
!web/yarn.lock
!web/.nvmrc
!web/index.html
!web/tsconfig.json
!web/vite.config.ts
!web/public/**
!web/scripts/**
!web/src/**
!web/dist/.gitkeep
web/node_modules/**
```

Descubra o SHA da action do Node para fixá-la como as outras do repositório:

```bash
gh api repos/actions/setup-node/commits/v6 --jq .sha
```

`.github/workflows/web.yml` (troque `<SHA-do-comando-acima>` pelo valor retornado e mantenha o comentário `# v6`):

```yaml
name: Web

on:
  push:
  pull_request:

permissions: {}

jobs:
  web:
    permissions:
      contents: read
    name: Web console
    runs-on: ubuntu-latest
    defaults:
      run:
        working-directory: web
    steps:
      - name: Clone the code
        uses: actions/checkout@de0fac2e4500dabe0009e67214ff5f5447ce83dd # v6.0.2
        with:
          persist-credentials: false

      - name: Setup Node
        uses: actions/setup-node@<SHA-do-comando-acima> # v6
        with:
          node-version-file: web/.nvmrc
          cache: yarn
          cache-dependency-path: web/yarn.lock

      - name: Install
        run: yarn install --frozen-lockfile

      - name: Typecheck
        run: yarn typecheck

      - name: Unit tests
        run: yarn test

      - name: Build
        run: yarn build
```

(A Task 13 acrescenta o Playwright a este job.)

- [ ] **Step 10: Check the image build**

Pergunte ao usuário antes de rodar o Docker. Com o ok:

Run: `make docker-build IMG=k12r:dev-4b`
Expected: a imagem é construída; o estágio `web` roda `yarn build`.

- [ ] **Step 11: Lint and commit**

Run: `make lint-fix && make test`

```bash
git add internal/api internal/integration/access_test.go Dockerfile .dockerignore .github/workflows/web.yml
git commit -m "feat(api): serve the web console and drop the HTML pages

Every non-API path now serves the embedded single-page console, and
SSO failures redirect to its sign-in page with an error code. The CLI
login keeps working through the console's JSON sign-in.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 3: Fundação do cliente — API, tipos, sessão e roteador

**Files:**
- Create: `web/src/lib/api.ts`, `web/src/lib/api.test.ts`
- Create: `web/src/lib/types.ts`
- Create: `web/src/lib/queryClient.ts`
- Create: `web/src/lib/auth.tsx`, `web/src/lib/auth.test.tsx`
- Create: `web/src/ui/cn.ts`, `web/src/ui/Loading.tsx`, `web/src/ui/ErrorBanner.tsx`, `web/src/ui/EmptyState.tsx`
- Create: `web/src/app/App.tsx`, `web/src/app/router.tsx`, `web/src/app/Shell.tsx` (provisório), `web/src/app/NotFound.tsx`
- Create: `web/src/test/mockApi.ts`, `web/src/test/render.tsx`, `web/src/test/fixtures.ts`
- Modify: `web/src/main.tsx`, `web/src/test/setup.ts`

**Interfaces:**
- Consumes: Task 1 (tokens, `applyTheme`).
- Produces:
  - `lib/api.ts`:
    - `class ApiError extends Error { status: number; code: string; causes: Cause[]; field(name): string | undefined }`
    - `setCsrfToken(t: string)`, `request<T>(method, path, body?, signal?)`
    - `api.get<T>(path, signal?)`, `api.post<T>(path, body?)`, `api.put<T>(path, body)`, `api.del<T>(path)`
    - `enc` (= `encodeURIComponent`)
  - `lib/types.ts`: todos os tipos de API abaixo (`Me`, `User`, `Group`, `RolePermission`, `ClusterObject`, `ClusterSummary`, `AuditEvent`, …)
  - `lib/queryClient.ts`: `makeQueryClient(onUnauthorized: () => void): QueryClient`, `isUnauthorized(e): boolean`
  - `lib/auth.tsx`:
    - `meKey`, `useMe()`, `useCurrentUser(): Me`, `isAdmin(me)`, `canRead(me)`
    - `safeNext(next)`, `isServerRoute(path)`, `goNext(next, navigate)`, `loginPath(location)`
    - `<RequireAuth>`, `<RequireRole role="admin"|"reader">`, `useLogout()`
  - `ui`:
    - `cn(...)`
    - `<Loading label?/>`, `<FullPageLoading/>`
    - `<ErrorBanner error onRetry?/>`, `<FullPageError error onRetry?/>`, `errorMessage(e): string`
    - `<EmptyState title body? action?/>`
  - `app/router.tsx`: `routes: RouteObject[]` e `createRouter()`. Os filhos autenticados ficam no array `appRoutes`, que as tasks seguintes completam.
  - `test/mockApi.ts`: `mockApi(routes)` → `{ calls }`; `reply(status, body?)`
  - `test/render.tsx`: `renderRoutes(routes, path)` → `{ user, router, qc, ...RenderResult }`
  - `test/fixtures.ts`: `viewer`, `admin`, `plain` (`Me`) e `clusters` (`ClusterSummary[]`)

- [ ] **Step 1: Add the API types**

`web/src/lib/types.ts`:

```ts
// Mirrors internal/apitypes and the CRDs in api/v1alpha1.

export type Role = 'admin' | 'viewer'
export type Provider = 'local' | 'oidc'

export interface Me {
  username: string
  email: string
  displayName?: string
  authProvider: Provider
  authMethod: string
  roles: Role[]
  groups: string[]
  clusters: string[]
  mfaEnabled: boolean
  mfaRequired: boolean
  csrfToken?: string
}

export interface List<T> {
  items: T[]
}

export interface ObjectMeta {
  name: string
  resourceVersion?: string
  uid?: string
  creationTimestamp?: string
  labels?: Record<string, string>
}

export interface Condition {
  type: string
  status: 'True' | 'False' | 'Unknown'
  reason?: string
  message?: string
  lastTransitionTime?: string
}

export interface Grant {
  user: string
  cluster: string
  rolePermission: string
  source: string // "direct", "group:<name>" or "request:<name>"
  expiresAt?: string
}

export interface User {
  metadata: ObjectMeta
  spec: {
    email: string
    displayName?: string
    authProvider?: Provider
    disabled?: boolean
    roles?: Role[]
    rolePermissions?: string[]
  }
  status?: {
    groups?: string[]
    idpGroups?: string[]
    effectivePermissions?: Omit<Grant, 'user'>[]
    lastLogin?: string
    mfaEnabled?: boolean
  }
}

export interface Group {
  metadata: ObjectMeta
  spec: {
    displayName?: string
    members?: string[]
    oidcGroups?: string[]
    rolePermissions?: string[]
  }
}

export interface PolicyRule {
  apiGroups?: string[]
  resources?: string[]
  verbs: string[]
  resourceNames?: string[]
}

export interface LabelSelectorRequirement {
  key: string
  operator: 'In' | 'NotIn' | 'Exists' | 'DoesNotExist'
  values?: string[]
}

export interface LabelSelector {
  matchLabels?: Record<string, string>
  matchExpressions?: LabelSelectorRequirement[]
}

export interface RolePermissionSpec {
  description?: string
  clusters: { names?: string[]; selector?: LabelSelector }
  namespaces: string[]
  clusterRoleRef?: string
  rules?: PolicyRule[]
  requestable?: boolean
  maxRequestDuration?: string
  approvers?: { users?: string[]; groups?: string[] }
}

export interface RolePermission {
  metadata: ObjectMeta
  spec: RolePermissionSpec
  status?: { matchedClusters?: string[]; conditions?: Condition[] }
}

export type ClusterPhase = 'Pending' | 'Connected' | 'Disconnected'

export interface ClusterObject {
  metadata: ObjectMeta
  spec: { displayName?: string; description?: string }
  status?: {
    phase?: ClusterPhase
    lastHeartbeat?: string
    kubernetesVersion?: string
    agentVersion?: string
    rbacSync?: { lastSyncTime?: string; appliedObjects?: number; error?: string }
    conditions?: Condition[]
  }
}

export interface ClusterSummary {
  name: string
  displayName?: string
  description?: string
  labels?: Record<string, string>
  phase: ClusterPhase | ''
  server: string
  accessible: boolean
  lastHeartbeat?: string
  kubernetesVersion?: string
  agentVersion?: string
}

export interface AgentInstall {
  cluster: string
  token: string
  tunnelAddress: string
  caCert: string
}

export interface Session {
  id: string
  createdAt: string
  expiresAt: string
  lastSeenAt: string
  sourceIP: string
  userAgent: string
  current: boolean
}

export interface AuditEvent {
  id: number
  time: string
  type: string
  username: string
  groups: string[]
  cluster?: string
  verb?: string
  resource?: string
  subresource?: string
  namespace?: string
  name?: string
  statusCode: number
  latencyMs: number
  sourceIP?: string
  userAgent?: string
  requestID?: string
  details: Record<string, unknown>
}

export interface AuditPage {
  items: AuditEvent[]
  next?: string
}

export interface Settings {
  externalURL: string
  tunnelAddress: string
  certTTL: string
  sessionTTL: string
  auditRetention: string
  auditFailClosed: boolean
  requireAdminMFA: boolean
  oidc: {
    enabled: boolean
    issuerURL?: string
    clientID?: string
    groupsClaim?: string
    scopes?: string[]
    autoProvision: boolean
  }
}

export type LoginStatus = 'ok' | 'mfa_required' | 'mfa_enrollment_required'

export interface MFAEnrollment {
  secret: string
  uri: string
}

export interface LoginResponse {
  status: LoginStatus
  enrollment?: MFAEnrollment
}

export interface AuthProviders {
  local: boolean
  oidc: boolean
}

export interface KubeObject {
  apiVersion?: string
  kind: string
  metadata: { name: string; namespace?: string }
  [field: string]: unknown
}

export interface RolePermissionPreview {
  matchedClusters: string[]
  grants: Grant[]
  objects: Record<string, KubeObject[]>
}

export interface Certificate {
  username: string
  certificate: string
  serverCA?: string
  expiresAt: string
  server: string
}
```

- [ ] **Step 2: Write the test helpers**

`web/src/test/mockApi.ts`:

```ts
// mockApi replaces fetch with a table of "METHOD /path" handlers. A handler is
// a JSON body (answered with 200) or a function returning a body or a Response.

export interface Call {
  method: string
  path: string
  body: unknown
  headers: Headers
}

type Handler = unknown | ((body: unknown, url: URL) => unknown)

export function reply(status: number, body?: unknown): Response {
  return new Response(body === undefined ? null : JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

export function mockApi(routes: Record<string, Handler>) {
  const calls: Call[] = []
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), 'http://localhost')
    const method = (init?.method ?? 'GET').toUpperCase()
    const body = typeof init?.body === 'string' ? JSON.parse(init.body) : undefined
    calls.push({ method, path: url.pathname + url.search, body, headers: new Headers(init?.headers) })
    const key = `${method} ${url.pathname}`
    if (!(key in routes)) return reply(404, { code: 'not_found', message: `unmocked ${key}` })
    const route = routes[key]
    const out = typeof route === 'function' ? (route as (b: unknown, u: URL) => unknown)(body, url) : route
    return out instanceof Response ? out : reply(200, out)
  })
  vi.stubGlobal('fetch', fetchMock)
  return { calls }
}
```

`web/src/test/fixtures.ts` (dados compartilhados pelos testes; nunca exporte dados de um arquivo `*.test.*`):

```ts
import type { ClusterSummary, Me } from '@/lib/types'

export const viewer: Me = {
  username: 'vera',
  email: 'vera@acme.com',
  authProvider: 'local',
  authMethod: 'session',
  roles: ['viewer'],
  groups: [],
  clusters: ['dev'],
  mfaEnabled: false,
  mfaRequired: false,
  csrfToken: 'csrf-vera',
}

export const admin: Me = { ...viewer, username: 'root', email: 'root@acme.com', roles: ['admin'], csrfToken: 'csrf-root' }

export const plain: Me = { ...viewer, username: 'alice', email: 'alice@acme.com', roles: [], csrfToken: 'csrf-alice' }

export const clusters: ClusterSummary[] = [
  {
    name: 'dev',
    displayName: 'Development',
    labels: { env: 'dev' },
    phase: 'Connected',
    server: 'https://k12r.example.com/k8s/dev',
    accessible: true,
    lastHeartbeat: '2026-12-08T11:59:48Z',
    kubernetesVersion: 'v1.36.2',
    agentVersion: '0.4.0',
  },
  {
    name: 'prod-br',
    labels: { env: 'prod' },
    phase: 'Disconnected',
    server: 'https://k12r.example.com/k8s/prod-br',
    accessible: false,
  },
]
```

`web/src/test/render.tsx`:

```tsx
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createMemoryRouter, RouterProvider, type RouteObject } from 'react-router'

export function renderRoutes(routes: RouteObject[], path: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(routes, { initialEntries: [path] })
  const user = userEvent.setup()
  const view = render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return { ...view, user, router, qc }
}
```

Em `web/src/test/setup.ts`, acrescente no topo `import { setCsrfToken } from '@/lib/api'` e, dentro do `afterEach`, a linha `setCsrfToken('')`.

- [ ] **Step 3: Write the failing tests**

`web/src/lib/api.test.ts`:

```ts
import { mockApi, reply } from '@/test/mockApi'
import { api, ApiError, setCsrfToken } from './api'

test('sends the CSRF token only on mutating requests', async () => {
  const { calls } = mockApi({ 'GET /api/v1/me': { username: 'alice' }, 'POST /api/v1/auth/logout': reply(204) })
  setCsrfToken('tok')
  await api.get('/api/v1/me')
  await expect(api.post('/api/v1/auth/logout')).resolves.toBeUndefined()
  expect(calls[0]!.headers.get('X-CSRF-Token')).toBeNull()
  expect(calls[1]!.headers.get('X-CSRF-Token')).toBe('tok')
  expect(calls[1]!.headers.get('Content-Type')).toBe('application/json')
})

test('turns error bodies into ApiError with field causes', async () => {
  mockApi({
    'POST /api/v1/users': reply(422, {
      code: 'invalid',
      message: 'User.k12r.io "Bob" is invalid',
      details: { causes: [{ field: 'spec.email', message: 'must be an email address' }] },
    }),
  })
  const err = await api.post('/api/v1/users', {}).catch((e: unknown) => e)
  expect(err).toBeInstanceOf(ApiError)
  const e = err as ApiError
  expect([e.status, e.code]).toEqual([422, 'invalid'])
  expect(e.field('email')).toBe('must be an email address')
  expect(e.field('spec.email')).toBe('must be an email address')
  expect(e.field('displayName')).toBeUndefined()
})

test('reports non-JSON and network failures', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response('<html>bad gateway</html>', { status: 502, statusText: 'Bad Gateway' })))
  await expect(api.get('/api/v1/me')).rejects.toMatchObject({ status: 502, code: 'http_502' })

  vi.stubGlobal('fetch', vi.fn(async () => { throw new TypeError('Failed to fetch') }))
  await expect(api.get('/api/v1/me')).rejects.toMatchObject({ status: 0, code: 'network' })
})
```

`web/src/lib/auth.test.tsx`:

```tsx
import { screen } from '@testing-library/react'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { viewer } from '@/test/fixtures'
import { loginPath, RequireAuth, RequireRole, safeNext } from './auth'

test('safeNext only keeps same-site paths', () => {
  expect(safeNext('/cli/login?port=1')).toBe('/cli/login?port=1')
  for (const bad of [null, '', 'https://evil.example', '//evil.example', '/\\evil.example', 'clusters']) {
    expect(safeNext(bad)).toBe('/')
  }
})

test('loginPath keeps where the user was going', () => {
  expect(loginPath({ pathname: '/', search: '' })).toBe('/login')
  expect(loginPath({ pathname: '/audit', search: '?user=bob' })).toBe('/login?next=%2Faudit%3Fuser%3Dbob')
})

const routes = [
  { path: '/login', element: <p>login page</p> },
  {
    path: '/',
    element: <RequireAuth><p>console</p></RequireAuth>,
  },
  {
    path: '/settings',
    element: <RequireAuth><RequireRole role="admin"><p>settings</p></RequireRole></RequireAuth>,
  },
]

test('RequireAuth sends anonymous users to the login page', async () => {
  mockApi({ 'GET /api/v1/me': reply(401, { code: 'unauthenticated', message: 'authentication required' }) })
  const { router } = renderRoutes(routes, '/settings')
  expect(await screen.findByText('login page')).toBeInTheDocument()
  expect(router.state.location.search).toBe('?next=%2Fsettings')
})

test('RequireRole explains a missing role', async () => {
  mockApi({ 'GET /api/v1/me': viewer })
  renderRoutes(routes, '/settings')
  expect(await screen.findByText("You can't open this page")).toBeInTheDocument()
  expect(screen.queryByText('settings')).not.toBeInTheDocument()
})
```

- [ ] **Step 4: Run the tests to verify they fail**

Run: `cd web && yarn test src/lib; cd ..`
Expected: FAIL — `Failed to resolve import "./api"`.

- [ ] **Step 5: Implement the API client and the query client**

`web/src/lib/api.ts`:

```ts
export interface Cause {
  field: string
  message: string
}

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly causes: Cause[]

  constructor(status: number, code: string, message: string, causes: Cause[] = []) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.causes = causes
  }

  // field returns the server's message for a form field; "email" also
  // matches the API's "spec.email".
  field(name: string): string | undefined {
    return this.causes.find((c) => c.field === name || c.field.endsWith(`.${name}`))?.message
  }
}

let csrfToken = ''

export function setCsrfToken(token: string) {
  csrfToken = token
}

export const enc = encodeURIComponent

export async function request<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  if (method !== 'GET' && method !== 'HEAD' && csrfToken) headers['X-CSRF-Token'] = csrfToken

  let res: Response
  try {
    res = await fetch(path, {
      method,
      headers,
      credentials: 'same-origin',
      signal,
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') throw e
    throw new ApiError(0, 'network', 'Could not reach the k12r server. Check your connection and try again.')
  }

  const text = await res.text()
  let data: unknown
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = undefined
    }
  }
  if (!res.ok) {
    const err = (data ?? {}) as { code?: string; message?: string; details?: { causes?: Cause[] } }
    throw new ApiError(
      res.status,
      err.code ?? `http_${res.status}`,
      err.message ?? `The server answered ${res.status} ${res.statusText}.`,
      err.details?.causes ?? [],
    )
  }
  return data as T
}

export const api = {
  get: <T>(path: string, signal?: AbortSignal) => request<T>('GET', path, undefined, signal),
  post: <T = void>(path: string, body: unknown = {}) => request<T>('POST', path, body),
  put: <T>(path: string, body: unknown) => request<T>('PUT', path, body),
  del: <T = void>(path: string) => request<T>('DELETE', path),
}
```

`web/src/lib/queryClient.ts`:

```ts
import { MutationCache, QueryCache, QueryClient } from '@tanstack/react-query'
import { ApiError } from './api'

export function isUnauthorized(e: unknown): boolean {
  return e instanceof ApiError && e.status === 401
}

// makeQueryClient calls onUnauthorized when any request (except those marked
// meta.allowAnonymous) finds the session gone.
export function makeQueryClient(onUnauthorized: () => void): QueryClient {
  const check = (e: unknown, meta: Record<string, unknown> | undefined) => {
    if (isUnauthorized(e) && !meta?.allowAnonymous) onUnauthorized()
  }
  return new QueryClient({
    queryCache: new QueryCache({ onError: (e, query) => check(e, query.meta) }),
    mutationCache: new MutationCache({ onError: (e, _vars, _ctx, mutation) => check(e, mutation.meta) }),
    defaultOptions: {
      queries: {
        staleTime: 15_000,
        refetchOnWindowFocus: false,
        // Client errors will not fix themselves; network and server errors might.
        retry: (count, e) => !(e instanceof ApiError && e.status >= 400 && e.status < 500) && count < 2,
      },
      mutations: { retry: false },
    },
  })
}
```

- [ ] **Step 6: Implement the small UI pieces the session gate needs**

`web/src/ui/cn.ts`:

```ts
export { clsx as cn } from 'clsx'
```

`web/src/ui/Loading.tsx`:

```tsx
export function Loading({ label = 'Loading…' }: { label?: string }) {
  return (
    <p role="status" className="px-4 py-6 text-muted">
      {label}
    </p>
  )
}

export function FullPageLoading() {
  return (
    <div className="grid min-h-screen place-items-center">
      <Loading />
    </div>
  )
}
```

`web/src/ui/ErrorBanner.tsx`:

```tsx
import { ApiError } from '@/lib/api'

export function errorMessage(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.status === 403 && e.code === 'forbidden') return "You don't have permission to do this."
    return e.message
  }
  return e instanceof Error ? e.message : 'Something went wrong.'
}

export function ErrorBanner({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  return (
    <div role="alert" className="flex items-start justify-between gap-4 rounded border border-danger/40 bg-danger/5 px-3 py-2 text-ink">
      <p>{errorMessage(error)}</p>
      {onRetry && (
        <button type="button" onClick={onRetry} className="shrink-0 font-medium text-accent hover:underline">
          Try again
        </button>
      )}
    </div>
  )
}

export function FullPageError({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  return (
    <div className="mx-auto mt-24 max-w-md px-4">
      <ErrorBanner error={error} onRetry={onRetry} />
    </div>
  )
}
```

`web/src/ui/EmptyState.tsx`:

```tsx
import type { ReactNode } from 'react'

export function EmptyState({ title, body, action }: { title: string; body?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-start gap-2 border border-dashed border-line bg-surface px-6 py-8">
      <h2 className="font-medium text-ink">{title}</h2>
      {body && <p className="max-w-prose text-muted">{body}</p>}
      {action && <div className="mt-2">{action}</div>}
    </div>
  )
}
```

- [ ] **Step 7: Implement the session helpers**

`web/src/lib/auth.tsx`:

```tsx
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { Navigate, useLocation, useNavigate, type NavigateFunction } from 'react-router'
import { EmptyState } from '@/ui/EmptyState'
import { FullPageError } from '@/ui/ErrorBanner'
import { FullPageLoading } from '@/ui/Loading'
import { api, setCsrfToken } from './api'
import { isUnauthorized } from './queryClient'
import type { Me } from './types'

export const meKey = ['me'] as const

export function useMe() {
  return useQuery({
    queryKey: meKey,
    queryFn: async ({ signal }) => {
      const me = await api.get<Me>('/api/v1/me', signal)
      setCsrfToken(me.csrfToken ?? '')
      return me
    },
    meta: { allowAnonymous: true },
    retry: false,
    staleTime: 60_000,
  })
}

// useCurrentUser is for components under <RequireAuth>, where /me is loaded.
export function useCurrentUser(): Me {
  const { data } = useMe()
  if (!data) throw new Error('useCurrentUser used outside <RequireAuth>')
  return data
}

export const isAdmin = (me: Me) => me.roles.includes('admin')
export const canRead = (me: Me) => isAdmin(me) || me.roles.includes('viewer')

// safeNext mirrors the server: only same-site absolute paths.
export function safeNext(next: string | null | undefined): string {
  if (!next || !next.startsWith('/') || next.startsWith('//') || next.startsWith('/\\')) return '/'
  return next
}

// isServerRoute tells paths the server handles (the CLI login, SSO) from console routes.
export const isServerRoute = (path: string) => /^\/(cli|auth|api|k8s)\//.test(path)

export function goNext(next: string, navigate: NavigateFunction) {
  if (isServerRoute(next)) window.location.assign(next)
  else navigate(next, { replace: true })
}

export function loginPath(location: { pathname: string; search: string }): string {
  const here = location.pathname + location.search
  return here === '/' ? '/login' : `/login?next=${encodeURIComponent(here)}`
}

export function RequireAuth({ children }: { children: ReactNode }) {
  const me = useMe()
  const location = useLocation()
  if (me.isPending) return <FullPageLoading />
  if (me.isError) {
    if (isUnauthorized(me.error)) return <Navigate to={loginPath(location)} replace />
    return <FullPageError error={me.error} onRetry={() => void me.refetch()} />
  }
  return children
}

export function RequireRole({ role, children }: { role: 'admin' | 'reader'; children: ReactNode }) {
  const me = useCurrentUser()
  if (role === 'admin' ? isAdmin(me) : canRead(me)) return children
  return (
    <div className="p-6">
      <EmptyState
        title="You can't open this page"
        body={`It needs the ${role === 'admin' ? 'admin' : 'admin or viewer'} role. Ask an administrator if you need access.`}
      />
    </div>
  )
}

export function useLogout() {
  const qc = useQueryClient()
  const navigate = useNavigate()
  return useMutation({
    mutationFn: () => api.post('/api/v1/auth/logout'),
    onSettled: () => {
      setCsrfToken('')
      qc.clear()
      navigate('/login', { replace: true })
    },
  })
}
```

- [ ] **Step 8: Wire the app, the router and the entry point**

`web/src/app/NotFound.tsx`:

```tsx
import { Link } from 'react-router'
import { EmptyState } from '@/ui/EmptyState'

export function NotFound() {
  return (
    <div className="p-6">
      <EmptyState
        title="Page not found"
        body="The address doesn't match any page of the console."
        action={<Link to="/" className="font-medium text-accent hover:underline">Go to the overview</Link>}
      />
    </div>
  )
}
```

`web/src/app/Shell.tsx` (provisório; a Task 5 o substitui):

```tsx
import { Outlet } from 'react-router'

export function Shell() {
  return <Outlet />
}
```

`web/src/app/router.tsx`:

```tsx
import { createBrowserRouter, type RouteObject } from 'react-router'
import { RequireAuth } from '@/lib/auth'
import { NotFound } from './NotFound'
import { Shell } from './Shell'

// appRoutes are the signed-in pages; each feature adds its routes here.
export const appRoutes: RouteObject[] = [
  { path: '*', element: <NotFound /> },
]

export const routes: RouteObject[] = [
  {
    element: (
      <RequireAuth>
        <Shell />
      </RequireAuth>
    ),
    children: appRoutes,
  },
]

export const createRouter = () => createBrowserRouter(routes)
```

`web/src/app/App.tsx`:

```tsx
import { QueryClientProvider, type QueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { RouterProvider } from 'react-router'
import { meKey } from '@/lib/auth'
import { makeQueryClient } from '@/lib/queryClient'
import { createRouter } from './router'

export function App() {
  // A 401 anywhere reloads /me; <RequireAuth> then sends the user to sign in.
  const [queryClient] = useState(() => {
    const qc: QueryClient = makeQueryClient(() => void qc.invalidateQueries({ queryKey: meKey }))
    return qc
  })
  const [router] = useState(createRouter)
  return (
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}
```

Em `web/src/main.tsx`, troque o `render(...)` por:

```tsx
createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
)
```

e importe `import { App } from '@/app/App'`.

- [ ] **Step 9: Run the tests and the typecheck**

Run: `cd web && yarn typecheck && yarn test; cd ..`
Expected: PASS (theme, api, auth).

- [ ] **Step 10: Commit**

```bash
git add web/src
git commit -m "feat(web): add the API client, session gate and router

Requests carry the CSRF token, errors keep the server's field causes,
and any 401 sends the user back to sign in with the page they wanted.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 4: Kit de UI e hooks de recursos

**Files:**
- Create em `web/src/ui/`: `Button.tsx`, `Field.tsx`, `Status.tsx`, `DataTable.tsx`, `Dialog.tsx`, `ConfirmDialog.tsx`, `Drawer.tsx`, `TagInput.tsx`, `Tabs.tsx`, `Toast.tsx`, `CopyButton.tsx`, `CodeBlock.tsx`, `AccessPath.tsx`, `PageHeader.tsx`, `Section.tsx`
- Create em `web/src/lib/`: `time.ts`, `names.ts`, `download.ts`, `resources.ts`
- Test: `web/src/ui/ConfirmDialog.test.tsx`, `web/src/ui/TagInput.test.tsx`, `web/src/ui/AccessPath.test.ts`, `web/src/lib/time.test.ts`
- Modify: `web/src/app/App.tsx`, `web/src/test/render.tsx` (envolvem tudo em `<ToastProvider>`)

**Interfaces:**
- Consumes: Task 3 (`cn`, `ApiError`, `api`, `enc`, tipos, `ErrorBanner`).
- Produces:
  - Botões: `<Button variant="primary|secondary|ghost|danger" size="sm|md">` e `buttonClass(variant?, size?)` (para `<Link>`)
  - Formulário:
    - `<Field id label hint? error?>`, `<Input mono?>`, `<Select>`, `<Textarea mono?>`, `<Checkbox label hint?>`
    - `<TagInput id value onChange validate? suggestions? placeholder? mono?>`
    - `addTags(current, raw, validate?) → { tags, rest, error }`
  - Status:
    - `type Tone = 'ok' | 'warn' | 'danger' | 'idle' | 'accent'`, `<StatusBadge tone>`, `<Tag>`
    - `phaseTone(phase)`, `httpTone(code)`
  - Tabela: `<DataTable columns rows rowKey rowHref? empty? caption>`, com `Column<T> { key, header, cell(row), className? }`
  - Sobreposições:
    - `<Dialog open onOpenChange title description? wide? footer?>`
    - `<ConfirmDialog open onOpenChange title body confirmText? actionLabel onConfirm>`
    - `<Drawer open onOpenChange title>`
  - Abas: `<Tabs value onValueChange>`, `<TabList>`, `<Tab value>`, `<TabPanel value>`
  - Avisos: `<ToastProvider>` e `useToast()` → `toast({ tone: 'ok' | 'danger', text })`
  - Código: `<CopyButton text label?>`, `<CodeBlock copy?>`
  - Trilha de acesso: `type Segment`, `grantPath(grant)`, `<AccessPath segments linked?>`
  - Página: `<PageHeader title context? actions? back?>`, `<PageBody>`, `<Section title description? actions?>`, `<Properties items>`
  - `lib/time.ts`: `formatRelative(iso?, now?)`, `formatTimestamp(iso?)`
  - `lib/names.ts`: `nameError(name): string | null`
  - `lib/download.ts`: `downloadText(filename, text, type?)`
  - `lib/resources.ts`:
    - `type Resource = 'users' | 'groups' | 'rolepermissions' | 'clusters'`, `resourceKey(r, name?)`, `objectPath(r, name?)`
    - `useList<T>(r)` (exceto clusters), `useObject<T>(r, name, enabled?)`, `useSave<T>(r)`, `useRemove(r)`
    - `clustersKey`, `useClusters()`

- [ ] **Step 1: Write the failing tests**

`web/src/ui/ConfirmDialog.test.tsx`:

```tsx
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { ApiError } from '@/lib/api'
import { ConfirmDialog } from './ConfirmDialog'

function setup(onConfirm: () => Promise<unknown>) {
  const onOpenChange = vi.fn()
  render(
    <ConfirmDialog
      open
      onOpenChange={onOpenChange}
      title="Delete cluster dev"
      body="Users lose access to dev right away."
      confirmText="dev"
      actionLabel="Delete cluster"
      onConfirm={onConfirm}
    />,
  )
  return { onOpenChange, user: userEvent.setup() }
}

test('requires typing the name before acting', async () => {
  const onConfirm = vi.fn().mockResolvedValue(undefined)
  const { onOpenChange, user } = setup(onConfirm)
  const action = screen.getByRole('button', { name: 'Delete cluster' })
  expect(action).toBeDisabled()

  await user.type(screen.getByLabelText(/to confirm/), 'de')
  expect(action).toBeDisabled()
  await user.type(screen.getByLabelText(/to confirm/), 'v')
  expect(action).toBeEnabled()

  await user.click(action)
  expect(onConfirm).toHaveBeenCalledOnce()
  expect(onOpenChange).toHaveBeenCalledWith(false)
})

test('stays open and shows the error when the action fails', async () => {
  const onConfirm = vi.fn().mockRejectedValue(new ApiError(409, 'conflict', 'The cluster changed; reload and try again.'))
  const { onOpenChange, user } = setup(onConfirm)
  await user.type(screen.getByLabelText(/to confirm/), 'dev{Enter}')
  expect(await screen.findByRole('alert')).toHaveTextContent('The cluster changed; reload and try again.')
  expect(onOpenChange).not.toHaveBeenCalledWith(false)
})
```

`web/src/ui/TagInput.test.tsx`:

```tsx
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { addTags, TagInput } from './TagInput'

const noUpper = (v: string) => (v === v.toLowerCase() ? null : `"${v}" must be lowercase.`)

test('addTags splits, trims and drops duplicates', () => {
  expect(addTags(['a'], ' b, a  c,')).toEqual({ tags: ['a', 'b', 'c'], rest: '', error: null })
})

test('addTags stops at the first invalid value and keeps it as text', () => {
  expect(addTags([], 'ok Bad later', noUpper)).toEqual({ tags: ['ok'], rest: 'Bad later', error: '"Bad" must be lowercase.' })
})

function Harness() {
  const [tags, setTags] = useState<string[]>(['dev'])
  return (
    <>
      <label htmlFor="t">Clusters</label>
      <TagInput id="t" value={tags} onChange={setTags} validate={noUpper} />
      <output>{tags.join('|')}</output>
    </>
  )
}

test('adds with Enter or comma, removes with Backspace or the remove button', async () => {
  const user = userEvent.setup()
  render(<Harness />)
  const input = screen.getByLabelText('Clusters')
  await user.type(input, 'staging,prod{Enter}')
  expect(screen.getByRole('status')).toHaveTextContent('dev|staging|prod')

  await user.type(input, '{Backspace}')
  expect(screen.getByRole('status')).toHaveTextContent('dev|staging')

  await user.click(screen.getByRole('button', { name: 'Remove dev' }))
  expect(screen.getByRole('status')).toHaveTextContent('staging')

  await user.type(input, 'Prod{Enter}')
  expect(screen.getByRole('alert')).toHaveTextContent('"Prod" must be lowercase.')
  expect(input).toHaveValue('Prod')
})
```

`web/src/ui/AccessPath.test.ts`:

```ts
import { grantPath } from './AccessPath'

test('grantPath explains where access comes from', () => {
  const g = { user: 'alice', cluster: 'dev', rolePermission: 'dev-edit' }
  expect(grantPath({ ...g, source: 'direct' }).map((s) => `${s.kind}:${s.name}`)).toEqual([
    'user:alice', 'permission:dev-edit', 'cluster:dev',
  ])
  expect(grantPath({ ...g, source: 'group:devs' }).map((s) => `${s.kind}:${s.name}`)).toEqual([
    'user:alice', 'group:devs', 'permission:dev-edit', 'cluster:dev',
  ])
  const viaRequest = grantPath({ ...g, user: undefined, source: 'request:ar-7' })
  expect(viaRequest.map((s) => `${s.kind}:${s.name}`)).toEqual(['request:ar-7', 'permission:dev-edit', 'cluster:dev'])
  expect(viaRequest[1]!.to).toBe('/permissions/dev-edit')
})
```

`web/src/lib/time.test.ts`:

```ts
import { formatRelative } from './time'

test('formatRelative is short and handles the future', () => {
  const now = new Date('2026-12-08T12:00:00Z')
  expect(formatRelative(undefined, now)).toBe('—')
  expect(formatRelative('2026-12-08T11:59:48Z', now)).toBe('12s ago')
  expect(formatRelative('2026-12-08T11:56:00Z', now)).toBe('4m ago')
  expect(formatRelative('2026-12-08T09:00:00Z', now)).toBe('3h ago')
  expect(formatRelative('2026-12-01T12:00:00Z', now)).toBe('7d ago')
  expect(formatRelative('2026-12-08T13:00:00Z', now)).toBe('in 1h')
})
```

(O `<output>` do `Harness` tem papel `status`, por isso `getByRole('status')`.)

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd web && yarn test src/ui src/lib/time.test.ts; cd ..`
Expected: FAIL — `Failed to resolve import "./ConfirmDialog"` (e os demais).

- [ ] **Step 3: Implement the basic controls**

`web/src/ui/Button.tsx`:

```tsx
import type { ButtonHTMLAttributes } from 'react'
import { cn } from './cn'

export type Variant = 'primary' | 'secondary' | 'ghost' | 'danger'
export type Size = 'sm' | 'md'

const variants: Record<Variant, string> = {
  primary: 'border-transparent bg-accent text-accent-ink hover:bg-accent/90',
  secondary: 'border-line bg-surface text-ink hover:bg-raised',
  ghost: 'border-transparent bg-transparent text-ink hover:bg-raised',
  danger: 'border-transparent bg-danger text-paper hover:bg-danger/90',
}

export function buttonClass(variant: Variant = 'secondary', size: Size = 'md') {
  return cn(
    'inline-flex shrink-0 items-center justify-center gap-1.5 rounded border font-medium whitespace-nowrap',
    'transition-colors duration-[120ms] disabled:cursor-not-allowed disabled:opacity-50',
    size === 'sm' ? 'h-7 px-2.5 text-xs' : 'h-8 px-3 text-sm',
    variants[variant],
  )
}

type Props = ButtonHTMLAttributes<HTMLButtonElement> & { variant?: Variant; size?: Size }

export function Button({ variant, size, className, type = 'button', ...props }: Props) {
  return <button type={type} className={cn(buttonClass(variant, size), className)} {...props} />
}
```

`web/src/ui/Field.tsx`:

```tsx
import type { InputHTMLAttributes, ReactNode, SelectHTMLAttributes, TextareaHTMLAttributes } from 'react'
import { cn } from './cn'

const control =
  'w-full rounded border border-line bg-surface px-2.5 text-sm text-ink placeholder:text-muted ' +
  'focus:border-accent focus:outline-none aria-[invalid=true]:border-danger disabled:opacity-60'

export function Field({ id, label, hint, error, children }: {
  id: string
  label: ReactNode
  hint?: ReactNode
  error?: string
  children: ReactNode
}) {
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="text-xs font-medium text-muted">
        {label}
      </label>
      {children}
      {error ? (
        <p id={`${id}-error`} className="text-xs text-danger">
          {error}
        </p>
      ) : (
        hint && (
          <p id={`${id}-hint`} className="text-xs text-muted">
            {hint}
          </p>
        )
      )}
    </div>
  )
}

export function Input({ className, mono, ...props }: InputHTMLAttributes<HTMLInputElement> & { mono?: boolean }) {
  return <input className={cn(control, 'h-8', mono && 'font-mono', className)} {...props} />
}

export function Textarea({ className, mono, ...props }: TextareaHTMLAttributes<HTMLTextAreaElement> & { mono?: boolean }) {
  return <textarea className={cn(control, 'min-h-20 py-1.5', mono && 'font-mono', className)} {...props} />
}

export function Select({ className, ...props }: SelectHTMLAttributes<HTMLSelectElement>) {
  return <select className={cn(control, 'h-8 pr-8', className)} {...props} />
}

export function Checkbox({ label, hint, className, ...props }: InputHTMLAttributes<HTMLInputElement> & {
  label: ReactNode
  hint?: ReactNode
}) {
  return (
    <label className={cn('flex items-start gap-2', className)}>
      <input type="checkbox" className="mt-0.5 size-4 accent-accent" {...props} />
      <span>
        <span className="text-ink">{label}</span>
        {hint && <span className="block text-xs text-muted">{hint}</span>}
      </span>
    </label>
  )
}
```

`web/src/ui/Status.tsx`:

```tsx
import type { ReactNode } from 'react'
import type { ClusterPhase } from '@/lib/types'
import { cn } from './cn'

export type Tone = 'ok' | 'warn' | 'danger' | 'idle' | 'accent'

const dot: Record<Tone, string> = { ok: 'bg-ok', warn: 'bg-warn', danger: 'bg-danger', idle: 'bg-idle', accent: 'bg-accent' }
const text: Record<Tone, string> = { ok: 'text-ok', warn: 'text-warn', danger: 'text-danger', idle: 'text-muted', accent: 'text-accent' }

// StatusBadge always pairs the color with words.
export function StatusBadge({ tone, children }: { tone: Tone; children: ReactNode }) {
  return (
    <span className={cn('inline-flex items-center gap-1.5 whitespace-nowrap text-xs font-medium', text[tone])}>
      <span aria-hidden className={cn('size-1.5 shrink-0 rounded-full', dot[tone])} />
      {children}
    </span>
  )
}

export function Tag({ children }: { children: ReactNode }) {
  return (
    <span className="inline-flex items-center rounded-sm border border-line bg-raised px-1.5 font-mono text-xs leading-5 text-ink">
      {children}
    </span>
  )
}

export function phaseTone(phase: ClusterPhase | '' | undefined): Tone {
  switch (phase) {
    case 'Connected':
      return 'ok'
    case 'Pending':
      return 'warn'
    case 'Disconnected':
      return 'danger'
    default:
      return 'idle'
  }
}

export function httpTone(code: number): Tone {
  if (code < 300) return 'ok'
  if (code === 401 || code === 403 || code >= 500) return 'danger'
  return 'warn'
}
```

`web/src/ui/DataTable.tsx`:

```tsx
import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { cn } from './cn'

export interface Column<T> {
  key: string
  header: string
  cell: (row: T) => ReactNode
  className?: string
}

// DataTable is a dense table. With rowHref the first cell holds a link that
// covers the whole row, so the row is one keyboard stop.
export function DataTable<T>({ columns, rows, rowKey, rowHref, empty, caption }: {
  columns: Column<T>[]
  rows: T[]
  rowKey: (row: T) => string
  rowHref?: (row: T) => string
  empty?: ReactNode
  caption: string
}) {
  if (rows.length === 0 && empty) return <>{empty}</>
  return (
    <div className="overflow-x-auto border border-line bg-surface">
      <table className="w-full border-collapse text-left text-[13px]">
        <caption className="sr-only">{caption}</caption>
        <thead>
          <tr className="border-b border-line">
            {columns.map((c) => (
              <th key={c.key} scope="col" className={cn('h-8 px-3 text-2xs font-medium tracking-wider text-muted uppercase', c.className)}>
                {c.header}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => {
            const href = rowHref?.(row)
            return (
              <tr
                key={rowKey(row)}
                className={cn('border-b border-line last:border-b-0', href && 'relative focus-within:bg-raised hover:bg-raised')}
              >
                {columns.map((c, i) => (
                  <td key={c.key} className={cn('h-9 px-3 align-middle', c.className)}>
                    {i === 0 && href ? (
                      <Link to={href} className="after:absolute after:inset-0 focus-visible:outline-none">
                        {c.cell(row)}
                      </Link>
                    ) : (
                      c.cell(row)
                    )}
                  </td>
                ))}
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}
```

Para o anel de foco da linha, acrescente ao fim de `web/src/styles/index.css`:

```css
@layer components {
  tr:has(> td > a:focus-visible) {
    outline: 2px solid var(--accent);
    outline-offset: -2px;
  }
}
```

- [ ] **Step 4: Implement dialogs, drawer, tabs and toasts**

`web/src/ui/Dialog.tsx`:

```tsx
import * as D from '@radix-ui/react-dialog'
import type { ReactNode } from 'react'
import { cn } from './cn'

export function Dialog({ open, onOpenChange, title, description, wide, footer, children }: {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: ReactNode
  description?: ReactNode
  wide?: boolean
  footer?: ReactNode
  children: ReactNode
}) {
  return (
    <D.Root open={open} onOpenChange={onOpenChange}>
      <D.Portal>
        <D.Overlay className="fixed inset-0 z-40 bg-scrim" />
        <D.Content
          {...(description ? {} : { 'aria-describedby': undefined })}
          className={cn(
            'fixed top-[12vh] left-1/2 z-50 w-[calc(100vw-2rem)] -translate-x-1/2 border border-line bg-surface shadow-xl',
            wide ? 'max-w-2xl' : 'max-w-md',
          )}
        >
          <div className="border-b border-line px-5 py-3">
            <D.Title className="font-medium text-ink">{title}</D.Title>
            {description && <D.Description className="mt-0.5 text-muted">{description}</D.Description>}
          </div>
          <div className="max-h-[70vh] overflow-y-auto px-5 py-4">{children}</div>
          {footer && <div className="flex justify-end gap-2 border-t border-line px-5 py-3">{footer}</div>}
        </D.Content>
      </D.Portal>
    </D.Root>
  )
}
```

`web/src/ui/ConfirmDialog.tsx`:

```tsx
import { useEffect, useId, useState, type FormEvent, type ReactNode } from 'react'
import { Button } from './Button'
import { Dialog } from './Dialog'
import { ErrorBanner } from './ErrorBanner'
import { Field, Input } from './Field'

// ConfirmDialog guards destructive actions; with confirmText the user must
// type it (the object's name) first.
export function ConfirmDialog({ open, onOpenChange, title, body, confirmText, actionLabel, onConfirm }: {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: ReactNode
  body: ReactNode
  confirmText?: string
  actionLabel: string
  onConfirm: () => Promise<unknown>
}) {
  const id = useId()
  const [typed, setTyped] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<unknown>(null)
  useEffect(() => {
    if (!open) {
      setTyped('')
      setError(null)
    }
  }, [open])
  const ready = !confirmText || typed === confirmText

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (!ready || busy) return
    setBusy(true)
    setError(null)
    try {
      await onConfirm()
      onOpenChange(false)
    } catch (err) {
      setError(err)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange} title={title}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <div className="text-ink">{body}</div>
        {confirmText && (
          <Field id={id} label={<>Type <code className="font-mono text-ink">{confirmText}</code> to confirm</>}>
            <Input id={id} mono autoComplete="off" spellCheck={false} value={typed} onChange={(e) => setTyped(e.target.value)} />
          </Field>
        )}
        {error !== null && <ErrorBanner error={error} />}
        <div className="flex justify-end gap-2">
          <Button onClick={() => onOpenChange(false)}>Cancel</Button>
          <Button type="submit" variant="danger" disabled={!ready || busy}>
            {busy ? 'Working…' : actionLabel}
          </Button>
        </div>
      </form>
    </Dialog>
  )
}
```

`web/src/ui/Drawer.tsx`:

```tsx
import * as D from '@radix-ui/react-dialog'
import { X } from 'lucide-react'
import type { ReactNode } from 'react'

export function Drawer({ open, onOpenChange, title, children }: {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: ReactNode
  children: ReactNode
}) {
  return (
    <D.Root open={open} onOpenChange={onOpenChange}>
      <D.Portal>
        <D.Overlay className="fixed inset-0 z-40 bg-scrim" />
        <D.Content
          aria-describedby={undefined}
          className="fixed inset-y-0 right-0 z-50 flex w-full max-w-xl flex-col border-l border-line bg-surface shadow-xl"
        >
          <div className="flex items-center justify-between gap-4 border-b border-line px-5 py-3">
            <D.Title className="truncate font-medium">{title}</D.Title>
            <D.Close aria-label="Close" className="rounded p-1 text-muted hover:bg-raised hover:text-ink">
              <X className="size-4" />
            </D.Close>
          </div>
          <div className="flex-1 overflow-y-auto px-5 py-4">{children}</div>
        </D.Content>
      </D.Portal>
    </D.Root>
  )
}
```

`web/src/ui/Tabs.tsx`:

```tsx
import * as T from '@radix-ui/react-tabs'
import type { ReactNode } from 'react'

export const Tabs = T.Root

export function TabList({ children, label }: { children: ReactNode; label: string }) {
  return (
    <T.List aria-label={label} className="flex gap-5 border-b border-line">
      {children}
    </T.List>
  )
}

export function Tab({ value, children }: { value: string; children: ReactNode }) {
  return (
    <T.Trigger
      value={value}
      className="-mb-px border-b-2 border-transparent pb-2 text-sm text-muted hover:text-ink data-[state=active]:border-accent data-[state=active]:font-medium data-[state=active]:text-ink"
    >
      {children}
    </T.Trigger>
  )
}

export function TabPanel({ value, children }: { value: string; children: ReactNode }) {
  return (
    <T.Content value={value} className="pt-4 focus-visible:outline-none">
      {children}
    </T.Content>
  )
}
```

`web/src/ui/Toast.tsx`:

```tsx
import { createContext, useCallback, useContext, useRef, useState, type ReactNode } from 'react'
import { cn } from './cn'

interface ToastInput {
  tone: 'ok' | 'danger'
  text: string
}
interface ToastItem extends ToastInput {
  id: number
}

const ToastContext = createContext<(t: ToastInput) => void>(() => {})

export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<ToastItem[]>([])
  const nextId = useRef(0)
  const push = useCallback((t: ToastInput) => {
    const id = ++nextId.current
    setItems((xs) => [...xs, { ...t, id }])
    window.setTimeout(() => setItems((xs) => xs.filter((x) => x.id !== id)), 5000)
  }, [])
  return (
    <ToastContext.Provider value={push}>
      {children}
      <div aria-live="polite" className="fixed right-4 bottom-4 z-50 flex w-80 flex-col gap-2">
        {items.map((t) => (
          <div key={t.id} className="flex items-start gap-2 border border-line bg-surface px-3 py-2 shadow-lg">
            <span aria-hidden className={cn('mt-1.5 size-1.5 shrink-0 rounded-full', t.tone === 'ok' ? 'bg-ok' : 'bg-danger')} />
            <p>{t.text}</p>
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  )
}

export const useToast = () => useContext(ToastContext)
```

Envolva o `<RouterProvider>` em `<ToastProvider>` em `web/src/app/App.tsx` e em `web/src/test/render.tsx`, importando de `@/ui/Toast`.

- [ ] **Step 5: Implement tag input, code blocks, access path and page layout**

`web/src/ui/TagInput.tsx`:

```tsx
import { useId, useState } from 'react'
import { cn } from './cn'

export type Validate = (value: string) => string | null

// addTags adds every comma/space separated value of raw. It stops at the
// first invalid value, which stays in rest for the user to fix.
export function addTags(current: string[], raw: string, validate?: Validate) {
  const parts = raw.split(/[\s,]+/).filter(Boolean)
  const tags = [...current]
  for (let i = 0; i < parts.length; i++) {
    const v = parts[i]!
    const error = validate?.(v) ?? null
    if (error) return { tags, rest: parts.slice(i).join(' '), error }
    if (!tags.includes(v)) tags.push(v)
  }
  return { tags, rest: '', error: null as string | null }
}

export function TagInput({ id, value, onChange, validate, suggestions = [], placeholder, mono = true }: {
  id: string
  value: string[]
  onChange: (tags: string[]) => void
  validate?: Validate
  suggestions?: string[]
  placeholder?: string
  mono?: boolean
}) {
  const [draft, setDraft] = useState('')
  const [error, setError] = useState<string | null>(null)
  const listId = useId()

  function commit(raw: string) {
    const r = addTags(value, raw, validate)
    if (r.tags.length !== value.length) onChange(r.tags)
    setDraft(r.rest)
    setError(r.error)
  }

  const open = suggestions.filter((s) => !value.includes(s))
  return (
    <div>
      <div className="flex min-h-8 flex-wrap items-center gap-1 rounded border border-line bg-surface px-1.5 py-1 focus-within:border-accent">
        {value.map((t) => (
          <span key={t} className="inline-flex items-center rounded-sm bg-raised pl-1.5 font-mono text-xs leading-5">
            {t}
            <button
              type="button"
              aria-label={`Remove ${t}`}
              onClick={() => onChange(value.filter((v) => v !== t))}
              className="px-1 text-muted hover:text-danger"
            >
              ×
            </button>
          </span>
        ))}
        <input
          id={id}
          list={open.length ? listId : undefined}
          value={draft}
          placeholder={value.length ? undefined : placeholder}
          aria-invalid={error ? true : undefined}
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => {
            const v = e.target.value
            if (/[\s,]$/.test(v)) commit(v)
            else {
              setDraft(v)
              setError(null)
            }
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault()
              commit(draft)
            } else if (e.key === 'Backspace' && draft === '' && value.length > 0) {
              onChange(value.slice(0, -1))
            }
          }}
          onBlur={() => draft && commit(draft)}
          className={cn('h-6 min-w-28 flex-1 bg-transparent px-1 text-sm outline-none', mono && 'font-mono')}
        />
      </div>
      {open.length > 0 && (
        <datalist id={listId}>
          {open.map((s) => (
            <option key={s} value={s} />
          ))}
        </datalist>
      )}
      {error && (
        <p role="alert" className="mt-1 text-xs text-danger">
          {error}
        </p>
      )}
    </div>
  )
}
```

`web/src/ui/CopyButton.tsx`:

```tsx
import { Check, Copy } from 'lucide-react'
import { useState } from 'react'
import { Button } from './Button'

export function CopyButton({ text, label = 'Copy' }: { text: string; label?: string }) {
  const [copied, setCopied] = useState(false)
  return (
    <Button
      size="sm"
      variant="ghost"
      onClick={async () => {
        await navigator.clipboard.writeText(text)
        setCopied(true)
        window.setTimeout(() => setCopied(false), 1500)
      }}
    >
      {copied ? <Check aria-hidden className="size-3.5" /> : <Copy aria-hidden className="size-3.5" />}
      {copied ? 'Copied' : label}
    </Button>
  )
}
```

`web/src/ui/CodeBlock.tsx`:

```tsx
import type { ReactNode } from 'react'
import { CopyButton } from './CopyButton'

export function CodeBlock({ children, copy }: { children: ReactNode; copy?: string }) {
  return (
    <div className="relative">
      <pre className="overflow-x-auto border border-line bg-raised p-3 pr-24 font-mono text-xs leading-5 text-ink">{children}</pre>
      {copy !== undefined && (
        <div className="absolute top-1.5 right-1.5">
          <CopyButton text={copy} />
        </div>
      )}
    </div>
  )
}
```

`web/src/ui/AccessPath.tsx`:

```tsx
import { Fragment } from 'react'
import { Link } from 'react-router'
import { enc } from '@/lib/api'
import { cn } from './cn'

export interface Segment {
  kind: 'user' | 'group' | 'request' | 'permission' | 'cluster' | 'namespace'
  name: string
  to?: string
}

// grantPath turns a grant into "user → group|request → permission → cluster".
export function grantPath(g: { user?: string; source: string; rolePermission: string; cluster: string }): Segment[] {
  const out: Segment[] = []
  if (g.user) out.push({ kind: 'user', name: g.user, to: `/users/${enc(g.user)}` })
  if (g.source.startsWith('group:')) {
    const name = g.source.slice('group:'.length)
    out.push({ kind: 'group', name, to: `/groups/${enc(name)}` })
  } else if (g.source.startsWith('request:')) {
    out.push({ kind: 'request', name: g.source.slice('request:'.length) })
  }
  out.push({ kind: 'permission', name: g.rolePermission, to: `/permissions/${enc(g.rolePermission)}` })
  out.push({ kind: 'cluster', name: g.cluster, to: `/clusters/${enc(g.cluster)}` })
  return out
}

// AccessPath is the console's signature: why someone has access, as a chain.
export function AccessPath({ segments, linked = true }: { segments: Segment[]; linked?: boolean }) {
  return (
    <span className="inline-flex flex-wrap items-baseline gap-x-1.5 gap-y-0.5 font-mono text-xs">
      {segments.map((s, i) => {
        const last = i === segments.length - 1
        const body = (
          <>
            <span className="text-muted">{s.kind}</span>{' '}
            <span className={cn(last ? 'font-medium text-accent' : 'text-ink')}>{s.name}</span>
          </>
        )
        return (
          <Fragment key={`${s.kind}:${s.name}`}>
            {i > 0 && (
              <>
                <span aria-hidden className="text-muted">→</span>
                <span className="sr-only">via</span>
              </>
            )}
            {linked && s.to ? (
              <Link to={s.to} className="hover:underline">
                {body}
              </Link>
            ) : (
              <span>{body}</span>
            )}
          </Fragment>
        )
      })}
    </span>
  )
}
```

`web/src/ui/PageHeader.tsx`:

```tsx
import { ChevronLeft } from 'lucide-react'
import type { ReactNode } from 'react'
import { Link } from 'react-router'

export function PageHeader({ title, context, actions, back }: {
  title: ReactNode
  context?: ReactNode
  actions?: ReactNode
  back?: { to: string; label: string }
}) {
  return (
    <header className="flex flex-wrap items-end justify-between gap-4 border-b border-line px-6 pt-5 pb-4">
      <div className="min-w-0">
        {back && (
          <Link to={back.to} className="mb-1 inline-flex items-center gap-0.5 text-xs text-muted hover:text-ink">
            <ChevronLeft aria-hidden className="size-3.5" />
            {back.label}
          </Link>
        )}
        <h1 className="truncate font-display text-2xl font-semibold tracking-tight">{title}</h1>
        {context && <p className="mt-0.5 text-muted">{context}</p>}
      </div>
      {actions && <div className="flex items-center gap-2">{actions}</div>}
    </header>
  )
}

export function PageBody({ children }: { children: ReactNode }) {
  return <div className="flex flex-col gap-6 px-6 py-5">{children}</div>
}
```

`web/src/ui/Section.tsx`:

```tsx
import { Fragment, type ReactNode } from 'react'

export function Section({ title, description, actions, children }: {
  title: string
  description?: ReactNode
  actions?: ReactNode
  children: ReactNode
}) {
  return (
    <section className="flex flex-col gap-3">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h2 className="text-sm font-semibold">{title}</h2>
          {description && <p className="text-muted">{description}</p>}
        </div>
        {actions && <div className="flex items-center gap-2">{actions}</div>}
      </div>
      {children}
    </section>
  )
}

export function Properties({ items }: { items: [string, ReactNode][] }) {
  return (
    <dl className="grid grid-cols-[max-content_1fr] gap-x-8 gap-y-1.5 border border-line bg-surface px-4 py-3">
      {items.map(([k, v]) => (
        <Fragment key={k}>
          <dt className="text-muted">{k}</dt>
          <dd className="min-w-0 break-words">{v ?? '—'}</dd>
        </Fragment>
      ))}
    </dl>
  )
}
```

- [ ] **Step 6: Implement the small libraries and the resource hooks**

`web/src/lib/time.ts`:

```ts
export function formatRelative(iso: string | undefined, now: Date = new Date()): string {
  if (!iso) return '—'
  const secs = Math.round((now.getTime() - new Date(iso).getTime()) / 1000)
  const a = Math.abs(secs)
  const v =
    a < 45 ? `${a}s` : a < 45 * 60 ? `${Math.round(a / 60)}m` : a < 36 * 3600 ? `${Math.round(a / 3600)}h` : `${Math.round(a / 86400)}d`
  return secs < 0 ? `in ${v}` : `${v} ago`
}

export function formatTimestamp(iso: string | undefined): string {
  if (!iso) return '—'
  return new Date(iso).toLocaleString(undefined, {
    year: 'numeric', month: 'short', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit',
  })
}
```

`web/src/lib/names.ts`:

```ts
const DNS1123_LABEL = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/

// nameError validates object names (users, groups, permissions, clusters).
export function nameError(name: string): string | null {
  if (!name) return 'Enter a name.'
  if (name.length > 63) return 'Use at most 63 characters.'
  if (!DNS1123_LABEL.test(name)) return 'Use lowercase letters, digits and hyphens, starting and ending with a letter or digit.'
  return null
}
```

`web/src/lib/download.ts`:

```ts
export function downloadText(filename: string, text: string, type = 'text/plain') {
  const url = URL.createObjectURL(new Blob([text], { type }))
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.append(a)
  a.click()
  a.remove()
  window.setTimeout(() => URL.revokeObjectURL(url), 0)
}
```

`web/src/lib/resources.ts`:

```ts
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api, enc } from './api'
import type { ClusterSummary, List, ObjectMeta } from './types'

export type Resource = 'users' | 'groups' | 'rolepermissions' | 'clusters'

export interface KubeResource {
  metadata: ObjectMeta
  spec: unknown
}

export const resourceKey = (r: Resource, name?: string): readonly string[] => (name === undefined ? ['res', r] : ['res', r, name])
export const objectPath = (r: Resource, name?: string) => `/api/v1/${r}${name === undefined ? '' : `/${enc(name)}`}`

export const clustersKey = ['clusters'] as const

// useClusters lists clusters; admins and viewers get all of them with
// `accessible` set, everyone else only those they can reach.
export function useClusters() {
  return useQuery({
    queryKey: clustersKey,
    queryFn: ({ signal }) => api.get<List<ClusterSummary>>('/api/v1/clusters', signal).then((l) => l.items),
  })
}

export function useList<T>(r: Exclude<Resource, 'clusters'>, enabled = true) {
  return useQuery({
    queryKey: resourceKey(r),
    queryFn: ({ signal }) => api.get<List<T>>(objectPath(r), signal).then((l) => l.items),
    enabled,
  })
}

export function useObject<T>(r: Resource, name: string, enabled = true) {
  return useQuery({
    queryKey: resourceKey(r, name),
    queryFn: ({ signal }) => api.get<T>(objectPath(r, name), signal),
    enabled,
  })
}

// useSave creates the object when it has no resourceVersion and replaces it
// otherwise (the server answers 409 if someone changed it in between).
export function useSave<T extends KubeResource>(r: Resource) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (obj: T) =>
      obj.metadata.resourceVersion ? api.put<T>(objectPath(r, obj.metadata.name), obj) : api.post<T>(objectPath(r), obj),
    onSuccess: (saved) => {
      qc.setQueryData(resourceKey(r, saved.metadata.name), saved)
      void qc.invalidateQueries({ queryKey: resourceKey(r), exact: true })
      if (r === 'clusters') void qc.invalidateQueries({ queryKey: clustersKey })
    },
  })
}

export function useRemove(r: Resource) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (name: string) => api.del(objectPath(r, name)),
    onSuccess: (_, name) => {
      qc.removeQueries({ queryKey: resourceKey(r, name) })
      void qc.invalidateQueries({ queryKey: resourceKey(r), exact: true })
      if (r === 'clusters') void qc.invalidateQueries({ queryKey: clustersKey })
    },
  })
}
```

- [ ] **Step 7: Run the tests and the typecheck**

Run: `cd web && yarn typecheck && yarn test; cd ..`
Expected: PASS.

- [ ] **Step 8: Commit**

```bash
git add web/src
git commit -m "feat(web): add the console's UI kit

Dense tables, status badges that pair color with text, dialogs with
typed confirmation, tag inputs, toasts and the access path chain that
explains where someone's access comes from.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 5: Shell — trilho de navegação por papel, top bar, tema, menu do usuário e ⌘K

**Files:**
- Create: `web/src/app/nav.ts`, `web/src/app/CommandPalette.tsx`, `web/src/app/UserMenu.tsx`, `web/src/app/ThemeToggle.tsx`, `web/src/ui/menu.ts`, `web/src/ui/Mark.tsx`
- Modify: `web/src/app/Shell.tsx` (substitui o provisório)
- Test: `web/src/app/Shell.test.tsx`

**Interfaces:**
- Consumes:
  - Task 1: `readPreference`, `setPreference`, `ThemePreference`
  - Task 3: `useCurrentUser`, `useLogout`, `canRead`, `isAdmin`, `enc`
  - Task 4: `useClusters`, `StatusBadge`, `phaseTone`, `cn`
- Produces:
  - `type NavItem = { to, label, icon: LucideIcon, need: 'any' | 'reader' | 'admin' }`, `navItems` e `visibleNav(me): NavItem[]`
  - `<Shell/>`: layout autenticado com `<Outlet/>`, atalho ⌘K/Ctrl+K e link "Skip to content"
  - `<CommandPalette open onOpenChange/>`
  - `<Mark className?/>`: o símbolo de três nós
  - `menuClass`, `menuItemClass` (estilos dos menus Radix)

- [ ] **Step 1: Write the failing tests**

`web/src/app/Shell.test.tsx`:

```tsx
import { screen } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { admin, clusters, plain, viewer } from '@/test/fixtures'
import { mockApi } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { visibleNav } from './nav'
import { Shell } from './Shell'

test('the rail shows what each role can open', () => {
  const labels = (me: typeof admin) => visibleNav(me).map((i) => i.label)
  expect(labels(plain)).toEqual(['Overview', 'Clusters', 'Audit log'])
  expect(labels(viewer)).toEqual(['Overview', 'Clusters', 'Users', 'Groups', 'Permissions', 'Audit log'])
  expect(labels(admin)).toEqual(['Overview', 'Clusters', 'Users', 'Groups', 'Permissions', 'Audit log', 'Settings'])
})

const routes = [
  {
    element: <RequireAuth><Shell /></RequireAuth>,
    children: [
      { index: true, element: <p>overview page</p> },
      { path: 'clusters/:name', element: <p>cluster page</p> },
    ],
  },
]

test('⌘K finds a cluster and opens it', async () => {
  mockApi({ 'GET /api/v1/me': admin, 'GET /api/v1/clusters': { items: clusters } })
  const { user, router } = renderRoutes(routes, '/')
  await screen.findByText('overview page')
  expect(screen.getByRole('navigation', { name: 'Main' })).toHaveTextContent('Settings')

  await user.keyboard('{Control>}k{/Control}')
  await user.type(await screen.findByPlaceholderText('Search clusters and pages…'), 'prod')
  await screen.findByText('prod-br')
  await user.keyboard('{Enter}')

  expect(await screen.findByText('cluster page')).toBeInTheDocument()
  expect(router.state.location.pathname).toBe('/clusters/prod-br')
})
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd web && yarn test src/app; cd ..`
Expected: FAIL — `Failed to resolve import "./nav"`.

- [ ] **Step 3: Implement the navigation model and the small pieces**

`web/src/app/nav.ts`:

```ts
import { KeyRound, LayoutGrid, ScrollText, Server, Settings, User, Users, type LucideIcon } from 'lucide-react'
import { canRead, isAdmin } from '@/lib/auth'
import type { Me } from '@/lib/types'

export interface NavItem {
  to: string
  label: string
  icon: LucideIcon
  need: 'any' | 'reader' | 'admin'
}

export const navItems: NavItem[] = [
  { to: '/', label: 'Overview', icon: LayoutGrid, need: 'any' },
  { to: '/clusters', label: 'Clusters', icon: Server, need: 'any' },
  { to: '/users', label: 'Users', icon: User, need: 'reader' },
  { to: '/groups', label: 'Groups', icon: Users, need: 'reader' },
  { to: '/permissions', label: 'Permissions', icon: KeyRound, need: 'reader' },
  { to: '/audit', label: 'Audit log', icon: ScrollText, need: 'any' },
  { to: '/settings', label: 'Settings', icon: Settings, need: 'admin' },
]

export function visibleNav(me: Me): NavItem[] {
  return navItems.filter((i) => i.need === 'any' || (i.need === 'reader' ? canRead(me) : isAdmin(me)))
}
```

`web/src/ui/menu.ts`:

```ts
export const menuClass = 'z-50 min-w-48 border border-line bg-surface p-1 shadow-lg'
export const menuItemClass =
  'flex h-8 cursor-default items-center gap-2 rounded px-2 text-sm text-ink outline-none ' +
  'data-[highlighted]:bg-raised data-[state=checked]:font-medium'
```

`web/src/ui/Mark.tsx`:

```tsx
// Mark is the k12r symbol: three nodes of an access path, the last one lit.
export function Mark({ className = 'size-5' }: { className?: string }) {
  return (
    <svg viewBox="0 0 32 32" aria-hidden className={className}>
      <path d="M8 16h16" className="stroke-accent" strokeWidth="2.5" strokeLinecap="round" />
      <circle cx="8" cy="16" r="3.5" className="fill-ink" />
      <circle cx="16" cy="16" r="3.5" className="fill-ink" />
      <circle cx="24" cy="16" r="3.5" className="fill-accent" />
    </svg>
  )
}
```

`web/src/app/ThemeToggle.tsx`:

```tsx
import * as Menu from '@radix-ui/react-dropdown-menu'
import { Monitor, Moon, Sun } from 'lucide-react'
import { useState } from 'react'
import { readPreference, setPreference, type ThemePreference } from '@/lib/theme'
import { menuClass, menuItemClass } from '@/ui/menu'

const options: { value: ThemePreference; label: string; icon: typeof Sun }[] = [
  { value: 'light', label: 'Light', icon: Sun },
  { value: 'dark', label: 'Dark', icon: Moon },
  { value: 'system', label: 'Match system', icon: Monitor },
]

export function ThemeToggle() {
  const [pref, setPref] = useState<ThemePreference>(readPreference)
  const current = options.find((o) => o.value === pref)!
  return (
    <Menu.Root>
      <Menu.Trigger aria-label={`Theme: ${current.label}`} className="rounded p-2 text-muted hover:bg-raised hover:text-ink">
        <current.icon aria-hidden className="size-4" />
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content align="end" sideOffset={4} className={menuClass}>
          <Menu.RadioGroup
            value={pref}
            onValueChange={(v) => {
              const p = v as ThemePreference
              setPreference(p)
              setPref(p)
            }}
          >
            {options.map((o) => (
              <Menu.RadioItem key={o.value} value={o.value} className={menuItemClass}>
                <o.icon aria-hidden className="size-4 text-muted" />
                {o.label}
              </Menu.RadioItem>
            ))}
          </Menu.RadioGroup>
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  )
}
```

`web/src/app/UserMenu.tsx`:

```tsx
import * as Menu from '@radix-ui/react-dropdown-menu'
import { ChevronDown, LogOut, UserCircle } from 'lucide-react'
import { Link } from 'react-router'
import { useLogout } from '@/lib/auth'
import type { Me } from '@/lib/types'
import { menuClass, menuItemClass } from '@/ui/menu'

export function UserMenu({ me }: { me: Me }) {
  const logout = useLogout()
  return (
    <Menu.Root>
      <Menu.Trigger className="flex h-8 items-center gap-2 rounded px-2 hover:bg-raised">
        <span aria-hidden className="grid size-6 place-items-center rounded-full bg-accent-soft font-mono text-2xs font-semibold text-accent uppercase">
          {me.username.slice(0, 2)}
        </span>
        <span className="hidden font-mono text-xs sm:inline">{me.username}</span>
        <span className="sr-only sm:hidden">Account menu for {me.username}</span>
        <ChevronDown aria-hidden className="size-3.5 text-muted" />
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content align="end" sideOffset={4} className={menuClass}>
          <div className="px-2 py-1.5">
            <p className="font-medium">{me.displayName || me.username}</p>
            <p className="text-xs text-muted">{me.email}</p>
          </div>
          <Menu.Separator className="my-1 h-px bg-line" />
          <Menu.Item asChild className={menuItemClass}>
            <Link to="/profile">
              <UserCircle aria-hidden className="size-4 text-muted" />
              Your profile
            </Link>
          </Menu.Item>
          <Menu.Item className={menuItemClass} onSelect={() => logout.mutate()}>
            <LogOut aria-hidden className="size-4 text-muted" />
            Sign out
          </Menu.Item>
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  )
}
```

- [ ] **Step 4: Implement the palette and the shell**

`web/src/app/CommandPalette.tsx`:

```tsx
import { Command } from 'cmdk'
import { UserCircle } from 'lucide-react'
import { useNavigate } from 'react-router'
import { enc } from '@/lib/api'
import { useCurrentUser } from '@/lib/auth'
import { useClusters } from '@/lib/resources'
import { phaseTone, StatusBadge } from '@/ui/Status'
import { visibleNav } from './nav'

const groupClass =
  '[&_[cmdk-group-heading]]:px-2 [&_[cmdk-group-heading]]:pt-2 [&_[cmdk-group-heading]]:pb-1 ' +
  '[&_[cmdk-group-heading]]:text-2xs [&_[cmdk-group-heading]]:tracking-wider [&_[cmdk-group-heading]]:text-muted [&_[cmdk-group-heading]]:uppercase'
const itemClass = 'flex h-9 cursor-default items-center gap-2.5 rounded px-2 text-sm data-[selected=true]:bg-raised'

export function CommandPalette({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const me = useCurrentUser()
  const navigate = useNavigate()
  const clusters = useClusters()
  const go = (to: string) => {
    onOpenChange(false)
    navigate(to)
  }
  const pages = [...visibleNav(me), { to: '/profile', label: 'Your profile', icon: UserCircle }]
  return (
    <Command.Dialog
      open={open}
      onOpenChange={onOpenChange}
      label="Search clusters and pages"
      overlayClassName="fixed inset-0 z-40 bg-scrim"
      contentClassName="fixed top-[15vh] left-1/2 z-50 w-[calc(100vw-2rem)] max-w-lg -translate-x-1/2 border border-line bg-surface shadow-xl"
    >
      <Command.Input
        placeholder="Search clusters and pages…"
        className="h-11 w-full border-b border-line bg-transparent px-4 text-sm outline-none placeholder:text-muted"
      />
      <Command.List className="max-h-80 overflow-y-auto p-1">
        <Command.Empty className="px-3 py-6 text-center text-muted">No clusters or pages match.</Command.Empty>
        <Command.Group heading="Pages" className={groupClass}>
          {pages.map((p) => (
            <Command.Item key={p.to} value={`page ${p.label}`} onSelect={() => go(p.to)} className={itemClass}>
              <p.icon aria-hidden className="size-4 text-muted" />
              {p.label}
            </Command.Item>
          ))}
        </Command.Group>
        {clusters.data && clusters.data.length > 0 && (
          <Command.Group heading="Clusters" className={groupClass}>
            {clusters.data.map((c) => (
              <Command.Item
                key={c.name}
                value={`cluster ${c.name} ${c.displayName ?? ''}`}
                onSelect={() => go(`/clusters/${enc(c.name)}`)}
                className={itemClass}
              >
                <span className="font-mono">{c.name}</span>
                {c.displayName && <span className="text-muted">{c.displayName}</span>}
                <span className="ml-auto">
                  <StatusBadge tone={phaseTone(c.phase)}>{c.phase || 'Unknown'}</StatusBadge>
                </span>
              </Command.Item>
            ))}
          </Command.Group>
        )}
      </Command.List>
    </Command.Dialog>
  )
}
```

`web/src/app/Shell.tsx` (substitua inteiro):

```tsx
import { Search } from 'lucide-react'
import { useEffect, useState } from 'react'
import { Link, NavLink, Outlet } from 'react-router'
import { useCurrentUser } from '@/lib/auth'
import { cn } from '@/ui/cn'
import { Mark } from '@/ui/Mark'
import { CommandPalette } from './CommandPalette'
import { visibleNav } from './nav'
import { ThemeToggle } from './ThemeToggle'
import { UserMenu } from './UserMenu'

const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.userAgent)

export function Shell() {
  const me = useCurrentUser()
  const [paletteOpen, setPaletteOpen] = useState(false)

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setPaletteOpen((open) => !open)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  return (
    <div className="flex min-h-screen">
      <a href="#main" className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:bg-surface focus:px-3 focus:py-2">
        Skip to content
      </a>
      <nav aria-label="Main" className="sticky top-0 flex h-screen w-14 shrink-0 flex-col border-r border-line bg-surface xl:w-52">
        <Link to="/" className="flex h-12 items-center gap-2 border-b border-line px-4.5 font-mono text-sm font-semibold">
          <Mark />
          <span className="sr-only xl:not-sr-only">k12r</span>
        </Link>
        <ul className="flex flex-1 flex-col gap-0.5 p-2">
          {visibleNav(me).map((item) => (
            <li key={item.to} className={item.to === '/settings' ? 'mt-auto' : undefined}>
              <NavLink
                to={item.to}
                end={item.to === '/'}
                title={item.label}
                className={({ isActive }) =>
                  cn(
                    'flex h-8 items-center gap-2.5 rounded px-2.5 text-muted transition-colors duration-[120ms] hover:bg-raised hover:text-ink',
                    isActive && 'bg-raised font-medium text-ink shadow-[inset_2px_0_0_var(--accent)]',
                  )
                }
              >
                <item.icon aria-hidden className="size-4 shrink-0" />
                <span className="sr-only xl:not-sr-only">{item.label}</span>
              </NavLink>
            </li>
          ))}
        </ul>
      </nav>
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="sticky top-0 z-30 flex h-12 items-center gap-3 border-b border-line bg-paper px-4">
          <button
            type="button"
            onClick={() => setPaletteOpen(true)}
            className="flex h-8 w-full max-w-md items-center gap-2 rounded border border-line bg-surface px-2.5 text-muted hover:text-ink"
          >
            <Search aria-hidden className="size-4" />
            <span className="flex-1 text-left">Search clusters and pages…</span>
            <kbd className="font-mono text-2xs">{isMac ? '⌘K' : 'Ctrl K'}</kbd>
          </button>
          <div className="ml-auto flex items-center gap-1">
            <ThemeToggle />
            <UserMenu me={me} />
          </div>
        </header>
        <main id="main" className="min-w-0 flex-1">
          <Outlet />
        </main>
      </div>
      <CommandPalette open={paletteOpen} onOpenChange={setPaletteOpen} />
    </div>
  )
}
```

- [ ] **Step 5: Run the tests and the typecheck**

Run: `cd web && yarn typecheck && yarn test; cd ..`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add web/src
git commit -m "feat(web): add the console shell with role-aware navigation and ⌘K

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 6: Login — senha, TOTP, cadastro do autenticador e SSO

**Files:**
- Create: `web/src/features/auth/LoginPage.tsx`, `web/src/features/auth/CodeInput.tsx`, `web/src/features/auth/TotpEnrollment.tsx`, `web/src/features/auth/messages.ts`
- Test: `web/src/features/auth/LoginPage.test.tsx`
- Modify: `web/src/app/router.tsx`

**Interfaces:**
- Consumes:
  - Task 3: `api`, `ApiError`, `useMe`, `meKey`, `safeNext`, `goNext`, tipos `LoginResponse`, `AuthProviders`, `MFAEnrollment`
  - Task 4: `Button`, `Field`, `Input`, `ErrorBanner`, `errorMessage`, `Mark`
- Produces:
  - `<LoginPage/>` em `/login`, que lê `?next` e `?error`
  - `<CodeInput id value onChange/>`: só aceita 6 dígitos; reusado pelo perfil
  - `<TotpEnrollment enrollment/>`: QR + chave; reusado pelo perfil
  - `formatSecret(secret)`
  - `authErrorText(e): string`, `ssoErrorText(code): string | null`

- [ ] **Step 1: Write the failing tests**

`web/src/features/auth/LoginPage.test.tsx`:

```tsx
import { screen } from '@testing-library/react'
import { viewer } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { LoginPage } from './LoginPage'

const routes = [
  { path: '/login', element: <LoginPage /> },
  { path: '/audit', element: <p>audit page</p> },
  { path: '/', element: <p>overview page</p> },
]

function api(login: unknown, mfa: unknown = reply(500)) {
  let signedIn = false
  const mock = mockApi({
    'GET /api/v1/me': () => (signedIn ? viewer : reply(401, { code: 'unauthenticated', message: 'authentication required' })),
    'GET /api/v1/auth/providers': { local: true, oidc: true },
    'POST /api/v1/auth/login': login,
    'POST /api/v1/auth/mfa': () => {
      signedIn = true
      return mfa
    },
  })
  return { ...mock, signIn: () => (signedIn = true) }
}

test('signs in with a password and a TOTP code, then opens next', async () => {
  const { calls } = api({ status: 'mfa_required' }, { status: 'ok' })
  const { user } = renderRoutes(routes, '/login?next=%2Faudit')

  expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toHaveAttribute(
    'href',
    '/auth/oidc/start?next=%2Faudit',
  )
  await user.type(screen.getByLabelText('Username'), 'vera')
  await user.type(screen.getByLabelText('Password'), 'correct horse battery')
  await user.click(screen.getByRole('button', { name: 'Sign in' }))

  await user.type(await screen.findByLabelText('Authentication code'), '12a3456')
  expect(screen.getByLabelText('Authentication code')).toHaveValue('123456')
  await user.click(screen.getByRole('button', { name: 'Verify' }))

  expect(await screen.findByText('audit page')).toBeInTheDocument()
  expect(calls.find((c) => c.path === '/api/v1/auth/login')!.body).toEqual({ username: 'vera', password: 'correct horse battery' })
  expect(calls.find((c) => c.path === '/api/v1/auth/mfa')!.body).toEqual({ code: '123456' })
})

test('enrolls an authenticator when the account requires one', async () => {
  api(
    {
      status: 'mfa_enrollment_required',
      enrollment: { secret: 'JBSWY3DPEHPK3PXP', uri: 'otpauth://totp/k12r:root?secret=JBSWY3DPEHPK3PXP&issuer=k12r' },
    },
    { status: 'ok' },
  )
  const { user } = renderRoutes(routes, '/login')
  await user.type(await screen.findByLabelText('Username'), 'root')
  await user.type(screen.getByLabelText('Password'), 'pw')
  await user.click(screen.getByRole('button', { name: 'Sign in' }))

  expect(await screen.findByText('Set up two-factor authentication')).toBeInTheDocument()
  expect(screen.getByText('JBSW Y3DP EHPK 3PXP')).toBeInTheDocument()
  expect(await screen.findByAltText('QR code for your authenticator app')).toHaveAttribute(
    'src',
    expect.stringMatching(/^data:image\/svg\+xml/),
  )
  await user.type(screen.getByLabelText('Authentication code'), '654321')
  await user.click(screen.getByRole('button', { name: 'Turn on and sign in' }))
  expect(await screen.findByText('overview page')).toBeInTheDocument()
})

test('explains wrong passwords and SSO refusals', async () => {
  api(reply(401, { code: 'invalid_credentials', message: 'invalid username or password' }))
  const { user } = renderRoutes(routes, '/login?error=sso_denied')
  expect(await screen.findByRole('alert')).toHaveTextContent('Single sign-on refused')

  await user.type(screen.getByLabelText('Username'), 'vera')
  await user.type(screen.getByLabelText('Password'), 'nope')
  await user.click(screen.getByRole('button', { name: 'Sign in' }))
  expect(await screen.findByText('Wrong username or password.')).toBeInTheDocument()
})

test('skips the form when already signed in', async () => {
  const { signIn } = api(reply(500))
  signIn()
  renderRoutes(routes, '/login?next=%2Faudit')
  expect(await screen.findByText('audit page')).toBeInTheDocument()
})
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd web && yarn test src/features/auth; cd ..`
Expected: FAIL — `Failed to resolve import "./LoginPage"`.

- [ ] **Step 3: Implement the messages, the code input and the enrollment**

`web/src/features/auth/messages.ts`:

```ts
import { ApiError } from '@/lib/api'
import { errorMessage } from '@/ui/ErrorBanner'

const sso: Record<string, string> = {
  sso_denied: 'Single sign-on refused: your account is not allowed to sign in to k12r. Ask an administrator.',
  sso_expired: 'Your single sign-on took too long. Start again.',
  sso_failed: 'Single sign-on failed. Try again, or sign in with your password.',
}

export function ssoErrorText(code: string | null): string | null {
  return code ? (sso[code] ?? null) : null
}

export function authErrorText(e: unknown): string {
  if (e instanceof ApiError) {
    switch (e.code) {
      case 'invalid_credentials':
        return 'Wrong username or password.'
      case 'too_many_attempts':
        return 'Too many attempts. Wait a few minutes and try again.'
      case 'invalid_code':
        return "That code didn't work. Enter the newest code from your authenticator app."
      case 'mfa_expired':
        return 'Your sign-in took too long. Start again.'
      case 'cross_origin':
        return 'Open the console from the k12r server address; this page was loaded from somewhere else.'
    }
  }
  return errorMessage(e)
}
```

`web/src/features/auth/CodeInput.tsx`:

```tsx
import { Input } from '@/ui/Field'

export function CodeInput({ id, value, onChange }: { id: string; value: string; onChange: (code: string) => void }) {
  return (
    <Input
      id={id}
      mono
      required
      inputMode="numeric"
      autoComplete="one-time-code"
      pattern="[0-9]{6}"
      maxLength={6}
      value={value}
      onChange={(e) => onChange(e.target.value.replace(/\D/g, '').slice(0, 6))}
      className="text-center text-base tracking-[0.4em]"
    />
  )
}
```

`web/src/features/auth/TotpEnrollment.tsx`:

```tsx
import QRCode from 'qrcode'
import { useEffect, useState } from 'react'
import type { MFAEnrollment } from '@/lib/types'

export const formatSecret = (secret: string) => secret.match(/.{1,4}/g)?.join(' ') ?? secret

// TotpEnrollment shows the QR code (rendered locally, never sent anywhere)
// and the key for apps that cannot scan.
export function TotpEnrollment({ enrollment }: { enrollment: MFAEnrollment }) {
  const [src, setSrc] = useState<string | null>(null)
  useEffect(() => {
    let live = true
    QRCode.toString(enrollment.uri, { type: 'svg', margin: 1, errorCorrectionLevel: 'M', color: { dark: '#0e1726', light: '#ffffff' } })
      .then((svg) => live && setSrc(`data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`))
      .catch(() => live && setSrc(null))
    return () => {
      live = false
    }
  }, [enrollment.uri])

  return (
    <div className="flex flex-col gap-3">
      <p className="text-muted">Scan the code with an authenticator app, then enter the 6-digit code it shows.</p>
      <div className="grid size-44 place-items-center self-center border border-line bg-[#ffffff] p-2">
        {src ? <img src={src} alt="QR code for your authenticator app" className="size-40" /> : <span className="text-muted">…</span>}
      </div>
      <div>
        <p className="text-xs text-muted">Can't scan? Enter this key:</p>
        <p className="font-mono text-sm tracking-wide select-all">{formatSecret(enrollment.secret)}</p>
      </div>
    </div>
  )
}
```

- [ ] **Step 4: Implement the login page**

`web/src/features/auth/LoginPage.tsx`:

```tsx
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useId, useState, type FormEvent } from 'react'
import { useNavigate, useSearchParams } from 'react-router'
import { api, ApiError } from '@/lib/api'
import { goNext, meKey, safeNext, useMe } from '@/lib/auth'
import type { AuthProviders, LoginResponse, MFAEnrollment } from '@/lib/types'
import { Button, buttonClass } from '@/ui/Button'
import { Field, Input } from '@/ui/Field'
import { FullPageLoading } from '@/ui/Loading'
import { Mark } from '@/ui/Mark'
import { CodeInput } from './CodeInput'
import { authErrorText, ssoErrorText } from './messages'
import { TotpEnrollment } from './TotpEnrollment'

type Step = { kind: 'password' } | { kind: 'mfa' } | { kind: 'enroll'; enrollment: MFAEnrollment }

const anonymous = { allowAnonymous: true }

export function LoginPage() {
  const [params] = useSearchParams()
  const next = safeNext(params.get('next'))
  const navigate = useNavigate()
  const qc = useQueryClient()
  const me = useMe()
  const providers = useQuery({
    queryKey: ['auth', 'providers'],
    queryFn: () => api.get<AuthProviders>('/api/v1/auth/providers'),
    meta: anonymous,
    staleTime: Infinity,
  })
  const [step, setStep] = useState<Step>({ kind: 'password' })
  const [error, setError] = useState<string | null>(() => ssoErrorText(params.get('error')))

  // Signed in (now or already): go where the user was heading.
  useEffect(() => {
    if (me.data) goNext(next, navigate)
  }, [me.data, next, navigate])

  if (me.isPending || me.data) return <FullPageLoading />

  const onResponse = async (res: LoginResponse) => {
    setError(null)
    if (res.status === 'ok') await qc.invalidateQueries({ queryKey: meKey })
    else if (res.status === 'mfa_required') setStep({ kind: 'mfa' })
    else if (res.enrollment) setStep({ kind: 'enroll', enrollment: res.enrollment })
  }
  const onError = (e: unknown) => {
    setError(authErrorText(e))
    if (e instanceof ApiError && e.code === 'mfa_expired') setStep({ kind: 'password' })
  }

  const title =
    step.kind === 'password' ? 'Sign in to k12r' : step.kind === 'mfa' ? 'Two-factor authentication' : 'Set up two-factor authentication'

  return (
    <div className="grid min-h-screen place-items-center px-4 py-10">
      <div className="w-full max-w-sm">
        <div className="mb-6 flex items-center gap-2">
          <Mark className="size-7" />
          <span className="font-mono text-xs text-muted">{window.location.host}</span>
        </div>
        <div className="border border-line bg-surface px-6 py-6">
          <h1 className="mb-1 font-display text-2xl font-semibold tracking-tight">{title}</h1>
          {step.kind === 'mfa' && <p className="mb-4 text-muted">Enter the 6-digit code from your authenticator app.</p>}
          {step.kind === 'password' && <p className="mb-4 text-muted">Kubernetes access, granted and audited.</p>}
          {error && (
            <p role="alert" className="mb-4 border-l-2 border-danger bg-danger/5 px-3 py-2 text-ink">
              {error}
            </p>
          )}
          {step.kind === 'password' && <PasswordForm onResponse={onResponse} onError={onError} />}
          {step.kind === 'enroll' && (
            <div className="flex flex-col gap-4">
              <TotpEnrollment enrollment={step.enrollment} />
              <CodeForm label="Turn on and sign in" onResponse={onResponse} onError={onError} />
            </div>
          )}
          {step.kind === 'mfa' && <CodeForm label="Verify" onResponse={onResponse} onError={onError} />}
          {step.kind !== 'password' && (
            <button type="button" onClick={() => setStep({ kind: 'password' })} className="mt-4 text-xs text-muted hover:text-ink">
              Start over
            </button>
          )}
        </div>
        {step.kind === 'password' && providers.data?.oidc && (
          <a href={`/auth/oidc/start?next=${encodeURIComponent(next)}`} className={`${buttonClass('secondary')} mt-3 w-full`}>
            Continue with single sign-on
          </a>
        )}
      </div>
    </div>
  )
}

function PasswordForm({ onResponse, onError }: { onResponse: (r: LoginResponse) => Promise<void>; onError: (e: unknown) => void }) {
  const id = useId()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const login = useMutation({
    mutationFn: (body: { username: string; password: string }) => api.post<LoginResponse>('/api/v1/auth/login', body),
    meta: anonymous,
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    login.mutateAsync({ username: username.trim(), password }).then(onResponse, onError)
  }
  return (
    <form onSubmit={submit} className="flex flex-col gap-3">
      <Field id={`${id}-u`} label="Username">
        <Input id={`${id}-u`} mono required autoFocus autoComplete="username" spellCheck={false} value={username} onChange={(e) => setUsername(e.target.value)} />
      </Field>
      <Field id={`${id}-p`} label="Password">
        <Input id={`${id}-p`} type="password" required autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
      </Field>
      <Button type="submit" variant="primary" disabled={login.isPending} className="mt-1 w-full">
        {login.isPending ? 'Signing in…' : 'Sign in'}
      </Button>
    </form>
  )
}

function CodeForm({ label, onResponse, onError }: {
  label: string
  onResponse: (r: LoginResponse) => Promise<void>
  onError: (e: unknown) => void
}) {
  const id = useId()
  const [code, setCode] = useState('')
  const verify = useMutation({
    mutationFn: (c: string) => api.post<LoginResponse>('/api/v1/auth/mfa', { code: c }),
    meta: anonymous,
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    verify.mutateAsync(code).then(onResponse, (err: unknown) => {
      setCode('')
      onError(err)
    })
  }
  return (
    <form onSubmit={submit} className="flex flex-col gap-3">
      <Field id={id} label="Authentication code">
        <CodeInput id={id} value={code} onChange={setCode} />
      </Field>
      <Button type="submit" variant="primary" disabled={verify.isPending || code.length !== 6} className="w-full">
        {verify.isPending ? 'Checking…' : label}
      </Button>
    </form>
  )
}
```

Em `web/src/app/router.tsx`, importe `LoginPage` de `@/features/auth/LoginPage` e acrescente como primeiro item de `routes`:

```tsx
  { path: '/login', element: <LoginPage /> },
```

- [ ] **Step 5: Run the tests and the typecheck**

Run: `cd web && yarn typecheck && yarn test; cd ..`
Expected: PASS.

- [ ] **Step 6: Try it against a real manager**

Com o manager rodando localmente (`make run`, com `--external-url https://localhost:8443`), rode `make web-dev`. Abra `http://localhost:5173/login`. Entre como `admin`; com `--require-mfa-for-admins` ligado, cadastre um autenticador. Depois rode `k12r login --server https://localhost:8443`: o navegador deve ir para a tela de login do console e voltar à CLI.
Expected: as duas entradas funcionam; o ⌘K abre a paleta.

- [ ] **Step 7: Commit**

```bash
git add web/src
git commit -m "feat(web): sign in with password, TOTP and single sign-on

Admins who must use two-factor authentication enroll an authenticator
on the sign-in page; the QR code is rendered in the browser.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 7: kubeconfig gerado no navegador

**Files:**
- Create: `web/src/lib/kubeconfig.ts`, `web/src/lib/kubeconfig.test.ts`
- Create: `web/src/features/kubeconfig/KubeconfigButton.tsx`

**Interfaces:**
- Consumes:
  - Task 3: `api`, tipos `Certificate`, `ClusterSummary`
  - Task 4: `Button`, `useToast`, `downloadText`, `formatRelative`, `errorMessage`
- Produces:
  - `newKeyAndCSR(): Promise<{ csrPem: string; keyPem: string }>`
  - `toPem(der: ArrayBuffer, label: string): string`
  - `kubeUserName(server: string): string`
  - `buildKubeconfig({ cert, keyPem, clusters }): string`
  - `createKubeconfig(clusters): Promise<{ filename, text, expiresAt }>`, que inclui só os clusters com `accessible`
  - `<KubeconfigButton clusters/>`

- [ ] **Step 1: Write the failing tests**

`web/src/lib/kubeconfig.test.ts`:

```ts
// @vitest-environment node
import * as x509 from '@peculiar/x509'
import { parse } from 'yaml'
import { clusters } from '@/test/fixtures'
import { mockApi } from '@/test/mockApi'
import { buildKubeconfig, createKubeconfig, kubeUserName, newKeyAndCSR } from './kubeconfig'

const pemToDer = (pem: string) => Uint8Array.from(atob(pem.replace(/-----[^-]+-----|\s/g, '')), (c) => c.charCodeAt(0))

const cert = {
  username: 'vera',
  certificate: '-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n',
  serverCA: '-----BEGIN CERTIFICATE-----\nMIIC\n-----END CERTIFICATE-----\n',
  expiresAt: '2026-12-08T20:00:00Z',
  server: 'https://k12r.example.com:8443',
}

test('newKeyAndCSR signs a P-256 request and keeps a PKCS#8 key', async () => {
  const { csrPem, keyPem } = await newKeyAndCSR()
  const csr = new x509.Pkcs10CertificateRequest(csrPem)
  expect(await csr.verify()).toBe(true)
  expect(csr.publicKey.algorithm).toMatchObject({ name: 'ECDSA', namedCurve: 'P-256' })
  expect(keyPem.startsWith('-----BEGIN PRIVATE KEY-----\n')).toBe(true)
  await expect(
    crypto.subtle.importKey('pkcs8', pemToDer(keyPem), { name: 'ECDSA', namedCurve: 'P-256' }, false, ['sign']),
  ).resolves.toBeDefined()
})

test('kubeUserName matches the CLI', () => {
  expect(kubeUserName('https://k12r.example.com:8443')).toBe('k12r@k12r.example.com-8443')
  expect(kubeUserName('https://k12r.example.com')).toBe('k12r@k12r.example.com')
})

test('buildKubeconfig embeds the certificate, the key and one context per cluster', () => {
  const kc = parse(buildKubeconfig({ cert, keyPem: '-----BEGIN PRIVATE KEY-----\nK\n-----END PRIVATE KEY-----\n', clusters }))
  expect(kc.contexts.map((c: { name: string }) => c.name)).toEqual(['k12r-dev', 'k12r-prod-br'])
  expect(kc['current-context']).toBe('k12r-dev')
  expect(kc.clusters[0].cluster.server).toBe('https://k12r.example.com/k8s/dev')
  expect(atob(kc.clusters[0].cluster['certificate-authority-data'])).toBe(cert.serverCA)
  expect(kc.users[0].name).toBe('k12r@k12r.example.com-8443')
  expect(atob(kc.users[0].user['client-certificate-data'])).toBe(cert.certificate)
  expect(atob(kc.users[0].user['client-key-data'])).toContain('BEGIN PRIVATE KEY')

  const publicCA = parse(buildKubeconfig({ cert: { ...cert, serverCA: undefined }, keyPem: 'k', clusters }))
  expect(publicCA.clusters[0].cluster).not.toHaveProperty('certificate-authority-data')
})

test('createKubeconfig sends only the CSR and keeps reachable clusters', async () => {
  const { calls } = mockApi({ 'POST /api/v1/certificates': cert })
  const out = await createKubeconfig(clusters)
  const body = calls[0]!.body as { csr: string }
  expect(Object.keys(body)).toEqual(['csr'])
  expect(body.csr).toMatch(/^-----BEGIN CERTIFICATE REQUEST-----/)
  expect(out.filename).toBe('k12r-k12r.example.com.kubeconfig')
  expect(parse(out.text).contexts.map((c: { name: string }) => c.name)).toEqual(['k12r-dev'])
})
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd web && yarn test src/lib/kubeconfig.test.ts; cd ..`
Expected: FAIL — `Failed to resolve import "./kubeconfig"`.

- [ ] **Step 3: Implement the kubeconfig builder**

`web/src/lib/kubeconfig.ts`:

```ts
import * as x509 from '@peculiar/x509'
import { stringify } from 'yaml'
import { api } from './api'
import type { Certificate, ClusterSummary } from './types'

const ecdsa = { name: 'ECDSA', namedCurve: 'P-256', hash: 'SHA-256' } as const

export function bytesToBase64(bytes: Uint8Array): string {
  let s = ''
  for (const b of bytes) s += String.fromCharCode(b)
  return btoa(s)
}

const textToBase64 = (text: string) => bytesToBase64(new TextEncoder().encode(text))

export function toPem(der: ArrayBuffer, label: string): string {
  const lines = bytesToBase64(new Uint8Array(der)).match(/.{1,64}/g) ?? []
  return `-----BEGIN ${label}-----\n${lines.join('\n')}\n-----END ${label}-----\n`
}

// newKeyAndCSR creates a P-256 key in the browser. Only the CSR is sent to
// the server; the private key goes straight into the downloaded file.
export async function newKeyAndCSR(): Promise<{ csrPem: string; keyPem: string }> {
  x509.cryptoProvider.set(globalThis.crypto)
  const keys = await globalThis.crypto.subtle.generateKey(ecdsa, true, ['sign', 'verify'])
  const csr = await x509.Pkcs10CertificateRequestGenerator.create({ name: 'CN=k12r-web', keys, signingAlgorithm: ecdsa })
  const pkcs8 = await globalThis.crypto.subtle.exportKey('pkcs8', keys.privateKey)
  return { csrPem: csr.toString('pem'), keyPem: toPem(pkcs8, 'PRIVATE KEY') }
}

// kubeUserName matches the user entry `k12r login` writes.
export function kubeUserName(server: string): string {
  const u = new URL(server)
  return `k12r@${u.hostname}${u.port ? `-${u.port}` : ''}`
}

export function buildKubeconfig({ cert, keyPem, clusters }: { cert: Certificate; keyPem: string; clusters: ClusterSummary[] }): string {
  const user = kubeUserName(cert.server)
  const ca = cert.serverCA ? { 'certificate-authority-data': textToBase64(cert.serverCA) } : {}
  const contexts = clusters.map((c) => ({ name: `k12r-${c.name}`, context: { cluster: `k12r-${c.name}`, user } }))
  return stringify({
    apiVersion: 'v1',
    kind: 'Config',
    preferences: {},
    clusters: clusters.map((c) => ({ name: `k12r-${c.name}`, cluster: { server: c.server, ...ca } })),
    users: [
      {
        name: user,
        user: { 'client-certificate-data': textToBase64(cert.certificate), 'client-key-data': textToBase64(keyPem) },
      },
    ],
    contexts,
    'current-context': contexts[0]?.name ?? '',
  })
}

export async function createKubeconfig(clusters: ClusterSummary[]) {
  const { csrPem, keyPem } = await newKeyAndCSR()
  const cert = await api.post<Certificate>('/api/v1/certificates', { csr: csrPem })
  return {
    filename: `k12r-${new URL(cert.server).hostname}.kubeconfig`,
    text: buildKubeconfig({ cert, keyPem, clusters: clusters.filter((c) => c.accessible) }),
    expiresAt: cert.expiresAt,
  }
}
```

`web/src/features/kubeconfig/KubeconfigButton.tsx`:

```tsx
import { useMutation } from '@tanstack/react-query'
import { Download } from 'lucide-react'
import { downloadText } from '@/lib/download'
import { createKubeconfig } from '@/lib/kubeconfig'
import { formatRelative } from '@/lib/time'
import type { ClusterSummary } from '@/lib/types'
import { Button } from '@/ui/Button'
import { errorMessage } from '@/ui/ErrorBanner'
import { useToast } from '@/ui/Toast'

export function KubeconfigButton({ clusters }: { clusters: ClusterSummary[] }) {
  const toast = useToast()
  const reachable = clusters.filter((c) => c.accessible).length
  const make = useMutation({
    mutationFn: () => createKubeconfig(clusters),
    onSuccess: (k) => {
      downloadText(k.filename, k.text, 'application/yaml')
      toast({ tone: 'ok', text: `Downloaded ${k.filename}. Its certificate expires ${formatRelative(k.expiresAt)}.` })
    },
    onError: (e) => toast({ tone: 'danger', text: errorMessage(e) }),
  })
  return (
    <Button
      variant="primary"
      disabled={reachable === 0 || make.isPending}
      title={reachable === 0 ? 'You have no clusters to connect to yet' : undefined}
      onClick={() => make.mutate()}
    >
      <Download aria-hidden className="size-4" />
      {make.isPending ? 'Creating…' : 'Download kubeconfig'}
    </Button>
  )
}
```

- [ ] **Step 4: Run the tests and the typecheck**

Run: `cd web && yarn typecheck && yarn test; cd ..`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src
git commit -m "feat(web): download a kubeconfig with a key made in the browser

The browser creates a P-256 key and sends only a CSR; the kubeconfig
gets one k12r-<cluster> context per reachable cluster, named like the
ones the CLI writes.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 8: Overview e Clusters (lista, detalhe, cadastro, exclusão e instalação do agente)

**Files:**
- Create: `web/src/lib/labels.ts`, `web/src/lib/labels.test.ts`
- Create: `web/src/features/overview/OverviewPage.tsx`
- Create em `web/src/features/clusters/`: `ClustersPage.tsx`, `ClusterDetailPage.tsx`, `ClusterFormPage.tsx`, `AgentInstall.tsx`, `agent.ts`
- Test: `web/src/features/clusters/agent.test.ts`, `web/src/features/clusters/Clusters.test.tsx`
- Modify: `web/src/app/router.tsx`

**Interfaces:**
- Consumes:
  - Task 3: `useCurrentUser`, `canRead`, `isAdmin`, `RequireRole`, `api`, `ApiError`, `enc`, tipos
  - Task 4: componentes de UI, `useClusters`, `useObject`, `useSave`, `useRemove`, `formatRelative`, `formatTimestamp`, `nameError`, `downloadText`
  - Task 7: `KubeconfigButton`
- Produces:
  - `lib/labels.ts`: `labelError(tag): string | null`, `parseLabels(tags): Record<string,string>`, `labelTags(labels?): string[]`
  - `agent.ts`: `shellQuote(v)`, `agentCommands(install: AgentInstall): string`
  - Rotas:
    - `/` → Overview
    - `/clusters` → lista
    - `/clusters/new` e `/clusters/:name/edit` → formulário (admin)
    - `/clusters/:name?tab=overview|access|agent` → detalhe

- [ ] **Step 1: Write the failing tests**

`web/src/lib/labels.test.ts`:

```ts
import { labelError, labelTags, parseLabels } from './labels'

test('labels round-trip between tags and maps', () => {
  expect(parseLabels(['env=prod', 'k12r.io/tier=gold', 'empty='])).toEqual({ env: 'prod', 'k12r.io/tier': 'gold', empty: '' })
  expect(labelTags({ env: 'prod', team: 'a' })).toEqual(['env=prod', 'team=a'])
  expect(labelTags(undefined)).toEqual([])
})

test('labelError explains invalid labels', () => {
  expect(labelError('env=prod')).toBeNull()
  expect(labelError('env')).toBe('Write labels as key=value.')
  expect(labelError('=prod')).toMatch(/key/)
  expect(labelError('env=has space')).toMatch(/value/)
})
```

`web/src/features/clusters/agent.test.ts`:

```ts
import { agentCommands, shellQuote } from './agent'

test('shellQuote leaves safe values alone and quotes the rest', () => {
  expect(shellQuote('k12r.example.com:7443')).toBe('k12r.example.com:7443')
  expect(shellQuote("it's")).toBe(`'it'\\''s'`)
})

test('agentCommands creates the secret idempotently and applies the manifests', () => {
  const out = agentCommands({ cluster: 'dev', token: 'tok en', tunnelAddress: 'k12r.example.com:7443', caCert: 'PEM' })
  expect(out).toBe(
    [
      'kubectl create namespace k12r-system --dry-run=client -o yaml | kubectl apply -f -',
      'kubectl -n k12r-system create secret generic k12r-agent \\',
      '  --from-literal=cluster=dev \\',
      '  --from-literal=manager-address=k12r.example.com:7443 \\',
      "  --from-literal=token='tok en' \\",
      '  --from-file=ca.crt=k12r-ca.crt \\',
      '  --dry-run=client -o yaml | kubectl apply -f -',
      'kubectl apply -k config/agent',
    ].join('\n'),
  )
})
```

`web/src/features/clusters/Clusters.test.tsx`:

```tsx
import { screen, within } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { admin, clusters, plain } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { ClusterDetailPage } from './ClusterDetailPage'
import { ClusterFormPage } from './ClusterFormPage'
import { ClustersPage } from './ClustersPage'

const routes = [
  { path: '/clusters', element: <RequireAuth><ClustersPage /></RequireAuth> },
  { path: '/clusters/new', element: <RequireAuth><ClusterFormPage /></RequireAuth> },
  { path: '/clusters/:name', element: <RequireAuth><ClusterDetailPage /></RequireAuth> },
]

test('lists clusters, filters through the URL and hides admin actions', async () => {
  mockApi({ 'GET /api/v1/me': plain, 'GET /api/v1/clusters': { items: clusters } })
  const { user, router } = renderRoutes(routes, '/clusters')
  const table = await screen.findByRole('table', { name: 'Clusters' })
  expect(within(table).getByText('Development')).toBeInTheDocument()
  expect(within(table).getByText('Disconnected')).toBeInTheDocument()
  expect(screen.queryByRole('link', { name: 'Add cluster' })).not.toBeInTheDocument()

  await user.type(screen.getByRole('searchbox', { name: 'Filter clusters' }), 'env=prod')
  expect(router.state.location.search).toBe('?q=env%3Dprod')
  expect(within(table).queryByText('Development')).not.toBeInTheDocument()
  expect(within(table).getByText('prod-br')).toBeInTheDocument()
})

test('adds a cluster and opens its agent instructions', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/clusters': { items: clusters },
    'POST /api/v1/clusters': (body: unknown) => reply(201, { ...(body as object), metadata: { name: 'staging', resourceVersion: '1' } }),
    'GET /api/v1/clusters/staging': { metadata: { name: 'staging', resourceVersion: '1' }, spec: {}, status: { phase: 'Pending' } },
  })
  const { user, router } = renderRoutes(routes, '/clusters/new')
  await user.type(await screen.findByLabelText('Name'), 'Bad_Name')
  await user.click(screen.getByRole('button', { name: 'Add cluster' }))
  expect(screen.getByText(/Use lowercase letters/)).toBeInTheDocument()

  await user.clear(screen.getByLabelText('Name'))
  await user.type(screen.getByLabelText('Name'), 'staging')
  await user.type(screen.getByLabelText('Display name'), 'Staging')
  await user.type(screen.getByLabelText('Labels'), 'env=stage{Enter}')
  await user.click(screen.getByRole('button', { name: 'Add cluster' }))

  await screen.findByRole('button', { name: 'Show install command' })
  expect(router.state.location.pathname + router.state.location.search).toBe('/clusters/staging?tab=agent')
  expect(calls.find((c) => c.method === 'POST')!.body).toEqual({
    metadata: { name: 'staging', labels: { env: 'stage' } },
    spec: { displayName: 'Staging' },
  })
})

test('shows who has access and reveals the agent command on request', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/clusters': { items: clusters },
    'GET /api/v1/clusters/dev': { metadata: { name: 'dev', resourceVersion: '7' }, spec: { displayName: 'Development' }, status: { phase: 'Connected' } },
    'GET /api/v1/clusters/dev/access': { items: [{ user: 'alice', rolePermission: 'dev-edit', source: 'group:devs' }] },
    'GET /api/v1/clusters/dev/agent': { cluster: 'dev', token: 's3cr3t', tunnelAddress: 'k12r.example.com:7443', caCert: 'PEM' },
  })
  const { user } = renderRoutes(routes, '/clusters/dev?tab=access')
  const row = await screen.findByRole('row', { name: /alice/ })
  expect(row).toHaveTextContent(/user alice.*group devs.*permission dev-edit.*cluster dev/)

  await user.click(screen.getByRole('tab', { name: 'Agent' }))
  expect(calls.some((c) => c.path.endsWith('/agent'))).toBe(false)
  await user.click(screen.getByRole('button', { name: 'Show install command' }))
  expect(await screen.findByText(/--from-literal=token=s3cr3t/)).toBeInTheDocument()
})
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd web && yarn test src/lib/labels.test.ts src/features/clusters; cd ..`
Expected: FAIL — `Failed to resolve import "./labels"` (e os demais).

- [ ] **Step 3: Implement labels and agent helpers**

`web/src/lib/labels.ts`:

```ts
const KEY = /^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*\/)?[A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?$/
const VALUE = /^([A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?)?$/

export function labelError(tag: string): string | null {
  const i = tag.indexOf('=')
  if (i < 0) return 'Write labels as key=value.'
  if (!KEY.test(tag.slice(0, i))) return `"${tag.slice(0, i)}" is not a valid label key.`
  if (!VALUE.test(tag.slice(i + 1))) return `"${tag.slice(i + 1)}" is not a valid label value.`
  return null
}

export function parseLabels(tags: string[]): Record<string, string> {
  return Object.fromEntries(tags.map((t) => [t.slice(0, t.indexOf('=')), t.slice(t.indexOf('=') + 1)]))
}

export function labelTags(labels: Record<string, string> | undefined): string[] {
  return Object.entries(labels ?? {}).map(([k, v]) => `${k}=${v}`)
}
```

`web/src/features/clusters/agent.ts`:

```ts
import type { AgentInstall } from '@/lib/types'

export function shellQuote(v: string): string {
  return /^[A-Za-z0-9._:/@=+-]+$/.test(v) ? v : `'${v.replace(/'/g, `'\\''`)}'`
}

// agentCommands installs the agent in the cluster kubectl points at. Running
// it again updates the secret.
export function agentCommands(a: AgentInstall): string {
  return [
    'kubectl create namespace k12r-system --dry-run=client -o yaml | kubectl apply -f -',
    'kubectl -n k12r-system create secret generic k12r-agent \\',
    `  --from-literal=cluster=${shellQuote(a.cluster)} \\`,
    `  --from-literal=manager-address=${shellQuote(a.tunnelAddress)} \\`,
    `  --from-literal=token=${shellQuote(a.token)} \\`,
    '  --from-file=ca.crt=k12r-ca.crt \\',
    '  --dry-run=client -o yaml | kubectl apply -f -',
    'kubectl apply -k config/agent',
  ].join('\n')
}
```

- [ ] **Step 4: Implement the clusters pages**

`web/src/features/clusters/ClustersPage.tsx`:

```tsx
import { Link, useSearchParams } from 'react-router'
import { enc } from '@/lib/api'
import { isAdmin, useCurrentUser } from '@/lib/auth'
import { useClusters } from '@/lib/resources'
import { formatRelative, formatTimestamp } from '@/lib/time'
import type { ClusterSummary } from '@/lib/types'
import { buttonClass } from '@/ui/Button'
import { DataTable, type Column } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Input } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { phaseTone, StatusBadge } from '@/ui/Status'

const columns: Column<ClusterSummary>[] = [
  {
    key: 'name',
    header: 'Name',
    cell: (c) => (
      <span className="flex flex-col leading-tight">
        <span className="font-mono">{c.name}</span>
        {c.displayName && <span className="text-xs text-muted">{c.displayName}</span>}
      </span>
    ),
  },
  { key: 'status', header: 'Status', cell: (c) => <StatusBadge tone={phaseTone(c.phase)}>{c.phase || 'Unknown'}</StatusBadge> },
  { key: 'k8s', header: 'Kubernetes', cell: (c) => <span className="font-mono">{c.kubernetesVersion ?? '—'}</span> },
  { key: 'agent', header: 'Agent', cell: (c) => <span className="font-mono">{c.agentVersion ?? '—'}</span> },
  {
    key: 'heartbeat',
    header: 'Heartbeat',
    cell: (c) => <time title={formatTimestamp(c.lastHeartbeat)}>{formatRelative(c.lastHeartbeat)}</time>,
  },
  {
    key: 'access',
    header: 'Your access',
    cell: (c) => (c.accessible ? <StatusBadge tone="ok">Granted</StatusBadge> : <span className="text-muted">None</span>),
  },
]

export function matchesCluster(c: ClusterSummary, q: string): boolean {
  const needle = q.trim().toLowerCase()
  if (!needle) return true
  const hay = [c.name, c.displayName ?? '', ...Object.entries(c.labels ?? {}).map(([k, v]) => `${k}=${v}`)]
  return hay.some((h) => h.toLowerCase().includes(needle))
}

export function ClustersPage() {
  const me = useCurrentUser()
  const clusters = useClusters()
  const [params, setParams] = useSearchParams()
  const q = params.get('q') ?? ''
  const all = clusters.data ?? []
  const rows = all.filter((c) => matchesCluster(c, q))
  const connected = all.filter((c) => c.phase === 'Connected').length

  return (
    <>
      <PageHeader
        title="Clusters"
        context={clusters.data ? `${all.length} clusters · ${connected} connected` : undefined}
        actions={
          isAdmin(me) && (
            <Link to="/clusters/new" className={buttonClass('primary')}>
              Add cluster
            </Link>
          )
        }
      />
      <PageBody>
        <Input
          type="search"
          aria-label="Filter clusters"
          placeholder="Filter by name or label (env=prod)"
          value={q}
          onChange={(e) => setParams(e.target.value ? { q: e.target.value } : {}, { replace: true })}
          className="max-w-sm"
        />
        {clusters.isPending && <Loading />}
        {clusters.isError && <ErrorBanner error={clusters.error} onRetry={() => void clusters.refetch()} />}
        {clusters.data && (
          <DataTable
            caption="Clusters"
            columns={columns}
            rows={rows}
            rowKey={(c) => c.name}
            rowHref={(c) => `/clusters/${enc(c.name)}`}
            empty={
              q ? (
                <EmptyState title={`No clusters match “${q}”`} body="Try another name, or a label such as env=prod." />
              ) : isAdmin(me) ? (
                <EmptyState
                  title="No clusters yet"
                  body="Add a cluster, then install the agent in it. The agent connects out to k12r, so the cluster needs no inbound access."
                  action={<Link to="/clusters/new" className={buttonClass('primary')}>Add cluster</Link>}
                />
              ) : (
                <EmptyState title="No clusters for you yet" body="You don't have access to any cluster. Ask an administrator for a permission." />
              )
            }
          />
        )}
      </PageBody>
    </>
  )
}
```

`web/src/features/clusters/AgentInstall.tsx`:

```tsx
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { api, ApiError, enc } from '@/lib/api'
import { downloadText } from '@/lib/download'
import type { AgentInstall as Install } from '@/lib/types'
import { Button } from '@/ui/Button'
import { CodeBlock } from '@/ui/CodeBlock'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { Section } from '@/ui/Section'
import { agentCommands } from './agent'

export function AgentInstall({ cluster }: { cluster: string }) {
  const [shown, setShown] = useState(false)
  const install = useQuery({
    queryKey: ['agent', cluster],
    queryFn: () => api.get<Install>(`/api/v1/clusters/${enc(cluster)}/agent`),
    enabled: shown,
    staleTime: 0,
    gcTime: 0,
    // The controller creates the token a moment after the cluster.
    retry: (n, e) => e instanceof ApiError && e.code === 'token_pending' && n < 10,
    retryDelay: 2000,
  })
  const description = 'The agent runs inside the cluster and connects out to k12r; the cluster needs no inbound access.'

  if (!shown) {
    return (
      <Section title="Install the agent" description={description}>
        <p className="text-muted">Showing the command reveals the cluster's agent token. Viewing it is recorded in the audit log.</p>
        <div>
          <Button variant="primary" onClick={() => setShown(true)}>
            Show install command
          </Button>
        </div>
      </Section>
    )
  }
  if (install.isPending) return <Loading label="Fetching the agent token…" />
  if (install.isError) return <ErrorBanner error={install.error} onRetry={() => void install.refetch()} />

  const commands = agentCommands(install.data)
  return (
    <Section title="Install the agent" description={description}>
      <ol className="flex list-decimal flex-col gap-4 pl-5 marker:text-muted">
        <li>
          <p className="mb-2">Download the k12r CA certificate.</p>
          <Button onClick={() => downloadText('k12r-ca.crt', install.data.caCert, 'application/x-pem-file')}>Download k12r-ca.crt</Button>
        </li>
        <li>
          <p className="mb-2">
            With kubectl pointing at the cluster, run this from a checkout of the k12r repository, in the folder with{' '}
            <code className="font-mono">k12r-ca.crt</code>:
          </p>
          <CodeBlock copy={commands}>{commands}</CodeBlock>
        </li>
        <li>The cluster shows Connected here once the agent reaches k12r.</li>
      </ol>
    </Section>
  )
}
```

`web/src/features/clusters/ClusterDetailPage.tsx`:

```tsx
import { useQuery } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { api, enc } from '@/lib/api'
import { canRead, isAdmin, useCurrentUser } from '@/lib/auth'
import { useClusters, useObject, useRemove } from '@/lib/resources'
import { formatRelative, formatTimestamp } from '@/lib/time'
import type { ClusterAccess, ClusterObject, List } from '@/lib/types'
import { AccessPath, grantPath } from '@/ui/AccessPath'
import { Button, buttonClass } from '@/ui/Button'
import { CodeBlock } from '@/ui/CodeBlock'
import { ConfirmDialog } from '@/ui/ConfirmDialog'
import { DataTable } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Properties, Section } from '@/ui/Section'
import { phaseTone, StatusBadge, Tag } from '@/ui/Status'
import { Tab, TabList, TabPanel, Tabs } from '@/ui/Tabs'
import { useToast } from '@/ui/Toast'
import { AgentInstall } from './AgentInstall'

export function ClusterDetailPage() {
  const { name = '' } = useParams()
  const me = useCurrentUser()
  const reader = canRead(me)
  const admin = isAdmin(me)
  const clusters = useClusters()
  const obj = useObject<ClusterObject>('clusters', name, reader)
  const [params, setParams] = useSearchParams()
  const tab = params.get('tab') ?? 'overview'
  const [deleting, setDeleting] = useState(false)
  const remove = useRemove('clusters')
  const navigate = useNavigate()
  const toast = useToast()

  const summary = clusters.data?.find((c) => c.name === name)
  if (clusters.isPending || (reader && obj.isPending)) return <Loading />
  if (!summary && !obj.data) {
    return (
      <PageBody>
        {clusters.isError ? (
          <ErrorBanner error={clusters.error} />
        ) : (
          <EmptyState title="Cluster not found" body={`There is no cluster named ${name}, or you can't see it.`} />
        )}
      </PageBody>
    )
  }
  const phase = obj.data?.status?.phase ?? summary?.phase ?? ''
  const status = obj.data?.status
  const sync = status?.rbacSync

  return (
    <>
      <PageHeader
        back={{ to: '/clusters', label: 'Clusters' }}
        title={<span className="font-mono">{name}</span>}
        context={
          <span className="flex items-center gap-3">
            <StatusBadge tone={phaseTone(phase)}>{phase || 'Unknown'}</StatusBadge>
            {(obj.data?.spec.displayName ?? summary?.displayName) && <span>{obj.data?.spec.displayName ?? summary?.displayName}</span>}
          </span>
        }
        actions={
          admin && (
            <>
              <Link to={`/clusters/${enc(name)}/edit`} className={buttonClass()}>
                Edit
              </Link>
              <Button variant="danger" onClick={() => setDeleting(true)}>
                Delete
              </Button>
            </>
          )
        }
      />
      <PageBody>
        <Tabs value={tab} onValueChange={(v) => setParams(v === 'overview' ? {} : { tab: v }, { replace: true })}>
          <TabList label="Cluster sections">
            <Tab value="overview">Overview</Tab>
            {reader && <Tab value="access">Access</Tab>}
            {admin && <Tab value="agent">Agent</Tab>}
          </TabList>
          <TabPanel value="overview">
            <div className="flex flex-col gap-6">
              <Properties
                items={[
                  ['Description', obj.data?.spec.description ?? summary?.description],
                  [
                    'Labels',
                    Object.keys(summary?.labels ?? obj.data?.metadata.labels ?? {}).length ? (
                      <span className="flex flex-wrap gap-1">
                        {Object.entries(summary?.labels ?? obj.data?.metadata.labels ?? {}).map(([k, v]) => (
                          <Tag key={k}>{`${k}=${v}`}</Tag>
                        ))}
                      </span>
                    ) : undefined,
                  ],
                  ['Kubernetes', <span className="font-mono">{status?.kubernetesVersion ?? summary?.kubernetesVersion ?? '—'}</span>],
                  ['Agent', <span className="font-mono">{status?.agentVersion ?? summary?.agentVersion ?? '—'}</span>],
                  [
                    'Last heartbeat',
                    <time title={formatTimestamp(status?.lastHeartbeat ?? summary?.lastHeartbeat)}>
                      {formatRelative(status?.lastHeartbeat ?? summary?.lastHeartbeat)}
                    </time>,
                  ],
                  ...(sync
                    ? ([
                        ['RBAC sync', sync.error ? <span className="text-danger">{sync.error}</span> : `${sync.appliedObjects ?? 0} objects, ${formatRelative(sync.lastSyncTime)}`],
                      ] as [string, ReactNode][])
                    : []),
                ]}
              />
              {summary?.accessible && (
                <Section title="Connect with kubectl" description="Download a kubeconfig from your profile, or use the CLI:">
                  <CodeBlock copy={`k12r use ${name}`}>{`k12r use ${name}`}</CodeBlock>
                </Section>
              )}
            </div>
          </TabPanel>
          {reader && (
            <TabPanel value="access">
              <ClusterAccessTable cluster={name} />
            </TabPanel>
          )}
          {admin && (
            <TabPanel value="agent">
              <AgentInstall cluster={name} />
            </TabPanel>
          )}
        </Tabs>
      </PageBody>
      <ConfirmDialog
        open={deleting}
        onOpenChange={setDeleting}
        title={`Delete cluster ${name}`}
        body="Everyone loses access to this cluster through k12r, and its agent can no longer connect. The cluster itself is not changed."
        confirmText={name}
        actionLabel="Delete cluster"
        onConfirm={async () => {
          await remove.mutateAsync(name)
          toast({ tone: 'ok', text: `Deleted cluster ${name}` })
          navigate('/clusters', { replace: true })
        }}
      />
    </>
  )
}

function ClusterAccessTable({ cluster }: { cluster: string }) {
  const access = useQuery({
    queryKey: ['cluster-access', cluster],
    queryFn: ({ signal }) => api.get<List<ClusterAccess>>(`/api/v1/clusters/${enc(cluster)}/access`, signal).then((l) => l.items),
  })
  if (access.isPending) return <Loading />
  if (access.isError) return <ErrorBanner error={access.error} onRetry={() => void access.refetch()} />
  return (
    <DataTable
      caption={`Who can access ${cluster}`}
      columns={[
        { key: 'path', header: 'Access', cell: (a) => <AccessPath segments={grantPath({ ...a, cluster })} /> },
        { key: 'expires', header: 'Expires', cell: (a) => (a.expiresAt ? formatRelative(a.expiresAt) : 'Never') },
      ]}
      rows={access.data}
      rowKey={(a) => `${a.user}/${a.rolePermission}/${a.source}`}
      empty={<EmptyState title="Nobody has access yet" body="Create a permission that selects this cluster and give it to users or groups." />}
    />
  )
}
```

Acrescente a `web/src/lib/types.ts`:

```ts
export interface ClusterAccess {
  user: string
  rolePermission: string
  source: string
  expiresAt?: string
}
```

`web/src/features/clusters/ClusterFormPage.tsx`:

```tsx
import { useId, useState, type FormEvent } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { ApiError, enc } from '@/lib/api'
import { labelError, labelTags, parseLabels } from '@/lib/labels'
import { nameError } from '@/lib/names'
import { useObject, useSave } from '@/lib/resources'
import type { ClusterObject } from '@/lib/types'
import { Button, buttonClass } from '@/ui/Button'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Field, Input, Textarea } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { TagInput } from '@/ui/TagInput'
import { useToast } from '@/ui/Toast'

export function ClusterFormPage() {
  const { name } = useParams()
  const existing = useObject<ClusterObject>('clusters', name ?? '', name !== undefined)
  if (name !== undefined && existing.isPending) return <Loading />
  if (existing.isError) return <PageBody><ErrorBanner error={existing.error} /></PageBody>
  return <ClusterForm key={existing.data?.metadata.resourceVersion ?? 'new'} initial={existing.data} />
}

function ClusterForm({ initial }: { initial?: ClusterObject }) {
  const id = useId()
  const navigate = useNavigate()
  const toast = useToast()
  const save = useSave<ClusterObject>('clusters')
  const [name, setName] = useState(initial?.metadata.name ?? '')
  const [displayName, setDisplayName] = useState(initial?.spec.displayName ?? '')
  const [description, setDescription] = useState(initial?.spec.description ?? '')
  const [labels, setLabels] = useState(labelTags(initial?.metadata.labels))
  const [nameErr, setNameErr] = useState<string | null>(null)
  const apiErr = save.error instanceof ApiError ? save.error : null
  const back = initial ? `/clusters/${enc(initial.metadata.name)}` : '/clusters'

  const submit = (e: FormEvent) => {
    e.preventDefault()
    const err = initial ? null : nameError(name)
    setNameErr(err)
    if (err) return
    save
      .mutateAsync({
        metadata: { name, resourceVersion: initial?.metadata.resourceVersion, labels: parseLabels(labels) },
        spec: { displayName: displayName.trim() || undefined, description: description.trim() || undefined },
      })
      .then((saved) => {
        toast({ tone: 'ok', text: `${initial ? 'Saved' : 'Added'} cluster ${saved.metadata.name}` })
        navigate(initial ? back : `/clusters/${enc(saved.metadata.name)}?tab=agent`)
      }, () => undefined)
  }

  return (
    <>
      <PageHeader back={{ to: back, label: initial ? initial.metadata.name : 'Clusters' }} title={initial ? 'Edit cluster' : 'Add cluster'} />
      <PageBody>
        <form onSubmit={submit} noValidate className="flex max-w-xl flex-col gap-4">
          <Field
            id={`${id}-name`}
            label="Name"
            error={nameErr ?? apiErr?.field('metadata.name')}
            hint="Lowercase letters, digits and hyphens. kubectl shows it as the context k12r-<name>."
          >
            <Input
              id={`${id}-name`}
              mono
              autoFocus={!initial}
              disabled={!!initial}
              value={name}
              aria-invalid={nameErr ? true : undefined}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field id={`${id}-display`} label="Display name" error={apiErr?.field('displayName')}>
            <Input id={`${id}-display`} value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
          </Field>
          <Field id={`${id}-desc`} label="Description" error={apiErr?.field('description')}>
            <Textarea id={`${id}-desc`} value={description} onChange={(e) => setDescription(e.target.value)} />
          </Field>
          <Field id={`${id}-labels`} label="Labels" hint="key=value pairs. Permissions can select clusters by label.">
            <TagInput id={`${id}-labels`} value={labels} onChange={setLabels} validate={labelError} placeholder="env=prod" />
          </Field>
          {save.isError && !apiErr?.causes.length && <ErrorBanner error={save.error} />}
          <div className="flex gap-2">
            <Button type="submit" variant="primary" disabled={save.isPending}>
              {save.isPending ? 'Saving…' : initial ? 'Save cluster' : 'Add cluster'}
            </Button>
            <Link to={back} className={buttonClass('ghost')}>
              Cancel
            </Link>
          </div>
        </form>
      </PageBody>
    </>
  )
}
```

- [ ] **Step 5: Implement the overview**

`web/src/features/overview/OverviewPage.tsx`:

```tsx
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, enc } from '@/lib/api'
import { canRead, useCurrentUser } from '@/lib/auth'
import { useClusters, useList } from '@/lib/resources'
import { formatRelative } from '@/lib/time'
import type { AuditPage, Group, RolePermission, User } from '@/lib/types'
import { DataTable } from '@/ui/DataTable'
import { CodeBlock } from '@/ui/CodeBlock'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Section } from '@/ui/Section'
import { httpTone, phaseTone, StatusBadge } from '@/ui/Status'
import { KubeconfigButton } from '@/features/kubeconfig/KubeconfigButton'

export function OverviewPage() {
  const me = useCurrentUser()
  const reader = canRead(me)
  const clusters = useClusters()
  const users = useList<User>('users', reader)
  const groups = useList<Group>('groups', reader)
  const perms = useList<RolePermission>('rolepermissions', reader)
  const recent = useQuery({
    queryKey: ['audit', 'recent'],
    queryFn: ({ signal }) => api.get<AuditPage>('/api/v1/audit?limit=8', signal),
  })

  const all = clusters.data ?? []
  const mine = all.filter((c) => c.accessible)
  const connected = all.filter((c) => c.phase === 'Connected').length
  const context = reader
    ? [
        `${all.length} clusters`,
        `${connected} connected`,
        users.data && `${users.data.length} users`,
        groups.data && `${groups.data.length} groups`,
        perms.data && `${perms.data.length} permissions`,
      ]
        .filter(Boolean)
        .join(' · ')
    : `You can reach ${mine.length} ${mine.length === 1 ? 'cluster' : 'clusters'}.`

  return (
    <>
      <PageHeader title={`Hello, ${me.displayName || me.username}`} context={clusters.data ? context : undefined} />
      <PageBody>
        <Section title="Your clusters" description="Clusters you can reach with kubectl right now." actions={<KubeconfigButton clusters={all} />}>
          {clusters.isPending && <Loading />}
          {clusters.isError && <ErrorBanner error={clusters.error} onRetry={() => void clusters.refetch()} />}
          {clusters.data && (
            <DataTable
              caption="Your clusters"
              columns={[
                { key: 'name', header: 'Name', cell: (c) => <span className="font-mono">{c.name}</span> },
                { key: 'status', header: 'Status', cell: (c) => <StatusBadge tone={phaseTone(c.phase)}>{c.phase || 'Unknown'}</StatusBadge> },
                { key: 'use', header: 'Use it', cell: (c) => <code className="font-mono text-xs text-muted">k12r use {c.name}</code> },
              ]}
              rows={mine}
              rowKey={(c) => c.name}
              rowHref={(c) => `/clusters/${enc(c.name)}`}
              empty={<EmptyState title="No clusters for you yet" body="Ask an administrator for a permission on the clusters you need." />}
            />
          )}
        </Section>
        <Section title="Connect from a terminal" description="Sign in once with the CLI; it renews your certificate when needed.">
          <CodeBlock copy={`k12r login --server ${window.location.origin}`}>
            {`k12r login --server ${window.location.origin}\nk12r clusters\nk12r use <cluster>`}
          </CodeBlock>
        </Section>
        <Section
          title={reader ? 'Recent activity' : 'Your recent activity'}
          actions={<Link to="/audit" className="text-sm font-medium text-accent hover:underline">Open the audit log</Link>}
        >
          {recent.isPending && <Loading />}
          {recent.isError && <ErrorBanner error={recent.error} />}
          {recent.data && (
            <DataTable
              caption="Recent activity"
              columns={[
                { key: 'when', header: 'When', cell: (e) => formatRelative(e.time) },
                { key: 'who', header: 'User', cell: (e) => <span className="font-mono">{e.username}</span> },
                { key: 'what', header: 'Event', cell: (e) => <span className="font-mono">{e.type}</span> },
                {
                  key: 'request',
                  header: 'Request',
                  cell: (e) => <span className="font-mono text-xs">{[e.cluster, e.verb, e.resource, e.namespace, e.name].filter(Boolean).join(' ')}</span>,
                },
                { key: 'status', header: 'Status', cell: (e) => <StatusBadge tone={httpTone(e.statusCode)}>{e.statusCode}</StatusBadge> },
              ]}
              rows={recent.data.items}
              rowKey={(e) => String(e.id)}
              rowHref={(e) => `/audit?event=${e.id}`}
              empty={<EmptyState title="Nothing recorded yet" />}
            />
          )}
        </Section>
      </PageBody>
    </>
  )
}
```

- [ ] **Step 6: Add the routes**

Em `web/src/app/router.tsx`, importe as páginas e acrescente no início de `appRoutes` (antes de `*`):

```tsx
  { index: true, element: <OverviewPage /> },
  { path: 'clusters', element: <ClustersPage /> },
  { path: 'clusters/new', element: <RequireRole role="admin"><ClusterFormPage /></RequireRole> },
  { path: 'clusters/:name', element: <ClusterDetailPage /> },
  { path: 'clusters/:name/edit', element: <RequireRole role="admin"><ClusterFormPage /></RequireRole> },
```

(`RequireRole` vem de `@/lib/auth`.)

- [ ] **Step 7: Run the tests and the typecheck**

Run: `cd web && yarn typecheck && yarn test; cd ..`
Expected: PASS.

- [ ] **Step 8: Commit**

```bash
git add web/src
git commit -m "feat(web): add the overview and cluster pages

Admins add clusters and get the agent install command on demand (the
token view is audited); viewers see who has access to each cluster
and why.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 9: Users

**Files:**
- Create em `web/src/features/users/`: `UsersPage.tsx`, `UserDetailPage.tsx`, `UserFormPage.tsx`, `SetPasswordDialog.tsx`, `AccountActions.tsx`
- Test: `web/src/features/users/Users.test.tsx`
- Modify: `web/src/app/router.tsx`

**Interfaces:**
- Consumes:
  - Task 3: `useCurrentUser`, `isAdmin`, `RequireRole`, `api`, `ApiError`, `enc`, `User`, `RolePermission`
  - Task 4: componentes de UI, `useList`, `useObject`, `useSave`, `useRemove`, `resourceKey`, `nameError`, `formatRelative`
- Produces:
  - Rotas (leitura para admin/viewer; escrita só admin):
    - `/users`
    - `/users/new` (admin)
    - `/users/:name`
    - `/users/:name/edit` (admin)
  - `<SetPasswordDialog user open onOpenChange/>`: faz `PUT /api/v1/users/{name}/password {password}`
  - `providerLabel(p?)`: `'Password'` | `'Single sign-on'`

- [ ] **Step 1: Write the failing tests**

`web/src/features/users/Users.test.tsx`:

```tsx
import { screen, waitFor, within } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import type { User } from '@/lib/types'
import { admin } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { UserDetailPage } from './UserDetailPage'
import { UserFormPage } from './UserFormPage'
import { UsersPage } from './UsersPage'

const alice: User = {
  metadata: { name: 'alice', resourceVersion: '3' },
  spec: { email: 'alice@acme.com', displayName: 'Alice', authProvider: 'local', roles: [] },
  status: {
    groups: ['devs'],
    effectivePermissions: [{ cluster: 'dev', rolePermission: 'dev-edit', source: 'group:devs' }],
    lastLogin: '2026-12-08T10:00:00Z',
    mfaEnabled: true,
  },
}

const routes = [
  { path: '/users', element: <RequireAuth><UsersPage /></RequireAuth> },
  { path: '/users/new', element: <RequireAuth><UserFormPage /></RequireAuth> },
  { path: '/users/:name', element: <RequireAuth><UserDetailPage /></RequireAuth> },
]

test('lists users with their sign-in method, roles and two-factor state', async () => {
  mockApi({ 'GET /api/v1/me': admin, 'GET /api/v1/users': { items: [alice] } })
  renderRoutes(routes, '/users')
  const row = await screen.findByRole('row', { name: /alice/ })
  expect(row).toHaveTextContent('alice@acme.com')
  expect(row).toHaveTextContent('Password')
  expect(within(row).getByText('On')).toBeInTheDocument()
  expect(within(row).getByText('Active')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Add user' })).toBeInTheDocument()
})

test('creates a local user with roles, permissions and a password', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/rolepermissions': { items: [{ metadata: { name: 'dev-edit' }, spec: { clusters: { names: ['dev'] }, namespaces: ['*'], clusterRoleRef: 'edit' } }] },
    'POST /api/v1/users': (body: unknown) => reply(201, { ...(body as object), metadata: { name: 'bob', resourceVersion: '1' } }),
    'PUT /api/v1/users/bob/password': reply(204),
    'GET /api/v1/users/bob': { metadata: { name: 'bob', resourceVersion: '1' }, spec: { email: 'bob@acme.com', authProvider: 'local' } },
  })
  const { user, router } = renderRoutes(routes, '/users/new')
  await user.type(await screen.findByLabelText('Name'), 'bob')
  await user.type(screen.getByLabelText('Email'), 'bob@acme.com')
  await user.click(screen.getByLabelText(/^Viewer/))
  await user.type(screen.getByLabelText('Permissions'), 'dev-edit{Enter}')
  await user.type(screen.getByLabelText('Initial password'), 'a long passphrase')
  await user.click(screen.getByRole('button', { name: 'Add user' }))

  await screen.findByText('bob@acme.com')
  expect(router.state.location.pathname).toBe('/users/bob')
  expect(calls.find((c) => c.method === 'POST')!.body).toEqual({
    metadata: { name: 'bob' },
    spec: { email: 'bob@acme.com', authProvider: 'local', roles: ['viewer'], rolePermissions: ['dev-edit'] },
  })
  expect(calls.find((c) => c.method === 'PUT')!.body).toEqual({ password: 'a long passphrase' })
})

test('explains effective permissions and disables a user', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/users/alice': alice,
    'PUT /api/v1/users/alice': (body: unknown) => body,
  })
  const { user } = renderRoutes(routes, '/users/alice')
  const row = await screen.findByRole('row', { name: /dev-edit/ })
  expect(row).toHaveTextContent(/group devs.*permission dev-edit.*cluster dev/)

  await user.click(screen.getByRole('button', { name: 'Disable user' }))
  await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Disable user' }))
  await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true))
  const put = calls.find((c) => c.method === 'PUT')!
  expect(put.body).toMatchObject({ metadata: { name: 'alice', resourceVersion: '3' }, spec: { disabled: true, email: 'alice@acme.com' } })
})
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd web && yarn test src/features/users; cd ..`
Expected: FAIL — `Failed to resolve import "./UserDetailPage"`.

- [ ] **Step 3: Implement the list and the form**

`web/src/features/users/UsersPage.tsx`:

```tsx
import { Link, useSearchParams } from 'react-router'
import { enc } from '@/lib/api'
import { isAdmin, useCurrentUser } from '@/lib/auth'
import { useList } from '@/lib/resources'
import { formatRelative } from '@/lib/time'
import type { Provider, User } from '@/lib/types'
import { buttonClass } from '@/ui/Button'
import { DataTable, type Column } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Input } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { StatusBadge, Tag } from '@/ui/Status'

export const providerLabel = (p?: Provider) => (p === 'oidc' ? 'Single sign-on' : 'Password')

const columns: Column<User>[] = [
  {
    key: 'name',
    header: 'User',
    cell: (u) => (
      <span className="flex flex-col leading-tight">
        <span className="font-mono">{u.metadata.name}</span>
        {u.spec.displayName && <span className="text-xs text-muted">{u.spec.displayName}</span>}
      </span>
    ),
  },
  { key: 'email', header: 'Email', cell: (u) => u.spec.email },
  { key: 'signin', header: 'Sign-in', cell: (u) => providerLabel(u.spec.authProvider) },
  {
    key: 'roles',
    header: 'Roles',
    cell: (u) => (u.spec.roles?.length ? <span className="flex gap-1">{u.spec.roles.map((r) => <Tag key={r}>{r}</Tag>)}</span> : <span className="text-muted">—</span>),
  },
  {
    key: 'mfa',
    header: 'Two-factor',
    cell: (u) => (u.status?.mfaEnabled ? <StatusBadge tone="ok">On</StatusBadge> : <StatusBadge tone="idle">Off</StatusBadge>),
  },
  {
    key: 'state',
    header: 'Status',
    cell: (u) => (u.spec.disabled ? <StatusBadge tone="idle">Disabled</StatusBadge> : <StatusBadge tone="ok">Active</StatusBadge>),
  },
  { key: 'last', header: 'Last sign-in', cell: (u) => formatRelative(u.status?.lastLogin) },
]

export function UsersPage() {
  const me = useCurrentUser()
  const users = useList<User>('users')
  const [params, setParams] = useSearchParams()
  const q = (params.get('q') ?? '').trim().toLowerCase()
  const rows = (users.data ?? []).filter(
    (u) => !q || [u.metadata.name, u.spec.email, u.spec.displayName ?? ''].some((v) => v.toLowerCase().includes(q)),
  )
  return (
    <>
      <PageHeader
        title="Users"
        context={users.data && `${users.data.length} users · ${users.data.filter((u) => u.spec.disabled).length} disabled`}
        actions={isAdmin(me) && <Link to="/users/new" className={buttonClass('primary')}>Add user</Link>}
      />
      <PageBody>
        <Input
          type="search"
          aria-label="Filter users"
          placeholder="Filter by name or email"
          value={params.get('q') ?? ''}
          onChange={(e) => setParams(e.target.value ? { q: e.target.value } : {}, { replace: true })}
          className="max-w-sm"
        />
        {users.isPending && <Loading />}
        {users.isError && <ErrorBanner error={users.error} onRetry={() => void users.refetch()} />}
        {users.data && (
          <DataTable
            caption="Users"
            columns={columns}
            rows={rows}
            rowKey={(u) => u.metadata.name}
            rowHref={(u) => `/users/${enc(u.metadata.name)}`}
            empty={<EmptyState title={q ? `No users match “${q}”` : 'No users yet'} />}
          />
        )}
      </PageBody>
    </>
  )
}
```

`web/src/features/users/UserFormPage.tsx`:

```tsx
import { useQueryClient } from '@tanstack/react-query'
import { useId, useState, type FormEvent } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, ApiError, enc } from '@/lib/api'
import { nameError } from '@/lib/names'
import { useList, useObject, useSave } from '@/lib/resources'
import type { Provider, Role, RolePermission, User } from '@/lib/types'
import { Button, buttonClass } from '@/ui/Button'
import { ErrorBanner, errorMessage } from '@/ui/ErrorBanner'
import { Checkbox, Field, Input, Select } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { TagInput } from '@/ui/TagInput'
import { useToast } from '@/ui/Toast'

export function UserFormPage() {
  const { name } = useParams()
  const existing = useObject<User>('users', name ?? '', name !== undefined)
  if (name !== undefined && existing.isPending) return <Loading />
  if (existing.isError) return <PageBody><ErrorBanner error={existing.error} /></PageBody>
  return <UserForm key={existing.data?.metadata.resourceVersion ?? 'new'} initial={existing.data} />
}

const roleOptions: { value: Role; label: string; hint: string }[] = [
  { value: 'admin', label: 'Admin', hint: 'Manages users, groups, permissions, clusters and settings.' },
  { value: 'viewer', label: 'Viewer', hint: 'Reads everything in k12r and changes nothing.' },
]

function UserForm({ initial }: { initial?: User }) {
  const id = useId()
  const navigate = useNavigate()
  const toast = useToast()
  const qc = useQueryClient()
  const save = useSave<User>('users')
  const perms = useList<RolePermission>('rolepermissions')
  const [name, setName] = useState(initial?.metadata.name ?? '')
  const [email, setEmail] = useState(initial?.spec.email ?? '')
  const [displayName, setDisplayName] = useState(initial?.spec.displayName ?? '')
  const [provider, setProvider] = useState<Provider>(initial?.spec.authProvider ?? 'local')
  const [roles, setRoles] = useState<Role[]>(initial?.spec.roles ?? [])
  const [permissions, setPermissions] = useState(initial?.spec.rolePermissions ?? [])
  const [password, setPassword] = useState('')
  const [nameErr, setNameErr] = useState<string | null>(null)
  const apiErr = save.error instanceof ApiError ? save.error : null
  const back = initial ? `/users/${enc(initial.metadata.name)}` : '/users'

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    const err = initial ? null : nameError(name)
    setNameErr(err)
    if (err) return
    let saved: User
    try {
      saved = await save.mutateAsync({
        metadata: { name, resourceVersion: initial?.metadata.resourceVersion },
        spec: {
          ...initial?.spec,
          email: email.trim(),
          displayName: displayName.trim() || undefined,
          authProvider: provider,
          roles,
          rolePermissions: permissions,
        },
      })
    } catch {
      return
    }
    const savedName = saved.metadata.name
    if (!initial && provider === 'local' && password) {
      try {
        await api.put(`/api/v1/users/${enc(savedName)}/password`, { password })
      } catch (pwErr) {
        toast({ tone: 'danger', text: `Added user ${savedName}, but the password was not set: ${errorMessage(pwErr)}` })
        navigate(`/users/${enc(savedName)}`)
        return
      }
    }
    void qc.invalidateQueries({ queryKey: ['res', 'users'] })
    toast({ tone: 'ok', text: `${initial ? 'Saved' : 'Added'} user ${savedName}` })
    navigate(`/users/${enc(savedName)}`)
  }

  return (
    <>
      <PageHeader back={{ to: back, label: initial ? initial.metadata.name : 'Users' }} title={initial ? 'Edit user' : 'Add user'} />
      <PageBody>
        <form onSubmit={submit} noValidate className="flex max-w-xl flex-col gap-4">
          <Field id={`${id}-name`} label="Name" error={nameErr ?? apiErr?.field('metadata.name')} hint="The username. Lowercase letters, digits and hyphens.">
            <Input id={`${id}-name`} mono autoFocus={!initial} disabled={!!initial} value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field id={`${id}-email`} label="Email" error={apiErr?.field('email')}>
            <Input id={`${id}-email`} type="email" required value={email} onChange={(e) => setEmail(e.target.value)} />
          </Field>
          <Field id={`${id}-display`} label="Display name">
            <Input id={`${id}-display`} value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
          </Field>
          <Field
            id={`${id}-provider`}
            label="Sign-in method"
            hint={provider === 'oidc' ? 'Signs in through your identity provider, matched by email.' : 'Signs in with a password set in k12r.'}
          >
            <Select id={`${id}-provider`} value={provider} disabled={!!initial} onChange={(e) => setProvider(e.target.value as Provider)}>
              <option value="local">Password</option>
              <option value="oidc">Single sign-on</option>
            </Select>
          </Field>
          <fieldset className="flex flex-col gap-2">
            <legend className="mb-1 text-xs font-medium text-muted">Platform roles</legend>
            {roleOptions.map((r) => (
              <Checkbox
                key={r.value}
                label={r.label}
                hint={r.hint}
                checked={roles.includes(r.value)}
                onChange={(e) => setRoles(e.target.checked ? [...roles, r.value] : roles.filter((x) => x !== r.value))}
              />
            ))}
          </fieldset>
          <Field id={`${id}-perms`} label="Permissions" hint="Permissions given to this user directly. Groups can give more.">
            <TagInput
              id={`${id}-perms`}
              value={permissions}
              onChange={setPermissions}
              suggestions={(perms.data ?? []).map((p) => p.metadata.name)}
              placeholder="dev-edit"
            />
          </Field>
          {!initial && provider === 'local' && (
            <Field id={`${id}-password`} label="Initial password" hint="Optional. Without one, the user can't sign in until you set it.">
              <Input id={`${id}-password`} type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
            </Field>
          )}
          {save.isError && !apiErr?.causes.length && <ErrorBanner error={save.error} />}
          <div className="flex gap-2">
            <Button type="submit" variant="primary" disabled={save.isPending}>
              {save.isPending ? 'Saving…' : initial ? 'Save user' : 'Add user'}
            </Button>
            <Link to={back} className={buttonClass('ghost')}>Cancel</Link>
          </div>
        </form>
      </PageBody>
    </>
  )
}
```

- [ ] **Step 4: Implement the detail page and the account actions**

`web/src/features/users/SetPasswordDialog.tsx`:

```tsx
import { useMutation } from '@tanstack/react-query'
import { useId, useState, type FormEvent } from 'react'
import { api, enc } from '@/lib/api'
import { Button } from '@/ui/Button'
import { Dialog } from '@/ui/Dialog'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Field, Input } from '@/ui/Field'
import { useToast } from '@/ui/Toast'

export function SetPasswordDialog({ user, open, onOpenChange }: { user: string; open: boolean; onOpenChange: (o: boolean) => void }) {
  const id = useId()
  const toast = useToast()
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const set = useMutation({ mutationFn: () => api.put(`/api/v1/users/${enc(user)}/password`, { password }) })
  const mismatch = confirm !== '' && confirm !== password

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!password || mismatch) return
    set.mutate(undefined, {
      onSuccess: () => {
        toast({ tone: 'ok', text: `Set a new password for ${user}` })
        setPassword('')
        setConfirm('')
        onOpenChange(false)
      },
    })
  }
  return (
    <Dialog open={open} onOpenChange={onOpenChange} title={`Set a password for ${user}`} description="Their other sessions stay signed in.">
      <form onSubmit={submit} className="flex flex-col gap-3">
        <Field id={`${id}-p`} label="New password">
          <Input id={`${id}-p`} type="password" autoComplete="new-password" required value={password} onChange={(e) => setPassword(e.target.value)} />
        </Field>
        <Field id={`${id}-c`} label="Repeat the password" error={mismatch ? "The passwords don't match." : undefined}>
          <Input id={`${id}-c`} type="password" autoComplete="new-password" required value={confirm} onChange={(e) => setConfirm(e.target.value)} />
        </Field>
        {set.isError && <ErrorBanner error={set.error} />}
        <div className="flex justify-end gap-2">
          <Button onClick={() => onOpenChange(false)}>Cancel</Button>
          <Button type="submit" variant="primary" disabled={set.isPending || !password || mismatch}>
            Set password
          </Button>
        </div>
      </form>
    </Dialog>
  )
}
```

`web/src/features/users/AccountActions.tsx`:

```tsx
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router'
import { api, enc } from '@/lib/api'
import { resourceKey, useRemove, useSave } from '@/lib/resources'
import type { User } from '@/lib/types'
import { Button } from '@/ui/Button'
import { ConfirmDialog } from '@/ui/ConfirmDialog'
import { Section } from '@/ui/Section'
import { useToast } from '@/ui/Toast'
import { SetPasswordDialog } from './SetPasswordDialog'

type Action = 'password' | 'mfa' | 'sessions' | 'disable' | 'delete' | null

function Row({ title, body, children }: { title: string; body: ReactNode; children: ReactNode }) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-4 border-b border-line px-4 py-3 last:border-b-0">
      <div className="max-w-prose">
        <p className="font-medium">{title}</p>
        <p className="text-muted">{body}</p>
      </div>
      {children}
    </div>
  )
}

// AccountActions are the admin's actions on someone else's account.
export function AccountActions({ user, self }: { user: User; self: boolean }) {
  const name = user.metadata.name
  const [open, setOpen] = useState<Action>(null)
  const qc = useQueryClient()
  const toast = useToast()
  const navigate = useNavigate()
  const save = useSave<User>('users')
  const remove = useRemove('users')
  const refresh = () => qc.invalidateQueries({ queryKey: resourceKey('users', name) })
  const resetMFA = useMutation({ mutationFn: () => api.del(`/api/v1/users/${enc(name)}/mfa`), onSuccess: refresh })
  const signOut = useMutation({ mutationFn: () => api.del(`/api/v1/users/${enc(name)}/sessions`) })
  const disabled = !!user.spec.disabled
  const close = (o: boolean) => !o && setOpen(null)

  return (
    <Section title="Account">
      <div className="border border-line bg-surface">
        {user.spec.authProvider !== 'oidc' && (
          <Row title="Password" body="Set a new password, for example when the user forgot theirs.">
            <Button onClick={() => setOpen('password')}>Set password</Button>
          </Row>
        )}
        {user.status?.mfaEnabled && (
          <Row title="Two-factor authentication" body="Turn it off when the user lost their authenticator. If it is required, they set it up again at the next sign-in.">
            <Button onClick={() => setOpen('mfa')}>Reset two-factor</Button>
          </Row>
        )}
        <Row title="Sessions" body="Sign the user out of the console everywhere. Issued kubectl certificates keep working until they expire.">
          <Button onClick={() => setOpen('sessions')}>Sign out everywhere</Button>
        </Row>
        {!self && (
          <Row
            title={disabled ? 'Account disabled' : 'Disable account'}
            body={disabled ? 'The user cannot sign in or use kubectl.' : 'Blocks sign-in and kubectl access right away, and keeps the user for later.'}
          >
            <Button variant={disabled ? 'secondary' : 'danger'} onClick={() => setOpen('disable')}>
              {disabled ? 'Enable user' : 'Disable user'}
            </Button>
          </Row>
        )}
        {!self && (
          <Row title="Delete account" body="Removes the user and every permission given to them directly.">
            <Button variant="danger" onClick={() => setOpen('delete')}>Delete user</Button>
          </Row>
        )}
      </div>

      <SetPasswordDialog user={name} open={open === 'password'} onOpenChange={close} />
      <ConfirmDialog
        open={open === 'mfa'}
        onOpenChange={close}
        title={`Reset two-factor for ${name}`}
        body="Their authenticator stops working for k12r."
        actionLabel="Reset two-factor"
        onConfirm={async () => {
          await resetMFA.mutateAsync()
          toast({ tone: 'ok', text: `Reset two-factor for ${name}` })
        }}
      />
      <ConfirmDialog
        open={open === 'sessions'}
        onOpenChange={close}
        title={`Sign ${name} out everywhere`}
        body="Every console session of this user ends now."
        actionLabel="Sign out everywhere"
        onConfirm={async () => {
          await signOut.mutateAsync()
          toast({ tone: 'ok', text: `Signed ${name} out everywhere` })
        }}
      />
      <ConfirmDialog
        open={open === 'disable'}
        onOpenChange={close}
        title={`${disabled ? 'Enable' : 'Disable'} ${name}`}
        body={disabled ? 'The user can sign in again.' : 'The user is signed out and cannot sign in or use kubectl until enabled again.'}
        actionLabel={disabled ? 'Enable user' : 'Disable user'}
        onConfirm={async () => {
          await save.mutateAsync({ metadata: { name, resourceVersion: user.metadata.resourceVersion }, spec: { ...user.spec, disabled: !disabled } })
          toast({ tone: 'ok', text: `${disabled ? 'Enabled' : 'Disabled'} user ${name}` })
        }}
      />
      <ConfirmDialog
        open={open === 'delete'}
        onOpenChange={close}
        title={`Delete user ${name}`}
        body="The user loses all access right away. Audit events about them are kept."
        confirmText={name}
        actionLabel="Delete user"
        onConfirm={async () => {
          await remove.mutateAsync(name)
          toast({ tone: 'ok', text: `Deleted user ${name}` })
          navigate('/users', { replace: true })
        }}
      />
    </Section>
  )
}
```

`web/src/features/users/UserDetailPage.tsx`:

```tsx
import type { ReactNode } from 'react'
import { Link, useParams } from 'react-router'
import { enc } from '@/lib/api'
import { isAdmin, useCurrentUser } from '@/lib/auth'
import { useObject } from '@/lib/resources'
import { formatRelative, formatTimestamp } from '@/lib/time'
import type { User } from '@/lib/types'
import { AccessPath, grantPath } from '@/ui/AccessPath'
import { buttonClass } from '@/ui/Button'
import { DataTable } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Properties, Section } from '@/ui/Section'
import { StatusBadge, Tag } from '@/ui/Status'
import { AccountActions } from './AccountActions'
import { providerLabel } from './UsersPage'

export function UserDetailPage() {
  const { name = '' } = useParams()
  const me = useCurrentUser()
  const user = useObject<User>('users', name)
  if (user.isPending) return <Loading />
  if (user.isError) return <PageBody><ErrorBanner error={user.error} onRetry={() => void user.refetch()} /></PageBody>
  const u = user.data
  const st = u.status ?? {}

  return (
    <>
      <PageHeader
        back={{ to: '/users', label: 'Users' }}
        title={<span className="font-mono">{u.metadata.name}</span>}
        context={
          <span className="flex flex-wrap items-center gap-3">
            <span>{u.spec.displayName ? `${u.spec.displayName} · ${u.spec.email}` : u.spec.email}</span>
            {u.spec.disabled ? <StatusBadge tone="idle">Disabled</StatusBadge> : <StatusBadge tone="ok">Active</StatusBadge>}
          </span>
        }
        actions={isAdmin(me) && <Link to={`/users/${enc(name)}/edit`} className={buttonClass()}>Edit</Link>}
      />
      <PageBody>
        <Properties
          items={[
            ['Sign-in', providerLabel(u.spec.authProvider)],
            ['Two-factor', st.mfaEnabled ? <StatusBadge tone="ok">On</StatusBadge> : <StatusBadge tone="idle">Off</StatusBadge>],
            ['Roles', u.spec.roles?.length ? <span className="flex gap-1">{u.spec.roles.map((r) => <Tag key={r}>{r}</Tag>)}</span> : 'None'],
            [
              'Groups',
              st.groups?.length ? (
                <span className="flex flex-wrap gap-2">
                  {st.groups.map((g) => (
                    <Link key={g} to={`/groups/${enc(g)}`} className="font-mono text-accent hover:underline">{g}</Link>
                  ))}
                </span>
              ) : 'None',
            ],
            ...(st.idpGroups?.length ? ([['Identity provider groups', <span className="flex flex-wrap gap-1">{st.idpGroups.map((g) => <Tag key={g}>{g}</Tag>)}</span>]] as [string, ReactNode][]) : []),
            ['Last sign-in', <time title={formatTimestamp(st.lastLogin)}>{formatRelative(st.lastLogin)}</time>],
          ]}
        />
        <Section title="Effective permissions" description="Everything this user can do in the clusters, and where it comes from.">
          <DataTable
            caption="Effective permissions"
            columns={[
              { key: 'path', header: 'Access', cell: (p) => <AccessPath segments={grantPath(p)} /> },
              { key: 'expires', header: 'Expires', cell: (p) => (p.expiresAt ? formatRelative(p.expiresAt) : 'Never') },
            ]}
            rows={st.effectivePermissions ?? []}
            rowKey={(p) => `${p.cluster}/${p.rolePermission}/${p.source}`}
            empty={<EmptyState title="No access to any cluster" body="Give this user a permission, or add them to a group that has one." />}
          />
        </Section>
        {isAdmin(me) && <AccountActions user={u} self={me.username === u.metadata.name} />}
      </PageBody>
    </>
  )
}
```

- [ ] **Step 5: Add the routes**

Em `web/src/app/router.tsx`, acrescente a `appRoutes` antes de `*`:

```tsx
  { path: 'users', element: <RequireRole role="reader"><UsersPage /></RequireRole> },
  { path: 'users/new', element: <RequireRole role="admin"><UserFormPage /></RequireRole> },
  { path: 'users/:name', element: <RequireRole role="reader"><UserDetailPage /></RequireRole> },
  { path: 'users/:name/edit', element: <RequireRole role="admin"><UserFormPage /></RequireRole> },
```

- [ ] **Step 6: Run the tests and the typecheck**

Run: `cd web && yarn typecheck && yarn test; cd ..`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add web/src
git commit -m "feat(web): manage users and explain their effective permissions

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 10: Groups

**Files:**
- Create em `web/src/features/groups/`: `GroupsPage.tsx`, `GroupDetailPage.tsx`, `GroupFormPage.tsx`
- Test: `web/src/features/groups/Groups.test.tsx`
- Modify: `web/src/app/router.tsx`

**Interfaces:**
- Consumes: Tasks 3 e 4 (`useList`, `useObject`, `useSave`, `useRemove`, `nameError`, `TagInput`, `ConfirmDialog`, `DataTable`, …).
- Produces:
  - `/groups` (reader)
  - `/groups/new` (admin)
  - `/groups/:name` (reader)
  - `/groups/:name/edit` (admin)

- [ ] **Step 1: Write the failing tests**

`web/src/features/groups/Groups.test.tsx`:

```tsx
import { screen } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { admin, viewer } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { GroupDetailPage } from './GroupDetailPage'
import { GroupFormPage } from './GroupFormPage'

const routes = [
  { path: '/groups/new', element: <RequireAuth><GroupFormPage /></RequireAuth> },
  { path: '/groups/:name', element: <RequireAuth><GroupDetailPage /></RequireAuth> },
]

test('creates a group from members, IdP groups and permissions', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/users': { items: [{ metadata: { name: 'alice' }, spec: { email: 'alice@acme.com' } }] },
    'GET /api/v1/rolepermissions': { items: [] },
    'POST /api/v1/groups': (body: unknown) => reply(201, { ...(body as object), metadata: { name: 'devs', resourceVersion: '1' } }),
    'GET /api/v1/groups/devs': { metadata: { name: 'devs', resourceVersion: '1' }, spec: { members: ['alice'] } },
  })
  const { user, router } = renderRoutes(routes, '/groups/new')
  await user.type(await screen.findByLabelText('Name'), 'devs')
  await user.type(screen.getByLabelText('Members'), 'alice{Enter}')
  await user.type(screen.getByLabelText('Identity provider groups'), 'acme:eng{Enter}')
  await user.type(screen.getByLabelText('Permissions'), 'dev-edit{Enter}')
  await user.click(screen.getByRole('button', { name: 'Add group' }))

  await screen.findByRole('link', { name: 'alice' })
  expect(router.state.location.pathname).toBe('/groups/devs')
  expect(calls.find((c) => c.method === 'POST')!.body).toEqual({
    metadata: { name: 'devs' },
    spec: { members: ['alice'], oidcGroups: ['acme:eng'], rolePermissions: ['dev-edit'] },
  })
})

test('viewers read a group without admin actions', async () => {
  mockApi({
    'GET /api/v1/me': viewer,
    'GET /api/v1/groups/devs': { metadata: { name: 'devs', resourceVersion: '1' }, spec: { displayName: 'Developers', members: ['alice'], rolePermissions: ['dev-edit'] } },
  })
  renderRoutes(routes, '/groups/devs')
  expect(await screen.findByText('Developers')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'dev-edit' })).toHaveAttribute('href', '/permissions/dev-edit')
  expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument()
})
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd web && yarn test src/features/groups; cd ..`
Expected: FAIL — `Failed to resolve import "./GroupDetailPage"`.

- [ ] **Step 3: Implement the group pages**

`web/src/features/groups/GroupsPage.tsx`:

```tsx
import { Link } from 'react-router'
import { enc } from '@/lib/api'
import { isAdmin, useCurrentUser } from '@/lib/auth'
import { useList } from '@/lib/resources'
import type { Group } from '@/lib/types'
import { buttonClass } from '@/ui/Button'
import { DataTable } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Tag } from '@/ui/Status'

const tags = (xs?: string[]) =>
  xs?.length ? <span className="flex flex-wrap gap-1">{xs.map((x) => <Tag key={x}>{x}</Tag>)}</span> : <span className="text-muted">—</span>

export function GroupsPage() {
  const me = useCurrentUser()
  const groups = useList<Group>('groups')
  return (
    <>
      <PageHeader
        title="Groups"
        context="Groups give permissions to many users at once, including users from your identity provider."
        actions={isAdmin(me) && <Link to="/groups/new" className={buttonClass('primary')}>Add group</Link>}
      />
      <PageBody>
        {groups.isPending && <Loading />}
        {groups.isError && <ErrorBanner error={groups.error} onRetry={() => void groups.refetch()} />}
        {groups.data && (
          <DataTable
            caption="Groups"
            columns={[
              {
                key: 'name',
                header: 'Group',
                cell: (g) => (
                  <span className="flex flex-col leading-tight">
                    <span className="font-mono">{g.metadata.name}</span>
                    {g.spec.displayName && <span className="text-xs text-muted">{g.spec.displayName}</span>}
                  </span>
                ),
              },
              { key: 'members', header: 'Members', cell: (g) => g.spec.members?.length ?? 0 },
              { key: 'idp', header: 'Identity provider groups', cell: (g) => tags(g.spec.oidcGroups) },
              { key: 'perms', header: 'Permissions', cell: (g) => tags(g.spec.rolePermissions) },
            ]}
            rows={groups.data}
            rowKey={(g) => g.metadata.name}
            rowHref={(g) => `/groups/${enc(g.metadata.name)}`}
            empty={<EmptyState title="No groups yet" body="Create a group to give the same permissions to several people." />}
          />
        )}
      </PageBody>
    </>
  )
}
```

`web/src/features/groups/GroupFormPage.tsx`:

```tsx
import { useId, useState, type FormEvent } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { ApiError, enc } from '@/lib/api'
import { nameError } from '@/lib/names'
import { useList, useObject, useSave } from '@/lib/resources'
import type { Group, RolePermission, User } from '@/lib/types'
import { Button, buttonClass } from '@/ui/Button'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Field, Input } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { TagInput } from '@/ui/TagInput'
import { useToast } from '@/ui/Toast'

export function GroupFormPage() {
  const { name } = useParams()
  const existing = useObject<Group>('groups', name ?? '', name !== undefined)
  if (name !== undefined && existing.isPending) return <Loading />
  if (existing.isError) return <PageBody><ErrorBanner error={existing.error} /></PageBody>
  return <GroupForm key={existing.data?.metadata.resourceVersion ?? 'new'} initial={existing.data} />
}

const orUndefined = (xs: string[]) => (xs.length ? xs : undefined)

function GroupForm({ initial }: { initial?: Group }) {
  const id = useId()
  const navigate = useNavigate()
  const toast = useToast()
  const save = useSave<Group>('groups')
  const users = useList<User>('users')
  const perms = useList<RolePermission>('rolepermissions')
  const [name, setName] = useState(initial?.metadata.name ?? '')
  const [displayName, setDisplayName] = useState(initial?.spec.displayName ?? '')
  const [members, setMembers] = useState(initial?.spec.members ?? [])
  const [oidcGroups, setOidcGroups] = useState(initial?.spec.oidcGroups ?? [])
  const [permissions, setPermissions] = useState(initial?.spec.rolePermissions ?? [])
  const [nameErr, setNameErr] = useState<string | null>(null)
  const apiErr = save.error instanceof ApiError ? save.error : null
  const back = initial ? `/groups/${enc(initial.metadata.name)}` : '/groups'

  const submit = (e: FormEvent) => {
    e.preventDefault()
    const err = initial ? null : nameError(name)
    setNameErr(err)
    if (err) return
    save
      .mutateAsync({
        metadata: { name, resourceVersion: initial?.metadata.resourceVersion },
        spec: {
          displayName: displayName.trim() || undefined,
          members: orUndefined(members),
          oidcGroups: orUndefined(oidcGroups),
          rolePermissions: orUndefined(permissions),
        },
      })
      .then((saved) => {
        toast({ tone: 'ok', text: `${initial ? 'Saved' : 'Added'} group ${saved.metadata.name}` })
        navigate(`/groups/${enc(saved.metadata.name)}`)
      }, () => undefined)
  }

  return (
    <>
      <PageHeader back={{ to: back, label: initial ? initial.metadata.name : 'Groups' }} title={initial ? 'Edit group' : 'Add group'} />
      <PageBody>
        <form onSubmit={submit} noValidate className="flex max-w-xl flex-col gap-4">
          <Field id={`${id}-name`} label="Name" error={nameErr ?? apiErr?.field('metadata.name')}>
            <Input id={`${id}-name`} mono autoFocus={!initial} disabled={!!initial} value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field id={`${id}-display`} label="Display name">
            <Input id={`${id}-display`} value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
          </Field>
          <Field id={`${id}-members`} label="Members" hint="k12r usernames.">
            <TagInput id={`${id}-members`} value={members} onChange={setMembers} suggestions={(users.data ?? []).map((u) => u.metadata.name)} />
          </Field>
          <Field id={`${id}-idp`} label="Identity provider groups" hint="Users signing in with single sign-on join this group when their identity provider puts them in one of these groups.">
            <TagInput id={`${id}-idp`} value={oidcGroups} onChange={setOidcGroups} placeholder="acme:eng" />
          </Field>
          <Field id={`${id}-perms`} label="Permissions">
            <TagInput id={`${id}-perms`} value={permissions} onChange={setPermissions} suggestions={(perms.data ?? []).map((p) => p.metadata.name)} />
          </Field>
          {save.isError && !apiErr?.causes.length && <ErrorBanner error={save.error} />}
          <div className="flex gap-2">
            <Button type="submit" variant="primary" disabled={save.isPending}>
              {save.isPending ? 'Saving…' : initial ? 'Save group' : 'Add group'}
            </Button>
            <Link to={back} className={buttonClass('ghost')}>Cancel</Link>
          </div>
        </form>
      </PageBody>
    </>
  )
}
```

`web/src/features/groups/GroupDetailPage.tsx`:

```tsx
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { enc } from '@/lib/api'
import { isAdmin, useCurrentUser } from '@/lib/auth'
import { useObject, useRemove } from '@/lib/resources'
import type { Group } from '@/lib/types'
import { Button, buttonClass } from '@/ui/Button'
import { ConfirmDialog } from '@/ui/ConfirmDialog'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Properties } from '@/ui/Section'
import { Tag } from '@/ui/Status'
import { useToast } from '@/ui/Toast'

const links = (xs: string[] | undefined, base: string) =>
  xs?.length ? (
    <span className="flex flex-wrap gap-x-3 gap-y-1">
      {xs.map((x) => (
        <Link key={x} to={`${base}/${enc(x)}`} className="font-mono text-accent hover:underline">{x}</Link>
      ))}
    </span>
  ) : (
    'None'
  )

export function GroupDetailPage() {
  const { name = '' } = useParams()
  const me = useCurrentUser()
  const group = useObject<Group>('groups', name)
  const remove = useRemove('groups')
  const [deleting, setDeleting] = useState(false)
  const navigate = useNavigate()
  const toast = useToast()
  if (group.isPending) return <Loading />
  if (group.isError) return <PageBody><ErrorBanner error={group.error} onRetry={() => void group.refetch()} /></PageBody>
  const g = group.data

  return (
    <>
      <PageHeader
        back={{ to: '/groups', label: 'Groups' }}
        title={<span className="font-mono">{g.metadata.name}</span>}
        context={g.spec.displayName}
        actions={
          isAdmin(me) && (
            <>
              <Link to={`/groups/${enc(name)}/edit`} className={buttonClass()}>Edit</Link>
              <Button variant="danger" onClick={() => setDeleting(true)}>Delete</Button>
            </>
          )
        }
      />
      <PageBody>
        <Properties
          items={[
            ['Members', links(g.spec.members, '/users')],
            ['Identity provider groups', g.spec.oidcGroups?.length ? <span className="flex flex-wrap gap-1">{g.spec.oidcGroups.map((x) => <Tag key={x}>{x}</Tag>)}</span> : 'None'],
            ['Permissions', links(g.spec.rolePermissions, '/permissions')],
          ]}
        />
      </PageBody>
      <ConfirmDialog
        open={deleting}
        onOpenChange={setDeleting}
        title={`Delete group ${name}`}
        body="Members lose the permissions they get through this group. The users themselves are kept."
        confirmText={name}
        actionLabel="Delete group"
        onConfirm={async () => {
          await remove.mutateAsync(name)
          toast({ tone: 'ok', text: `Deleted group ${name}` })
          navigate('/groups', { replace: true })
        }}
      />
    </>
  )
}
```

- [ ] **Step 4: Add the routes**

Em `web/src/app/router.tsx`, acrescente a `appRoutes` antes de `*`:

```tsx
  { path: 'groups', element: <RequireRole role="reader"><GroupsPage /></RequireRole> },
  { path: 'groups/new', element: <RequireRole role="admin"><GroupFormPage /></RequireRole> },
  { path: 'groups/:name', element: <RequireRole role="reader"><GroupDetailPage /></RequireRole> },
  { path: 'groups/:name/edit', element: <RequireRole role="admin"><GroupFormPage /></RequireRole> },
```

- [ ] **Step 5: Run the tests and the typecheck**

Run: `cd web && yarn typecheck && yarn test; cd ..`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add web/src
git commit -m "feat(web): manage groups

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 11: Permissions — editor estruturado e preview

**Files:**
- Create em `web/src/features/permissions/`: `rules.ts`, `rules.test.ts`, `RulesEditor.tsx`, `PreviewResult.tsx`, `PermissionsPage.tsx`, `PermissionDetailPage.tsx`, `PermissionFormPage.tsx`
- Test: `web/src/features/permissions/Permissions.test.tsx`
- Modify: `web/src/app/router.tsx`

**Interfaces:**
- Consumes:
  - Task 3: `api`, `ApiError`, `enc`, tipos `RolePermission`, `RolePermissionSpec`, `PolicyRule`, `RolePermissionPreview`
  - Task 4: UI, `useClusters`, `useList`, `useObject`, `useSave`, `useRemove`, `nameError`
  - Task 8: `labelError`, `parseLabels`, `labelTags`
- Produces:
  - `rules.ts`:
    - `RuleDraft`, `PermissionForm`, `VERBS`, `verbPresets`, `clusterRoles`, `commonResources`
    - `emptyRule()`, `emptyForm()`, `fromSpec(name, spec): PermissionForm`, `toSpec(form, base?): RolePermissionSpec`
    - `validateForm(form, { creating }): FormErrors`, com chaves `name`, `clusters`, `namespaces`, `clusterRoleRef` e `rules.<i>`
    - `ruleSummary(rule: PolicyRule): string`
  - `<RulesEditor rules onChange errors/>`
  - `<PreviewResult preview/>` e `usePreview()`: mutation de `POST /api/v1/rolepermissions/preview`
  - Rotas:
    - `/permissions` (reader)
    - `/permissions/new` (admin)
    - `/permissions/:name` (reader)
    - `/permissions/:name/edit` (admin)

- [ ] **Step 1: Write the failing tests for the rules model**

`web/src/features/permissions/rules.test.ts`:

```ts
import type { RolePermissionSpec } from '@/lib/types'
import { emptyForm, fromSpec, ruleSummary, toSpec, validateForm } from './rules'

const full: RolePermissionSpec = {
  description: 'Edit team-a',
  clusters: { names: ['dev'], selector: { matchLabels: { env: 'dev' }, matchExpressions: [{ key: 'tier', operator: 'Exists' }] } },
  namespaces: ['team-a'],
  rules: [{ apiGroups: [''], resources: ['pods'], verbs: ['get', 'list'] }, { apiGroups: ['apps'], resources: ['deployments'], verbs: ['*'], resourceNames: ['web'] }],
  requestable: true,
  maxRequestDuration: '4h0m0s',
  approvers: { groups: ['leads'] },
}

test('a spec survives a trip through the form, including fields the form does not edit', () => {
  const form = fromSpec('team-a-edit', full)
  expect(form.rules[0]!.apiGroups).toEqual(['core'])
  expect(form.selectorLabels).toEqual(['env=dev'])
  expect(toSpec(form, full)).toEqual(full)
})

test('toSpec sets exactly one of clusterRoleRef and rules', () => {
  const form = { ...fromSpec('x', full), grantMode: 'clusterRole' as const, clusterRoleRef: 'view' }
  const spec = toSpec(form, full)
  expect(spec.clusterRoleRef).toBe('view')
  expect(spec).not.toHaveProperty('rules')

  const back = toSpec({ ...form, grantMode: 'rules' }, spec)
  expect(back).not.toHaveProperty('clusterRoleRef')
  expect(back.rules).toHaveLength(2)
})

test('toSpec writes cluster-wide access as ["*"] and drops empty selections', () => {
  const spec = toSpec({ ...emptyForm(), clusterNames: ['dev'], allNamespaces: true, clusterRoleRef: 'view' })
  expect(spec).toEqual({ clusters: { names: ['dev'] }, namespaces: ['*'], clusterRoleRef: 'view' })
})

test('validateForm points at what is missing', () => {
  const errors = validateForm({ ...emptyForm(), grantMode: 'rules', clusterRoleRef: '', rules: [{ apiGroups: ['core'], resources: [], verbs: [], resourceNames: [] }] }, { creating: true })
  expect(Object.keys(errors).sort()).toEqual(['clusters', 'name', 'namespaces', 'rules.0'])
  expect(errors['rules.0']).toBe('Choose at least one verb.')
  expect(validateForm({ ...emptyForm(), name: 'ok', clusterNames: ['dev'], namespaces: ['a'], clusterRoleRef: '' }, { creating: true })).toEqual({
    clusterRoleRef: 'Enter the name of a ClusterRole that exists in the target clusters.',
  })
})

test('ruleSummary reads like a sentence', () => {
  expect(ruleSummary({ apiGroups: [''], resources: ['pods', 'services'], verbs: ['get', 'list'] })).toBe('get, list on pods, services')
  expect(ruleSummary({ apiGroups: ['apps'], resources: ['deployments'], verbs: ['*'], resourceNames: ['web'] })).toBe(
    'all verbs on deployments (apps) named web',
  )
})
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd web && yarn test src/features/permissions/rules.test.ts; cd ..`
Expected: FAIL — `Failed to resolve import "./rules"`.

- [ ] **Step 3: Implement the rules model**

`web/src/features/permissions/rules.ts`:

```ts
import { labelTags, parseLabels } from '@/lib/labels'
import { nameError } from '@/lib/names'
import type { LabelSelector, PolicyRule, RolePermissionSpec } from '@/lib/types'

// In the form the core API group "" is written "core", so it can be a tag.
export interface RuleDraft {
  apiGroups: string[]
  resources: string[]
  verbs: string[]
  resourceNames: string[]
}

export interface PermissionForm {
  name: string
  description: string
  clusterNames: string[]
  selectorLabels: string[]
  allNamespaces: boolean
  namespaces: string[]
  grantMode: 'clusterRole' | 'rules'
  clusterRoleRef: string
  rules: RuleDraft[]
}

export type FormErrors = Partial<Record<string, string>>

export const VERBS = ['get', 'list', 'watch', 'create', 'update', 'patch', 'delete', 'deletecollection'] as const
export const verbPresets = {
  read: ['get', 'list', 'watch'],
  write: ['get', 'list', 'watch', 'create', 'update', 'patch', 'delete'],
  all: ['*'],
}
export const clusterRoles = ['view', 'edit', 'admin', 'cluster-admin']
export const commonResources = [
  'pods', 'pods/log', 'pods/exec', 'pods/portforward', 'services', 'endpoints', 'configmaps', 'secrets', 'events',
  'persistentvolumeclaims', 'deployments', 'statefulsets', 'daemonsets', 'replicasets', 'jobs', 'cronjobs',
  'ingresses', 'networkpolicies', 'horizontalpodautoscalers', 'namespaces', 'nodes', '*',
]

export const emptyRule = (): RuleDraft => ({ apiGroups: ['core'], resources: [], verbs: [...verbPresets.read], resourceNames: [] })

export const emptyForm = (): PermissionForm => ({
  name: '',
  description: '',
  clusterNames: [],
  selectorLabels: [],
  allNamespaces: false,
  namespaces: [],
  grantMode: 'clusterRole',
  clusterRoleRef: 'view',
  rules: [emptyRule()],
})

const toDraftGroup = (g: string) => (g === '' ? 'core' : g)
const toSpecGroup = (g: string) => (g === 'core' ? '' : g)

export function fromSpec(name: string, spec: RolePermissionSpec): PermissionForm {
  const all = spec.namespaces.length === 1 && spec.namespaces[0] === '*'
  const rules = spec.rules ?? []
  return {
    name,
    description: spec.description ?? '',
    clusterNames: spec.clusters.names ?? [],
    selectorLabels: labelTags(spec.clusters.selector?.matchLabels),
    allNamespaces: all,
    namespaces: all ? [] : spec.namespaces,
    grantMode: rules.length ? 'rules' : 'clusterRole',
    clusterRoleRef: spec.clusterRoleRef ?? '',
    rules: rules.length
      ? rules.map((r) => ({
          apiGroups: (r.apiGroups ?? ['']).map(toDraftGroup),
          resources: r.resources ?? [],
          verbs: r.verbs,
          resourceNames: r.resourceNames ?? [],
        }))
      : [emptyRule()],
  }
}

function toRule(r: RuleDraft): PolicyRule {
  return {
    apiGroups: (r.apiGroups.length ? r.apiGroups : ['core']).map(toSpecGroup),
    resources: r.resources,
    verbs: r.verbs,
    ...(r.resourceNames.length ? { resourceNames: r.resourceNames } : {}),
  }
}

// toSpec builds the spec from the form. Fields the form does not edit
// (access requests, approvers, selector expressions) are kept from base.
export function toSpec(f: PermissionForm, base?: RolePermissionSpec): RolePermissionSpec {
  const expressions = base?.clusters.selector?.matchExpressions ?? []
  const selector: LabelSelector = {
    ...(f.selectorLabels.length ? { matchLabels: parseLabels(f.selectorLabels) } : {}),
    ...(expressions.length ? { matchExpressions: expressions } : {}),
  }
  const spec: RolePermissionSpec = {
    ...base,
    clusters: {
      ...(f.clusterNames.length ? { names: f.clusterNames } : {}),
      ...(Object.keys(selector).length ? { selector } : {}),
    },
    namespaces: f.allNamespaces ? ['*'] : f.namespaces,
  }
  const description = f.description.trim()
  if (description) spec.description = description
  else delete spec.description
  if (f.grantMode === 'clusterRole') {
    spec.clusterRoleRef = f.clusterRoleRef.trim()
    delete spec.rules
  } else {
    spec.rules = f.rules.map(toRule)
    delete spec.clusterRoleRef
  }
  return spec
}

export function validateForm(f: PermissionForm, { creating }: { creating: boolean }): FormErrors {
  const errors: FormErrors = {}
  if (creating) {
    const err = nameError(f.name)
    if (err) errors.name = err
  }
  if (!f.clusterNames.length && !f.selectorLabels.length) errors.clusters = 'Choose clusters by name, by label, or both.'
  if (!f.allNamespaces && !f.namespaces.length) errors.namespaces = 'Add at least one namespace, or choose all namespaces.'
  if (f.grantMode === 'clusterRole' && !f.clusterRoleRef.trim()) {
    errors.clusterRoleRef = 'Enter the name of a ClusterRole that exists in the target clusters.'
  }
  if (f.grantMode === 'rules') {
    f.rules.forEach((r, i) => {
      if (!r.verbs.length) errors[`rules.${i}`] = 'Choose at least one verb.'
      else if (!r.resources.length) errors[`rules.${i}`] = 'Add at least one resource, or * for all.'
    })
  }
  return errors
}

export function ruleSummary(r: PolicyRule): string {
  const verbs = r.verbs.includes('*') ? 'all verbs' : r.verbs.join(', ')
  const groups = (r.apiGroups ?? ['']).filter((g) => g !== '')
  let out = `${verbs} on ${(r.resources ?? []).join(', ')}`
  if (groups.length) out += ` (${groups.join(', ')})`
  if (r.resourceNames?.length) out += ` named ${r.resourceNames.join(', ')}`
  return out
}
```

- [ ] **Step 4: Run the rules tests**

Run: `cd web && yarn test src/features/permissions/rules.test.ts; cd ..`
Expected: PASS.

- [ ] **Step 5: Write the failing page tests**

`web/src/features/permissions/Permissions.test.tsx`:

```tsx
import { screen, within } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { admin, clusters } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { PermissionDetailPage } from './PermissionDetailPage'
import { PermissionFormPage } from './PermissionFormPage'

const routes = [
  { path: '/permissions/new', element: <RequireAuth><PermissionFormPage /></RequireAuth> },
  { path: '/permissions/:name', element: <RequireAuth><PermissionDetailPage /></RequireAuth> },
]

const preview = {
  matchedClusters: ['dev'],
  grants: [{ user: 'alice', cluster: 'dev', rolePermission: 'dev-view', source: 'group:devs' }],
  objects: {
    dev: [{ apiVersion: 'rbac.authorization.k8s.io/v1', kind: 'RoleBinding', metadata: { name: 'k12r:dev-view', namespace: 'team-a' } }],
  },
}

function api() {
  return mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/clusters': { items: clusters },
    'POST /api/v1/rolepermissions/preview': preview,
    'POST /api/v1/rolepermissions': (body: unknown) => reply(201, { ...(body as object), metadata: { name: 'dev-view', resourceVersion: '1' } }),
    // The detail page opened after saving refetches the object.
    'GET /api/v1/rolepermissions/dev-view': {
      metadata: { name: 'dev-view', resourceVersion: '1' },
      spec: { clusters: { names: ['dev'] }, namespaces: ['team-a'], clusterRoleRef: 'view' },
    },
  })
}

test('creates a permission that reuses a ClusterRole, after previewing it', async () => {
  const { calls } = api()
  const { user, router } = renderRoutes(routes, '/permissions/new')
  await user.type(await screen.findByLabelText('Name'), 'dev-view')
  await user.type(screen.getByLabelText('Clusters by name'), 'dev{Enter}')
  await user.type(screen.getByLabelText('Namespaces'), 'team-a{Enter}')
  await user.click(screen.getByRole('button', { name: 'Preview' }))

  const result = await screen.findByRole('region', { name: 'Preview' })
  expect(within(result).getByText(/kind: RoleBinding/)).toBeInTheDocument()
  expect(within(result).getByRole('row', { name: /alice/ })).toHaveTextContent(/group devs.*permission dev-view.*cluster dev/)
  expect(calls.find((c) => c.path === '/api/v1/rolepermissions/preview')!.body).toEqual({
    metadata: { name: 'dev-view' },
    spec: { clusters: { names: ['dev'] }, namespaces: ['team-a'], clusterRoleRef: 'view' },
  })

  await user.click(screen.getByRole('button', { name: 'Create permission' }))
  await screen.findByRole('heading', { name: 'dev-view' })
  expect(router.state.location.pathname).toBe('/permissions/dev-view')
})

test('builds inline rules', async () => {
  const { calls } = api()
  const { user } = renderRoutes(routes, '/permissions/new')
  await user.type(await screen.findByLabelText('Name'), 'pod-reader')
  await user.type(screen.getByLabelText('Clusters by label'), 'env=dev{Enter}')
  await user.click(screen.getByLabelText(/^All namespaces/))
  await user.click(screen.getByLabelText('Custom rules'))
  await user.type(screen.getByLabelText('Resources'), 'pods,pods/log{Enter}')
  await user.click(screen.getByRole('button', { name: 'Read only' }))
  await user.click(screen.getByRole('button', { name: 'Create permission' }))

  await screen.findByRole('heading', { name: 'dev-view' })
  expect(calls.find((c) => c.path === '/api/v1/rolepermissions')!.body).toEqual({
    metadata: { name: 'pod-reader' },
    spec: {
      clusters: { selector: { matchLabels: { env: 'dev' } } },
      namespaces: ['*'],
      rules: [{ apiGroups: [''], resources: ['pods', 'pods/log'], verbs: ['get', 'list', 'watch'] }],
    },
  })
})

test('refuses to submit an incomplete permission', async () => {
  const { calls } = api()
  const { user } = renderRoutes(routes, '/permissions/new')
  await user.type(await screen.findByLabelText('Name'), 'half')
  await user.click(screen.getByRole('button', { name: 'Create permission' }))
  expect(screen.getByText('Choose clusters by name, by label, or both.')).toBeInTheDocument()
  expect(calls.some((c) => c.path === '/api/v1/rolepermissions')).toBe(false)
})
```

(No segundo teste o detalhe que abre depois do POST mostra `dev-view`, porque o mock responde sempre com esse nome; o que importa é o corpo enviado.)

- [ ] **Step 6: Run the page tests to verify they fail**

Run: `cd web && yarn test src/features/permissions/Permissions.test.tsx; cd ..`
Expected: FAIL — `Failed to resolve import "./PermissionDetailPage"`.

- [ ] **Step 7: Implement the rules editor and the preview**

`web/src/features/permissions/RulesEditor.tsx`:

```tsx
import { Plus, Trash2 } from 'lucide-react'
import { useId } from 'react'
import { Button } from '@/ui/Button'
import { Field } from '@/ui/Field'
import { TagInput } from '@/ui/TagInput'
import { commonResources, emptyRule, verbPresets, VERBS, type FormErrors, type RuleDraft } from './rules'

function RuleCard({ index, rule, onChange, onRemove, error }: {
  index: number
  rule: RuleDraft
  onChange: (r: RuleDraft) => void
  onRemove?: () => void
  error?: string
}) {
  const id = useId()
  const all = rule.verbs.includes('*')
  const toggle = (verb: string, on: boolean) =>
    onChange({ ...rule, verbs: on ? [...rule.verbs, verb] : rule.verbs.filter((v) => v !== verb) })
  return (
    <fieldset className="flex flex-col gap-3 border border-line bg-surface p-4">
      <legend className="px-1 text-xs font-medium text-muted">Rule {index + 1}</legend>
      <Field id={`${id}-res`} label="Resources" hint="Plural names, such as pods or deployments. Subresources: pods/log.">
        <TagInput id={`${id}-res`} value={rule.resources} onChange={(resources) => onChange({ ...rule, resources })} suggestions={commonResources} />
      </Field>
      <Field id={`${id}-groups`} label="API groups" hint="core for pods, services and configmaps; apps for deployments; * for all.">
        <TagInput id={`${id}-groups`} value={rule.apiGroups} onChange={(apiGroups) => onChange({ ...rule, apiGroups })} />
      </Field>
      <div className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs font-medium text-muted">Verbs</span>
          <Button size="sm" onClick={() => onChange({ ...rule, verbs: [...verbPresets.read] })}>Read only</Button>
          <Button size="sm" onClick={() => onChange({ ...rule, verbs: [...verbPresets.write] })}>Read and write</Button>
          <Button size="sm" onClick={() => onChange({ ...rule, verbs: [...verbPresets.all] })}>All verbs (*)</Button>
        </div>
        {all ? (
          <p className="font-mono text-xs">* — every verb, including ones added later</p>
        ) : (
          <div className="flex flex-wrap gap-x-4 gap-y-1">
            {VERBS.map((v) => (
              <label key={v} className="flex items-center gap-1.5 font-mono text-xs">
                <input type="checkbox" className="accent-accent" checked={rule.verbs.includes(v)} onChange={(e) => toggle(v, e.target.checked)} />
                {v}
              </label>
            ))}
          </div>
        )}
      </div>
      <Field id={`${id}-names`} label="Only these objects" hint="Optional. Leave empty for every object of these resources.">
        <TagInput id={`${id}-names`} value={rule.resourceNames} onChange={(resourceNames) => onChange({ ...rule, resourceNames })} />
      </Field>
      {error && <p role="alert" className="text-xs text-danger">{error}</p>}
      {onRemove && (
        <div>
          <Button size="sm" variant="ghost" onClick={onRemove}>
            <Trash2 aria-hidden className="size-3.5" />
            Remove rule {index + 1}
          </Button>
        </div>
      )}
    </fieldset>
  )
}

export function RulesEditor({ rules, onChange, errors }: { rules: RuleDraft[]; onChange: (r: RuleDraft[]) => void; errors: FormErrors }) {
  return (
    <div className="flex flex-col gap-3">
      {rules.map((rule, i) => (
        <RuleCard
          key={i}
          index={i}
          rule={rule}
          error={errors[`rules.${i}`]}
          onChange={(r) => onChange(rules.map((x, j) => (j === i ? r : x)))}
          onRemove={rules.length > 1 ? () => onChange(rules.filter((_, j) => j !== i)) : undefined}
        />
      ))}
      <div>
        <Button size="sm" onClick={() => onChange([...rules, emptyRule()])}>
          <Plus aria-hidden className="size-3.5" />
          Add rule
        </Button>
      </div>
    </div>
  )
}
```

`web/src/features/permissions/PreviewResult.tsx`:

```tsx
import { useMutation } from '@tanstack/react-query'
import { stringify } from 'yaml'
import { api } from '@/lib/api'
import type { RolePermissionPreview, RolePermissionSpec } from '@/lib/types'
import { AccessPath, grantPath } from '@/ui/AccessPath'
import { CodeBlock } from '@/ui/CodeBlock'
import { DataTable } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { Tag } from '@/ui/Status'

export function usePreview() {
  return useMutation({
    mutationFn: (rp: { metadata: { name: string }; spec: RolePermissionSpec }) =>
      api.post<RolePermissionPreview>('/api/v1/rolepermissions/preview', rp),
  })
}

export const objectsYaml = (objects: unknown[]) => objects.map((o) => stringify(o).trimEnd()).join('\n---\n')

export function PreviewResult({ preview }: { preview: RolePermissionPreview }) {
  return (
    <div className="flex flex-col gap-5">
      <div>
        <h3 className="mb-1.5 text-xs font-medium text-muted">Matching clusters</h3>
        {preview.matchedClusters.length ? (
          <span className="flex flex-wrap gap-1">{preview.matchedClusters.map((c) => <Tag key={c}>{c}</Tag>)}</span>
        ) : (
          <p className="text-warn">No cluster matches yet. Check the names and labels.</p>
        )}
      </div>
      <div>
        <h3 className="mb-1.5 text-xs font-medium text-muted">Who gets access</h3>
        <DataTable
          caption="Who gets access"
          columns={[
            { key: 'path', header: 'Access', cell: (g) => <AccessPath segments={grantPath(g)} linked={false} /> },
          ]}
          rows={preview.grants}
          rowKey={(g) => `${g.user}/${g.cluster}/${g.source}`}
          empty={<EmptyState title="Nobody has it yet" body="Give it to users or groups after creating it." />}
        />
      </div>
      {Object.entries(preview.objects).map(([cluster, objects]) => (
        <div key={cluster}>
          <h3 className="mb-1.5 text-xs font-medium text-muted">
            Applied in <span className="font-mono text-ink">{cluster}</span>
          </h3>
          <CodeBlock copy={objectsYaml(objects)}>{objectsYaml(objects)}</CodeBlock>
        </div>
      ))}
    </div>
  )
}
```

- [ ] **Step 8: Implement the permission pages**

`web/src/features/permissions/PermissionFormPage.tsx`:

```tsx
import { useId, useState, type FormEvent } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { ApiError, enc } from '@/lib/api'
import { labelError } from '@/lib/labels'
import { useClusters, useObject, useSave } from '@/lib/resources'
import type { RolePermission } from '@/lib/types'
import { Button, buttonClass } from '@/ui/Button'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Checkbox, Field, Input, Textarea } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Section } from '@/ui/Section'
import { TagInput } from '@/ui/TagInput'
import { useToast } from '@/ui/Toast'
import { PreviewResult, usePreview } from './PreviewResult'
import { clusterRoles, emptyForm, fromSpec, toSpec, validateForm, type FormErrors, type PermissionForm } from './rules'
import { RulesEditor } from './RulesEditor'

export function PermissionFormPage() {
  const { name } = useParams()
  const existing = useObject<RolePermission>('rolepermissions', name ?? '', name !== undefined)
  if (name !== undefined && existing.isPending) return <Loading />
  if (existing.isError) return <PageBody><ErrorBanner error={existing.error} /></PageBody>
  return <PermissionEditor key={existing.data?.metadata.resourceVersion ?? 'new'} initial={existing.data} />
}

function PermissionEditor({ initial }: { initial?: RolePermission }) {
  const id = useId()
  const navigate = useNavigate()
  const toast = useToast()
  const clusters = useClusters()
  const save = useSave<RolePermission>('rolepermissions')
  const preview = usePreview()
  const [form, setForm] = useState<PermissionForm>(() => (initial ? fromSpec(initial.metadata.name, initial.spec) : emptyForm()))
  const [errors, setErrors] = useState<FormErrors>({})
  const set = <K extends keyof PermissionForm>(k: K, v: PermissionForm[K]) => setForm((f) => ({ ...f, [k]: v }))
  const apiErr = save.error instanceof ApiError ? save.error : null
  const back = initial ? `/permissions/${enc(initial.metadata.name)}` : '/permissions'
  const draft = () => ({ metadata: { name: form.name || 'new-permission' }, spec: toSpec(form, initial?.spec) })

  const runPreview = () => {
    const errs = validateForm(form, { creating: false })
    setErrors(errs)
    if (Object.keys(errs).length === 0) preview.mutate(draft())
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    const errs = validateForm(form, { creating: !initial })
    setErrors(errs)
    if (Object.keys(errs).length) return
    save
      .mutateAsync({ metadata: { name: form.name, resourceVersion: initial?.metadata.resourceVersion }, spec: toSpec(form, initial?.spec) })
      .then((saved) => {
        toast({ tone: 'ok', text: `${initial ? 'Saved' : 'Created'} permission ${saved.metadata.name}` })
        navigate(`/permissions/${enc(saved.metadata.name)}`)
      }, () => undefined)
  }

  return (
    <>
      <PageHeader
        back={{ to: back, label: initial ? initial.metadata.name : 'Permissions' }}
        title={initial ? 'Edit permission' : 'New permission'}
        context="A permission gives Kubernetes RBAC on the clusters and namespaces it selects."
      />
      <div className="grid gap-6 px-6 py-5 xl:grid-cols-[minmax(0,36rem)_minmax(0,1fr)]">
        <form onSubmit={submit} noValidate className="flex flex-col gap-6">
          <Section title="About">
            <Field id={`${id}-name`} label="Name" error={errors.name ?? apiErr?.field('metadata.name')} hint="Users and groups refer to it by this name.">
              <Input id={`${id}-name`} mono autoFocus={!initial} disabled={!!initial} value={form.name} onChange={(e) => set('name', e.target.value)} />
            </Field>
            <Field id={`${id}-desc`} label="Description">
              <Textarea id={`${id}-desc`} value={form.description} onChange={(e) => set('description', e.target.value)} />
            </Field>
          </Section>

          <Section title="Where" description="Clusters matching the names or the labels, in these namespaces.">
            <Field id={`${id}-cnames`} label="Clusters by name" error={errors.clusters}>
              <TagInput id={`${id}-cnames`} value={form.clusterNames} onChange={(v) => set('clusterNames', v)} suggestions={(clusters.data ?? []).map((c) => c.name)} />
            </Field>
            <Field id={`${id}-clabels`} label="Clusters by label" hint="Every cluster with all these labels, including clusters added later.">
              <TagInput id={`${id}-clabels`} value={form.selectorLabels} onChange={(v) => set('selectorLabels', v)} validate={labelError} placeholder="env=dev" />
            </Field>
            <Checkbox
              label="All namespaces (cluster-wide)"
              hint="Binds with a ClusterRoleBinding, so it also covers cluster-scoped resources such as nodes."
              checked={form.allNamespaces}
              onChange={(e) => set('allNamespaces', e.target.checked)}
            />
            {!form.allNamespaces && (
              <Field id={`${id}-ns`} label="Namespaces" error={errors.namespaces}>
                <TagInput id={`${id}-ns`} value={form.namespaces} onChange={(v) => set('namespaces', v)} placeholder="team-a" />
              </Field>
            )}
          </Section>

          <Section title="What" description="Reuse a ClusterRole that exists in the clusters, or write the rules here.">
            <fieldset className="flex flex-col gap-2">
              <legend className="sr-only">How access is defined</legend>
              <label className="flex items-center gap-2">
                <input type="radio" name={`${id}-mode`} className="accent-accent" checked={form.grantMode === 'clusterRole'} onChange={() => set('grantMode', 'clusterRole')} />
                Existing ClusterRole
              </label>
              <label className="flex items-center gap-2">
                <input type="radio" name={`${id}-mode`} className="accent-accent" checked={form.grantMode === 'rules'} onChange={() => set('grantMode', 'rules')} />
                Custom rules
              </label>
            </fieldset>
            {form.grantMode === 'clusterRole' ? (
              <Field id={`${id}-cr`} label="ClusterRole" error={errors.clusterRoleRef} hint="Kubernetes ships view, edit, admin and cluster-admin.">
                <Input id={`${id}-cr`} mono list={`${id}-crs`} value={form.clusterRoleRef} onChange={(e) => set('clusterRoleRef', e.target.value)} />
                <datalist id={`${id}-crs`}>{clusterRoles.map((r) => <option key={r} value={r} />)}</datalist>
              </Field>
            ) : (
              <RulesEditor rules={form.rules} onChange={(r) => set('rules', r)} errors={errors} />
            )}
          </Section>

          {save.isError && <ErrorBanner error={save.error} />}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="primary" disabled={save.isPending}>
              {save.isPending ? 'Saving…' : initial ? 'Save permission' : 'Create permission'}
            </Button>
            <Button onClick={runPreview} disabled={preview.isPending}>
              Preview
            </Button>
            <Link to={back} className={buttonClass('ghost')}>Cancel</Link>
          </div>
        </form>

        <section aria-label="Preview" className="flex flex-col gap-3 xl:sticky xl:top-16 xl:self-start">
          <h2 className="text-sm font-semibold">Preview</h2>
          {preview.isIdle && <p className="text-muted">See who gets access and the RBAC objects k12r applies, before saving.</p>}
          {preview.isPending && <Loading label="Computing…" />}
          {preview.isError && <ErrorBanner error={preview.error} />}
          {preview.data && <PreviewResult preview={preview.data} />}
        </section>
      </div>
    </>
  )
}
```

`web/src/features/permissions/PermissionDetailPage.tsx`:

```tsx
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, enc } from '@/lib/api'
import { isAdmin, useCurrentUser } from '@/lib/auth'
import { labelTags } from '@/lib/labels'
import { useObject, useRemove } from '@/lib/resources'
import type { RolePermission, RolePermissionPreview } from '@/lib/types'
import { Button, buttonClass } from '@/ui/Button'
import { ConfirmDialog } from '@/ui/ConfirmDialog'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Properties, Section } from '@/ui/Section'
import { StatusBadge, Tag } from '@/ui/Status'
import { useToast } from '@/ui/Toast'
import { PreviewResult } from './PreviewResult'
import { ruleSummary } from './rules'

export function PermissionDetailPage() {
  const { name = '' } = useParams()
  const me = useCurrentUser()
  const rp = useObject<RolePermission>('rolepermissions', name)
  const effect = useQuery({
    queryKey: ['preview', name, rp.data?.metadata.resourceVersion],
    queryFn: () => api.post<RolePermissionPreview>('/api/v1/rolepermissions/preview', { metadata: { name }, spec: rp.data!.spec }),
    enabled: !!rp.data,
  })
  const remove = useRemove('rolepermissions')
  const [deleting, setDeleting] = useState(false)
  const navigate = useNavigate()
  const toast = useToast()
  if (rp.isPending) return <Loading />
  if (rp.isError) return <PageBody><ErrorBanner error={rp.error} onRetry={() => void rp.refetch()} /></PageBody>
  const { spec, status } = rp.data
  const ready = status?.conditions?.find((c) => c.type === 'Ready')
  const tags = (xs: string[]) => <span className="flex flex-wrap gap-1">{xs.map((x) => <Tag key={x}>{x}</Tag>)}</span>

  return (
    <>
      <PageHeader
        back={{ to: '/permissions', label: 'Permissions' }}
        title={<span className="font-mono">{name}</span>}
        context={spec.description}
        actions={
          isAdmin(me) && (
            <>
              <Link to={`/permissions/${enc(name)}/edit`} className={buttonClass()}>Edit</Link>
              <Button variant="danger" onClick={() => setDeleting(true)}>Delete</Button>
            </>
          )
        }
      />
      <PageBody>
        <Properties
          items={[
            ['Clusters by name', spec.clusters.names?.length ? tags(spec.clusters.names) : undefined],
            ['Clusters by label', spec.clusters.selector ? tags(labelTags(spec.clusters.selector.matchLabels)) : undefined],
            ['Namespaces', spec.namespaces[0] === '*' ? 'All namespaces (cluster-wide)' : tags(spec.namespaces)],
            [
              'Grants',
              spec.clusterRoleRef ? (
                <span>
                  ClusterRole <code className="font-mono">{spec.clusterRoleRef}</code>
                </span>
              ) : (
                <ul className="flex flex-col gap-0.5 font-mono text-xs">
                  {(spec.rules ?? []).map((r, i) => <li key={i}>{ruleSummary(r)}</li>)}
                </ul>
              ),
            ],
            ['Status', ready ? <StatusBadge tone={ready.status === 'True' ? 'ok' : 'warn'}>{ready.reason ?? ready.status}</StatusBadge> : undefined],
          ]}
        />
        <Section title="In effect" description="Who has this permission now, and the RBAC objects k12r keeps in each cluster.">
          {effect.isPending && <Loading />}
          {effect.isError && <ErrorBanner error={effect.error} onRetry={() => void effect.refetch()} />}
          {effect.data && <PreviewResult preview={effect.data} />}
        </Section>
      </PageBody>
      <ConfirmDialog
        open={deleting}
        onOpenChange={setDeleting}
        title={`Delete permission ${name}`}
        body="k12r removes its RBAC objects from every cluster, so everyone who has it loses that access."
        confirmText={name}
        actionLabel="Delete permission"
        onConfirm={async () => {
          await remove.mutateAsync(name)
          toast({ tone: 'ok', text: `Deleted permission ${name}` })
          navigate('/permissions', { replace: true })
        }}
      />
    </>
  )
}
```

`web/src/features/permissions/PermissionsPage.tsx`:

```tsx
import { Link } from 'react-router'
import { enc } from '@/lib/api'
import { isAdmin, useCurrentUser } from '@/lib/auth'
import { labelTags } from '@/lib/labels'
import { useList } from '@/lib/resources'
import type { RolePermission } from '@/lib/types'
import { buttonClass } from '@/ui/Button'
import { DataTable } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Tag } from '@/ui/Status'

export function PermissionsPage() {
  const me = useCurrentUser()
  const perms = useList<RolePermission>('rolepermissions')
  return (
    <>
      <PageHeader
        title="Permissions"
        context="Each permission turns into Kubernetes RBAC in the clusters it selects."
        actions={isAdmin(me) && <Link to="/permissions/new" className={buttonClass('primary')}>New permission</Link>}
      />
      <PageBody>
        {perms.isPending && <Loading />}
        {perms.isError && <ErrorBanner error={perms.error} onRetry={() => void perms.refetch()} />}
        {perms.data && (
          <DataTable
            caption="Permissions"
            columns={[
              {
                key: 'name',
                header: 'Permission',
                cell: (p) => (
                  <span className="flex flex-col leading-tight">
                    <span className="font-mono">{p.metadata.name}</span>
                    {p.spec.description && <span className="text-xs text-muted">{p.spec.description}</span>}
                  </span>
                ),
              },
              {
                key: 'clusters',
                header: 'Clusters',
                cell: (p) => (
                  <span className="flex flex-wrap gap-1">
                    {[...(p.spec.clusters.names ?? []), ...labelTags(p.spec.clusters.selector?.matchLabels)].map((c) => <Tag key={c}>{c}</Tag>)}
                  </span>
                ),
              },
              {
                key: 'ns',
                header: 'Namespaces',
                cell: (p) => (p.spec.namespaces[0] === '*' ? 'All' : <span className="font-mono text-xs">{p.spec.namespaces.join(', ')}</span>),
              },
              {
                key: 'grants',
                header: 'Grants',
                cell: (p) =>
                  p.spec.clusterRoleRef ? (
                    <span className="font-mono text-xs">{p.spec.clusterRoleRef}</span>
                  ) : (
                    `${p.spec.rules?.length ?? 0} ${p.spec.rules?.length === 1 ? 'rule' : 'rules'}`
                  ),
              },
              { key: 'matched', header: 'Matched', cell: (p) => `${p.status?.matchedClusters?.length ?? 0} clusters` },
            ]}
            rows={perms.data}
            rowKey={(p) => p.metadata.name}
            rowHref={(p) => `/permissions/${enc(p.metadata.name)}`}
            empty={
              <EmptyState
                title="No permissions yet"
                body="A permission says what someone can do, in which clusters and namespaces. Give it to users or groups after creating it."
              />
            }
          />
        )}
      </PageBody>
    </>
  )
}
```

- [ ] **Step 9: Add the routes**

Em `web/src/app/router.tsx`, acrescente a `appRoutes` antes de `*`:

```tsx
  { path: 'permissions', element: <RequireRole role="reader"><PermissionsPage /></RequireRole> },
  { path: 'permissions/new', element: <RequireRole role="admin"><PermissionFormPage /></RequireRole> },
  { path: 'permissions/:name', element: <RequireRole role="reader"><PermissionDetailPage /></RequireRole> },
  { path: 'permissions/:name/edit', element: <RequireRole role="admin"><PermissionFormPage /></RequireRole> },
```

- [ ] **Step 10: Run the tests and the typecheck**

Run: `cd web && yarn typecheck && yarn test; cd ..`
Expected: PASS.

- [ ] **Step 11: Commit**

```bash
git add web/src
git commit -m "feat(web): edit permissions with a live preview of their effect

The editor reuses a ClusterRole or builds inline rules, keeps fields it
does not edit, and previews who gets access and the RBAC objects each
cluster receives before saving.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 12: Audit log — filtros na URL, "carregar mais" e painel do evento

**Files:**
- Create em `web/src/features/audit/`: `filters.ts`, `filters.test.ts`, `AuditPage.tsx`, `AuditFilters.tsx`, `AuditEventDrawer.tsx`
- Test: `web/src/features/audit/Audit.test.tsx`
- Modify: `web/src/app/router.tsx`

**Interfaces:**
- Consumes:
  - Task 3: `api`, `enc`, `useCurrentUser`, `canRead`, `AuditEvent`, `AuditPage`
  - Task 4: UI, `useClusters`, `formatTimestamp`, `httpTone`
- Produces:
  - `filters.ts`:
    - `filterKeys` e `type AuditFilters`
    - `readFilters(params): AuditFilters`, `writeFilters(f, event?): URLSearchParams`
    - `auditQuery(f, cursor?, limit = 50): string`
    - `toLocalInput(iso?)`, `fromLocalInput(value)`
    - `auditTypes`
  - Rota `/audit?user=&cluster=&type=&verb=&resource=&namespace=&status=&since=&until=&event=<id>`, aberta a todos (sem papel, o servidor mostra só os próprios eventos)

- [ ] **Step 1: Write the failing tests**

`web/src/features/audit/filters.test.ts`:

```ts
import { auditQuery, fromLocalInput, readFilters, toLocalInput, writeFilters } from './filters'

test('readFilters keeps known, non-empty filters', () => {
  const f = readFilters(new URLSearchParams('user=alice&status=&verb=%20delete%20&event=9&evil=1'))
  expect(f).toEqual({ user: 'alice', verb: 'delete' })
})

test('writeFilters drops empty values and can keep the open event', () => {
  expect(writeFilters({ user: 'alice', cluster: '' }).toString()).toBe('user=alice')
  expect(writeFilters({ status: '403' }, '42').toString()).toBe('status=403&event=42')
})

test('auditQuery adds the page size and the cursor', () => {
  expect(auditQuery({ status: '4xx', user: 'bob' })).toBe('/api/v1/audit?user=bob&status=4xx&limit=50')
  expect(auditQuery({}, 'c2', 20)).toBe('/api/v1/audit?limit=20&cursor=c2')
})

test('since/until round-trip through datetime-local inputs', () => {
  const iso = '2026-12-08T10:30:00Z'
  expect(fromLocalInput(toLocalInput(iso))).toBe(iso)
  expect(fromLocalInput('')).toBeUndefined()
  expect(toLocalInput(undefined)).toBe('')
})
```

`web/src/features/audit/Audit.test.tsx`:

```tsx
import { screen, within } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import type { AuditEvent } from '@/lib/types'
import { admin } from '@/test/fixtures'
import { mockApi } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { AuditPage } from './AuditPage'

const event = (id: number, extra: Partial<AuditEvent> = {}): AuditEvent => ({
  id,
  time: '2026-12-08T10:00:00Z',
  type: 'kube.request',
  username: 'alice',
  groups: ['devs'],
  cluster: 'dev',
  verb: 'delete',
  resource: 'pods',
  namespace: 'team-a',
  name: `web-${id}`,
  statusCode: 403,
  latencyMs: 12,
  details: { reason: 'forbidden' },
  ...extra,
})

const routes = [{ path: '/audit', element: <RequireAuth><AuditPage /></RequireAuth> }]

test('filters through the URL and loads older events', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/clusters': { items: [] },
    'GET /api/v1/audit': (_: unknown, url: URL) =>
      url.searchParams.get('cursor') === 'c2' ? { items: [event(1)] } : { items: [event(3), event(2)], next: 'c2' },
  })
  const { user, router } = renderRoutes(routes, '/audit?status=403')
  const table = await screen.findByRole('table', { name: 'Audit events' })
  expect(within(table).getByText(/web-3/)).toBeInTheDocument()
  expect(calls.find((c) => c.path.startsWith('/api/v1/audit'))!.path).toBe('/api/v1/audit?status=403&limit=50')

  await user.click(screen.getByRole('button', { name: 'Load older events' }))
  expect(await within(table).findByText(/web-1/)).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Load older events' })).not.toBeInTheDocument()

  await user.type(screen.getByLabelText('Namespace'), 'team-a')
  await user.click(screen.getByRole('button', { name: 'Apply filters' }))
  expect(router.state.location.search).toBe('?namespace=team-a&status=403')
})

test('opens an event from the URL in the drawer', async () => {
  mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/clusters': { items: [] },
    'GET /api/v1/audit': { items: [event(42)] },
    'GET /api/v1/audit/42': event(42, { requestID: 'req-1' }),
  })
  const { user, router } = renderRoutes(routes, '/audit?event=42')
  const drawer = await screen.findByRole('dialog')
  expect(await within(drawer).findByText('req-1')).toBeInTheDocument()
  expect(within(drawer).getByText(/"reason": "forbidden"/)).toBeInTheDocument()

  await user.keyboard('{Escape}')
  expect(router.state.location.search).toBe('')
})
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd web && yarn test src/features/audit; cd ..`
Expected: FAIL — `Failed to resolve import "./filters"`.

- [ ] **Step 3: Implement the filter model**

`web/src/features/audit/filters.ts`:

```ts
export const filterKeys = ['user', 'cluster', 'type', 'verb', 'resource', 'namespace', 'status', 'since', 'until'] as const
export type FilterKey = (typeof filterKeys)[number]
export type AuditFilters = Partial<Record<FilterKey, string>>

export const auditTypes = [
  'kube.request', 'kube.watch.open', 'kube.watch.close', 'kube.session.start', 'kube.session.end',
  'auth.login', 'auth.login_failed', 'auth.logout', 'auth.certificate_issued', 'auth.password_changed',
  'auth.mfa_enabled', 'auth.mfa_disabled', 'auth.sessions_revoked',
  'crd.create', 'crd.update', 'crd.delete', 'cluster.agent_token_viewed',
]

export function readFilters(params: URLSearchParams): AuditFilters {
  const f: AuditFilters = {}
  for (const k of filterKeys) {
    const v = params.get(k)?.trim()
    if (v) f[k] = v
  }
  return f
}

export function writeFilters(f: AuditFilters, event?: string | null): URLSearchParams {
  const p = new URLSearchParams()
  for (const k of filterKeys) {
    const v = f[k]?.trim()
    if (v) p.set(k, v)
  }
  if (event) p.set('event', event)
  return p
}

export function auditQuery(f: AuditFilters, cursor?: string, limit = 50): string {
  const p = writeFilters(f)
  p.set('limit', String(limit))
  if (cursor) p.set('cursor', cursor)
  return `/api/v1/audit?${p}`
}

const pad = (n: number) => String(n).padStart(2, '0')

// The URL keeps RFC 3339 instants; datetime-local inputs show local time.
export function toLocalInput(iso: string | undefined): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

export function fromLocalInput(value: string): string | undefined {
  if (!value) return undefined
  const d = new Date(value)
  return Number.isNaN(d.getTime()) ? undefined : d.toISOString().replace(/\.\d{3}Z$/, 'Z')
}
```

- [ ] **Step 4: Implement the page, the filters bar and the drawer**

`web/src/features/audit/AuditFilters.tsx`:

```tsx
import { useId, useState, type FormEvent, type ReactNode } from 'react'
import { useClusters } from '@/lib/resources'
import { Button } from '@/ui/Button'
import { Input, Select } from '@/ui/Field'
import { auditTypes, fromLocalInput, toLocalInput, type AuditFilters as Filters, type FilterKey } from './filters'

function Small({ id, label, children }: { id: string; label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <label htmlFor={id} className="text-2xs font-medium tracking-wider text-muted uppercase">
        {label}
      </label>
      {children}
    </div>
  )
}

// AuditFilters edits a draft and writes it to the URL on "Apply filters".
// Give it key={location.search} so it resets when the URL changes.
export function AuditFilters({ value, onApply, showUser }: { value: Filters; onApply: (f: Filters) => void; showUser: boolean }) {
  const id = useId()
  const clusters = useClusters()
  const [draft, setDraft] = useState<Filters>(value)
  const set = (k: FilterKey, v: string | undefined) => setDraft((d) => ({ ...d, [k]: v }))
  const text = (k: FilterKey, label: string, list?: string) => (
    <Small id={`${id}-${k}`} label={label}>
      <Input id={`${id}-${k}`} mono list={list} value={draft[k] ?? ''} onChange={(e) => set(k, e.target.value)} />
    </Small>
  )
  const submit = (e: FormEvent) => {
    e.preventDefault()
    onApply(draft)
  }

  return (
    <form onSubmit={submit} className="flex flex-col gap-3 border border-line bg-surface p-3">
      <div className="grid grid-cols-2 gap-3 md:grid-cols-4 xl:grid-cols-8">
        {showUser && text('user', 'User')}
        {text('cluster', 'Cluster', `${id}-clusters`)}
        <Small id={`${id}-type`} label="Event type">
          <Select id={`${id}-type`} value={draft.type ?? ''} onChange={(e) => set('type', e.target.value)}>
            <option value="">Any</option>
            {auditTypes.map((t) => <option key={t} value={t}>{t}</option>)}
          </Select>
        </Small>
        {text('verb', 'Verb', `${id}-verbs`)}
        {text('resource', 'Resource')}
        {text('namespace', 'Namespace')}
        <Small id={`${id}-status`} label="Status">
          <Select id={`${id}-status`} value={draft.status ?? ''} onChange={(e) => set('status', e.target.value)}>
            <option value="">Any</option>
            <option value="2xx">Allowed (2xx)</option>
            <option value="403">Denied (403)</option>
            <option value="4xx">Client errors (4xx)</option>
            <option value="5xx">Server errors (5xx)</option>
          </Select>
        </Small>
        <Small id={`${id}-since`} label="From">
          <Input id={`${id}-since`} type="datetime-local" value={toLocalInput(draft.since)} onChange={(e) => set('since', fromLocalInput(e.target.value))} />
        </Small>
        <Small id={`${id}-until`} label="To">
          <Input id={`${id}-until`} type="datetime-local" value={toLocalInput(draft.until)} onChange={(e) => set('until', fromLocalInput(e.target.value))} />
        </Small>
      </div>
      <datalist id={`${id}-clusters`}>{(clusters.data ?? []).map((c) => <option key={c.name} value={c.name} />)}</datalist>
      <datalist id={`${id}-verbs`}>{['get', 'list', 'watch', 'create', 'update', 'patch', 'delete'].map((v) => <option key={v} value={v} />)}</datalist>
      <div className="flex gap-2">
        <Button type="submit" variant="primary" size="sm">Apply filters</Button>
        <Button size="sm" variant="ghost" onClick={() => onApply({})}>Clear</Button>
      </div>
    </form>
  )
}
```

`web/src/features/audit/AuditEventDrawer.tsx`:

```tsx
import { useQuery } from '@tanstack/react-query'
import { api, enc } from '@/lib/api'
import { formatTimestamp } from '@/lib/time'
import type { AuditEvent } from '@/lib/types'
import { CodeBlock } from '@/ui/CodeBlock'
import { Drawer } from '@/ui/Drawer'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { Properties, Section } from '@/ui/Section'
import { httpTone, StatusBadge, Tag } from '@/ui/Status'

export function requestLine(e: AuditEvent): string {
  const resource = e.subresource ? `${e.resource}/${e.subresource}` : e.resource
  return [e.verb, resource, e.namespace && `-n ${e.namespace}`, e.name].filter(Boolean).join(' ')
}

export function AuditEventDrawer({ id, onClose }: { id: string | null; onClose: () => void }) {
  const ev = useQuery({
    queryKey: ['audit', 'event', id],
    queryFn: ({ signal }) => api.get<AuditEvent>(`/api/v1/audit/${enc(id!)}`, signal),
    enabled: !!id,
  })
  const e = ev.data
  const mono = (v?: string) => (v ? <span className="font-mono">{v}</span> : undefined)
  return (
    <Drawer open={!!id} onOpenChange={(open) => !open && onClose()} title={e ? <span className="font-mono">{e.type}</span> : 'Audit event'}>
      {ev.isPending && <Loading />}
      {ev.isError && <ErrorBanner error={ev.error} />}
      {e && (
        <div className="flex flex-col gap-5">
          <Properties
            items={[
              ['Time', formatTimestamp(e.time)],
              ['User', mono(e.username)],
              ['Groups', e.groups.length ? <span className="flex flex-wrap gap-1">{e.groups.map((g) => <Tag key={g}>{g}</Tag>)}</span> : undefined],
              ['Cluster', mono(e.cluster)],
              ['Request', mono(requestLine(e))],
              ['Status', <StatusBadge tone={httpTone(e.statusCode)}>{e.statusCode}</StatusBadge>],
              ['Latency', `${e.latencyMs} ms`],
              ['Source IP', mono(e.sourceIP)],
              ['User agent', e.userAgent],
              ['Request ID', mono(e.requestID)],
            ]}
          />
          <Section title="Details">
            <CodeBlock copy={JSON.stringify(e.details, null, 2)}>{JSON.stringify(e.details, null, 2)}</CodeBlock>
          </Section>
        </div>
      )}
    </Drawer>
  )
}
```

`web/src/features/audit/AuditPage.tsx`:

```tsx
import { useInfiniteQuery } from '@tanstack/react-query'
import { useSearchParams } from 'react-router'
import { api } from '@/lib/api'
import { canRead, useCurrentUser } from '@/lib/auth'
import { formatTimestamp } from '@/lib/time'
import type { AuditPage as Page } from '@/lib/types'
import { Button } from '@/ui/Button'
import { DataTable } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { httpTone, StatusBadge } from '@/ui/Status'
import { AuditEventDrawer, requestLine } from './AuditEventDrawer'
import { AuditFilters } from './AuditFilters'
import { auditQuery, readFilters, writeFilters } from './filters'

export function AuditPage() {
  const me = useCurrentUser()
  const reader = canRead(me)
  const [params, setParams] = useSearchParams()
  const filters = readFilters(params)
  const eventId = params.get('event')

  const events = useInfiniteQuery({
    queryKey: ['audit', 'list', filters],
    queryFn: ({ pageParam, signal }) => api.get<Page>(auditQuery(filters, pageParam), signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.next || undefined,
  })
  const rows = events.data?.pages.flatMap((p) => p.items) ?? []
  const withEvent = (id?: number) => writeFilters(filters, id === undefined ? null : String(id))

  return (
    <>
      <PageHeader
        title="Audit log"
        context={reader ? 'Every sign-in, kubectl request and change made through k12r.' : 'Your sign-ins and kubectl requests.'}
      />
      <PageBody>
        <AuditFilters key={writeFilters(filters).toString()} value={filters} onApply={(f) => setParams(writeFilters(f))} showUser={reader} />
        {events.isPending && <Loading />}
        {events.isError && <ErrorBanner error={events.error} onRetry={() => void events.refetch()} />}
        {events.data && (
          <DataTable
            caption="Audit events"
            columns={[
              { key: 'time', header: 'Time', cell: (e) => <span className="font-mono text-xs whitespace-nowrap">{formatTimestamp(e.time)}</span> },
              { key: 'user', header: 'User', cell: (e) => <span className="font-mono">{e.username || '—'}</span> },
              { key: 'type', header: 'Event', cell: (e) => <span className="font-mono text-xs">{e.type}</span> },
              { key: 'cluster', header: 'Cluster', cell: (e) => <span className="font-mono">{e.cluster ?? '—'}</span> },
              { key: 'request', header: 'Request', cell: (e) => <span className="font-mono text-xs">{requestLine(e) || '—'}</span> },
              { key: 'status', header: 'Status', cell: (e) => <StatusBadge tone={httpTone(e.statusCode)}>{e.statusCode}</StatusBadge> },
              { key: 'latency', header: 'Latency', cell: (e) => `${e.latencyMs} ms`, className: 'text-right' },
            ]}
            rows={rows}
            rowKey={(e) => String(e.id)}
            rowHref={(e) => `?${withEvent(e.id)}`}
            empty={<EmptyState title="No events match these filters" body="Widen the time range or clear some filters." />}
          />
        )}
        {events.hasNextPage && (
          <div>
            <Button onClick={() => void events.fetchNextPage()} disabled={events.isFetchingNextPage}>
              {events.isFetchingNextPage ? 'Loading…' : 'Load older events'}
            </Button>
          </div>
        )}
      </PageBody>
      <AuditEventDrawer id={eventId} onClose={() => setParams(withEvent(), { replace: true })} />
    </>
  )
}
```

- [ ] **Step 5: Add the route**

Em `web/src/app/router.tsx`, acrescente a `appRoutes` antes de `*`:

```tsx
  { path: 'audit', element: <AuditPage /> },
```

- [ ] **Step 6: Run the tests and the typecheck**

Run: `cd web && yarn typecheck && yarn test; cd ..`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add web/src
git commit -m "feat(web): browse the audit log with shareable filters

Filters and the open event live in the URL, so a link reproduces the
exact view; older events load page by page.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 13: Meu perfil (senha, MFA, sessões, kubeconfig) e Settings

**Files:**
- Create em `web/src/features/profile/`: `ProfilePage.tsx`, `PasswordSection.tsx`, `MfaSection.tsx`, `SessionsSection.tsx`
- Create: `web/src/features/settings/SettingsPage.tsx`
- Test: `web/src/features/profile/Profile.test.tsx`, `web/src/features/settings/Settings.test.tsx`
- Modify: `web/src/app/router.tsx`

**Interfaces:**
- Consumes:
  - Task 3: `useCurrentUser`, `meKey`, `api`, `enc`, `Me`, `Session`, `List`, `MFAEnrollment`, `Settings`
  - Task 4: UI
  - Task 6: `TotpEnrollment`, `CodeInput`
  - Task 7: `KubeconfigButton`
  - Task 9: `providerLabel`
- Produces:
  - `/profile` (todos) e `/settings` (admin)
  - `describeAgent(userAgent): string`, por exemplo `"Chrome on macOS"`

- [ ] **Step 1: Write the failing tests**

`web/src/features/profile/Profile.test.tsx`:

```tsx
import { screen, waitFor, within } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { plain } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { ProfilePage } from './ProfilePage'
import { describeAgent } from './SessionsSection'

const routes = [{ path: '/profile', element: <RequireAuth><ProfilePage /></RequireAuth> }]

const sessions = {
  items: [
    { id: 's1', createdAt: '2026-12-08T08:00:00Z', expiresAt: '2026-12-08T20:00:00Z', lastSeenAt: '2026-12-08T11:59:00Z', sourceIP: '10.0.0.1', userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 15_2) AppleWebKit/605.1.15 Chrome/140.0 Safari/537.36', current: true },
    { id: 's2', createdAt: '2026-12-07T08:00:00Z', expiresAt: '2026-12-08T20:00:00Z', lastSeenAt: '2026-12-07T18:00:00Z', sourceIP: '10.0.0.2', userAgent: 'Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0', current: false },
  ],
}

test('describeAgent names the browser and the system', () => {
  expect(describeAgent(sessions.items[0]!.userAgent)).toBe('Chrome on macOS')
  expect(describeAgent(sessions.items[1]!.userAgent)).toBe('Firefox on Linux')
  expect(describeAgent('k12r/0.4.0')).toBe('k12r/0.4.0')
})

test('turns on two-factor authentication', async () => {
  let mfa = false
  const { calls } = mockApi({
    'GET /api/v1/me': () => ({ ...plain, mfaEnabled: mfa }),
    'GET /api/v1/clusters': { items: [] },
    'GET /api/v1/me/sessions': sessions,
    'POST /api/v1/me/mfa': { secret: 'JBSWY3DPEHPK3PXP', uri: 'otpauth://totp/k12r:alice?secret=JBSWY3DPEHPK3PXP&issuer=k12r' },
    'POST /api/v1/me/mfa/confirm': () => {
      mfa = true
      return reply(204)
    },
  })
  const { user } = renderRoutes(routes, '/profile')
  const section = await screen.findByRole('region', { name: 'Two-factor authentication' })
  await user.click(within(section).getByRole('button', { name: 'Turn on' }))
  await within(section).findByAltText('QR code for your authenticator app')
  await user.type(within(section).getByLabelText('Authentication code'), '123456')
  await user.click(within(section).getByRole('button', { name: 'Confirm and turn on' }))

  expect(await within(section).findByText('On')).toBeInTheDocument()
  expect(calls.find((c) => c.path === '/api/v1/me/mfa/confirm')!.body).toEqual({ code: '123456' })
})

test('signs out another session', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': plain,
    'GET /api/v1/clusters': { items: [] },
    'GET /api/v1/me/sessions': sessions,
    'DELETE /api/v1/me/sessions/s2': reply(204),
  })
  const { user } = renderRoutes(routes, '/profile')
  const current = await screen.findByRole('row', { name: /Chrome on macOS/ })
  expect(within(current).getByText('This session')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Sign out Firefox on Linux' }))
  await waitFor(() => expect(calls.some((c) => c.method === 'DELETE' && c.path === '/api/v1/me/sessions/s2')).toBe(true))
})
```

`web/src/features/settings/Settings.test.tsx`:

```tsx
import { screen } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { admin } from '@/test/fixtures'
import { mockApi } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { SettingsPage } from './SettingsPage'

test('shows how the manager is configured', async () => {
  mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/settings': {
      externalURL: 'https://k12r.example.com',
      tunnelAddress: 'k12r.example.com:7443',
      certTTL: '8h0m0s',
      sessionTTL: '12h0m0s',
      auditRetention: '2160h0m0s',
      auditFailClosed: true,
      requireAdminMFA: true,
      oidc: { enabled: true, issuerURL: 'https://idp.example.com', clientID: 'k12r', groupsClaim: 'groups', scopes: ['openid', 'email'], autoProvision: false },
    },
  })
  renderRoutes([{ path: '/settings', element: <RequireAuth><SettingsPage /></RequireAuth> }], '/settings')
  expect(await screen.findByText('https://idp.example.com')).toBeInTheDocument()
  expect(screen.getByText('Required for admins')).toBeInTheDocument()
  expect(screen.getByText('Requests are refused')).toBeInTheDocument()
  expect(screen.getByText('8h0m0s')).toBeInTheDocument()
})
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd web && yarn test src/features/profile src/features/settings; cd ..`
Expected: FAIL — `Failed to resolve import "./ProfilePage"`.

- [ ] **Step 3: Implement the profile sections**

`web/src/features/profile/PasswordSection.tsx`:

```tsx
import { useMutation } from '@tanstack/react-query'
import { useId, useState, type FormEvent } from 'react'
import { api, enc } from '@/lib/api'
import type { Me } from '@/lib/types'
import { Button } from '@/ui/Button'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Field, Input } from '@/ui/Field'
import { Section } from '@/ui/Section'
import { useToast } from '@/ui/Toast'

export function PasswordSection({ me }: { me: Me }) {
  const id = useId()
  const toast = useToast()
  const [current, setCurrent] = useState('')
  const [password, setPassword] = useState('')
  const [repeat, setRepeat] = useState('')
  const change = useMutation({
    mutationFn: () => api.put(`/api/v1/users/${enc(me.username)}/password`, { password, currentPassword: current }),
    onSuccess: () => {
      setCurrent('')
      setPassword('')
      setRepeat('')
      toast({ tone: 'ok', text: 'Changed your password' })
    },
  })
  const mismatch = repeat !== '' && repeat !== password
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (current && password && !mismatch) change.mutate()
  }
  return (
    <Section title="Password">
      <form onSubmit={submit} className="flex max-w-sm flex-col gap-3">
        <Field id={`${id}-cur`} label="Current password">
          <Input id={`${id}-cur`} type="password" autoComplete="current-password" required value={current} onChange={(e) => setCurrent(e.target.value)} />
        </Field>
        <Field id={`${id}-new`} label="New password">
          <Input id={`${id}-new`} type="password" autoComplete="new-password" required value={password} onChange={(e) => setPassword(e.target.value)} />
        </Field>
        <Field id={`${id}-rep`} label="Repeat the new password" error={mismatch ? "The passwords don't match." : undefined}>
          <Input id={`${id}-rep`} type="password" autoComplete="new-password" required value={repeat} onChange={(e) => setRepeat(e.target.value)} />
        </Field>
        {change.isError && <ErrorBanner error={change.error} />}
        <div>
          <Button type="submit" disabled={change.isPending || !current || !password || mismatch}>Change password</Button>
        </div>
      </form>
    </Section>
  )
}
```

`web/src/features/profile/MfaSection.tsx`:

```tsx
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useId, useState, type FormEvent } from 'react'
import { api } from '@/lib/api'
import { meKey } from '@/lib/auth'
import type { Me, MFAEnrollment } from '@/lib/types'
import { Button } from '@/ui/Button'
import { Dialog } from '@/ui/Dialog'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Field, Input } from '@/ui/Field'
import { StatusBadge } from '@/ui/Status'
import { useToast } from '@/ui/Toast'
import { CodeInput } from '@/features/auth/CodeInput'
import { TotpEnrollment } from '@/features/auth/TotpEnrollment'

export function MfaSection({ me }: { me: Me }) {
  const id = useId()
  const qc = useQueryClient()
  const toast = useToast()
  const [code, setCode] = useState('')
  const [disabling, setDisabling] = useState(false)
  const [password, setPassword] = useState('')
  const [disableCode, setDisableCode] = useState('')
  const refresh = () => qc.invalidateQueries({ queryKey: meKey })

  const start = useMutation({ mutationFn: () => api.post<MFAEnrollment>('/api/v1/me/mfa') })
  const confirm = useMutation({
    mutationFn: () => api.post('/api/v1/me/mfa/confirm', { code }),
    onSuccess: async () => {
      start.reset()
      setCode('')
      await refresh()
      toast({ tone: 'ok', text: 'Two-factor authentication is on' })
    },
  })
  const disable = useMutation({
    mutationFn: () => api.post('/api/v1/me/mfa/disable', { password, code: disableCode }),
    onSuccess: async () => {
      setDisabling(false)
      setPassword('')
      setDisableCode('')
      await refresh()
      toast({ tone: 'ok', text: 'Two-factor authentication is off' })
    },
  })

  const onConfirm = (e: FormEvent) => {
    e.preventDefault()
    if (code.length === 6) confirm.mutate()
  }
  const onDisable = (e: FormEvent) => {
    e.preventDefault()
    if (password && disableCode.length === 6) disable.mutate()
  }

  return (
    <section aria-labelledby={`${id}-title`} className="flex flex-col gap-3">
      <div className="flex items-center gap-3">
        <h2 id={`${id}-title`} className="text-sm font-semibold">Two-factor authentication</h2>
        {me.mfaEnabled ? <StatusBadge tone="ok">On</StatusBadge> : <StatusBadge tone="idle">Off</StatusBadge>}
      </div>
      {me.mfaEnabled ? (
        <div className="flex flex-col gap-2">
          <p className="text-muted">Signing in asks for a code from your authenticator app.</p>
          {me.mfaRequired ? (
            <p className="text-muted">Your account requires two-factor authentication, so it can't be turned off.</p>
          ) : (
            <div>
              <Button onClick={() => setDisabling(true)}>Turn off</Button>
            </div>
          )}
        </div>
      ) : start.data ? (
        <form onSubmit={onConfirm} className="flex max-w-sm flex-col gap-3">
          <TotpEnrollment enrollment={start.data} />
          <Field id={`${id}-code`} label="Authentication code">
            <CodeInput id={`${id}-code`} value={code} onChange={setCode} />
          </Field>
          {confirm.isError && <ErrorBanner error={confirm.error} />}
          <div className="flex gap-2">
            <Button type="submit" variant="primary" disabled={confirm.isPending || code.length !== 6}>Confirm and turn on</Button>
            <Button variant="ghost" onClick={() => start.reset()}>Cancel</Button>
          </div>
        </form>
      ) : (
        <div className="flex flex-col gap-2">
          <p className="text-muted">Protect your account with a code from an authenticator app at every sign-in.</p>
          {start.isError && <ErrorBanner error={start.error} />}
          <div>
            <Button variant="primary" disabled={start.isPending} onClick={() => start.mutate()}>Turn on</Button>
          </div>
        </div>
      )}

      <Dialog open={disabling} onOpenChange={setDisabling} title="Turn off two-factor authentication" description="Confirm with your password and a current code.">
        <form onSubmit={onDisable} className="flex flex-col gap-3">
          <Field id={`${id}-pw`} label="Password">
            <Input id={`${id}-pw`} type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
          </Field>
          <Field id={`${id}-dcode`} label="Authentication code">
            <CodeInput id={`${id}-dcode`} value={disableCode} onChange={setDisableCode} />
          </Field>
          {disable.isError && <ErrorBanner error={disable.error} />}
          <div className="flex justify-end gap-2">
            <Button onClick={() => setDisabling(false)}>Cancel</Button>
            <Button type="submit" variant="danger" disabled={disable.isPending || !password || disableCode.length !== 6}>Turn off</Button>
          </div>
        </form>
      </Dialog>
    </section>
  )
}
```

`web/src/features/profile/SessionsSection.tsx`:

```tsx
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api, enc } from '@/lib/api'
import { formatRelative, formatTimestamp } from '@/lib/time'
import type { List, Session } from '@/lib/types'
import { Button } from '@/ui/Button'
import { DataTable } from '@/ui/DataTable'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { Section } from '@/ui/Section'
import { StatusBadge } from '@/ui/Status'

const browsers: [RegExp, string][] = [[/Edg\//, 'Edge'], [/Firefox\//, 'Firefox'], [/Chrome\//, 'Chrome'], [/Safari\//, 'Safari']]
const systems: [RegExp, string][] = [[/iPhone|iPad/, 'iOS'], [/Android/, 'Android'], [/Mac OS X|Macintosh/, 'macOS'], [/Windows/, 'Windows'], [/Linux/, 'Linux']]

export function describeAgent(ua: string): string {
  const browser = browsers.find(([re]) => re.test(ua))?.[1]
  const system = systems.find(([re]) => re.test(ua))?.[1]
  if (!browser) return ua || 'Unknown device'
  return system ? `${browser} on ${system}` : browser
}

const sessionsKey = ['me', 'sessions'] as const

export function SessionsSection() {
  const qc = useQueryClient()
  const sessions = useQuery({
    queryKey: sessionsKey,
    queryFn: ({ signal }) => api.get<List<Session>>('/api/v1/me/sessions', signal).then((l) => l.items),
  })
  const revoke = useMutation({
    mutationFn: (id: string) => api.del(`/api/v1/me/sessions/${enc(id)}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: sessionsKey }),
  })
  return (
    <Section title="Sessions" description="Where you are signed in to the console. kubectl uses certificates, not these sessions.">
      {sessions.isPending && <Loading />}
      {sessions.isError && <ErrorBanner error={sessions.error} onRetry={() => void sessions.refetch()} />}
      {revoke.isError && <ErrorBanner error={revoke.error} />}
      {sessions.data && (
        <DataTable
          caption="Your sessions"
          columns={[
            {
              key: 'device',
              header: 'Device',
              cell: (s) => (
                <span className="flex items-center gap-2" title={s.userAgent}>
                  {describeAgent(s.userAgent)}
                  {s.current && <StatusBadge tone="accent">This session</StatusBadge>}
                </span>
              ),
            },
            { key: 'ip', header: 'IP address', cell: (s) => <span className="font-mono">{s.sourceIP}</span> },
            { key: 'since', header: 'Signed in', cell: (s) => <time title={formatTimestamp(s.createdAt)}>{formatRelative(s.createdAt)}</time> },
            { key: 'seen', header: 'Last active', cell: (s) => formatRelative(s.lastSeenAt) },
            { key: 'expires', header: 'Expires', cell: (s) => formatRelative(s.expiresAt) },
            {
              key: 'actions',
              header: '',
              className: 'text-right',
              cell: (s) =>
                !s.current && (
                  <Button size="sm" aria-label={`Sign out ${describeAgent(s.userAgent)}`} disabled={revoke.isPending} onClick={() => revoke.mutate(s.id)}>
                    Sign out
                  </Button>
                ),
            },
          ]}
          rows={sessions.data}
          rowKey={(s) => s.id}
        />
      )}
    </Section>
  )
}
```

`web/src/features/profile/ProfilePage.tsx`:

```tsx
import { useCurrentUser } from '@/lib/auth'
import { useClusters } from '@/lib/resources'
import { CodeBlock } from '@/ui/CodeBlock'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Properties, Section } from '@/ui/Section'
import { Tag } from '@/ui/Status'
import { KubeconfigButton } from '@/features/kubeconfig/KubeconfigButton'
import { providerLabel } from '@/features/users/UsersPage'
import { MfaSection } from './MfaSection'
import { PasswordSection } from './PasswordSection'
import { SessionsSection } from './SessionsSection'

export function ProfilePage() {
  const me = useCurrentUser()
  const clusters = useClusters()
  const tags = (xs: string[]) => (xs.length ? <span className="flex flex-wrap gap-1">{xs.map((x) => <Tag key={x}>{x}</Tag>)}</span> : 'None')
  const local = me.authProvider === 'local'
  return (
    <>
      <PageHeader title="Your profile" context={<span className="font-mono">{me.username}</span>} />
      <PageBody>
        <Properties
          items={[
            ['Email', me.email],
            ['Display name', me.displayName],
            ['Sign-in', providerLabel(me.authProvider)],
            ['Roles', tags(me.roles)],
            ['Groups', tags(me.groups)],
          ]}
        />
        <Section
          title="kubectl access"
          description="A kubeconfig with a short-lived certificate for every cluster you can reach. Download a new one when it expires, or let the CLI renew it."
          actions={<KubeconfigButton clusters={clusters.data ?? []} />}
        >
          <CodeBlock copy={`k12r login --server ${window.location.origin}`}>{`k12r login --server ${window.location.origin}`}</CodeBlock>
        </Section>
        {local && <PasswordSection me={me} />}
        {local && <MfaSection me={me} />}
        <SessionsSection />
      </PageBody>
    </>
  )
}
```

- [ ] **Step 4: Implement the settings page**

`web/src/features/settings/SettingsPage.tsx`:

```tsx
import { useQuery } from '@tanstack/react-query'
import { api } from '@/lib/api'
import type { Settings } from '@/lib/types'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Properties, Section } from '@/ui/Section'
import { StatusBadge, Tag } from '@/ui/Status'

const mono = (v?: string) => (v ? <span className="font-mono">{v}</span> : undefined)

export function SettingsPage() {
  const settings = useQuery({ queryKey: ['settings'], queryFn: ({ signal }) => api.get<Settings>('/api/v1/settings', signal) })
  return (
    <>
      <PageHeader title="Settings" context="These come from the manager's flags. Change them in the deployment and restart k12r." />
      <PageBody>
        {settings.isPending && <Loading />}
        {settings.isError && <ErrorBanner error={settings.error} onRetry={() => void settings.refetch()} />}
        {settings.data && (
          <>
            <Section title="Addresses">
              <Properties items={[['Console and API', mono(settings.data.externalURL)], ['Agent tunnel', mono(settings.data.tunnelAddress)]]} />
            </Section>
            <Section title="Credentials">
              <Properties
                items={[
                  ['kubectl certificates last', mono(settings.data.certTTL)],
                  ['Console sessions last', mono(settings.data.sessionTTL)],
                  [
                    'Two-factor authentication',
                    settings.data.requireAdminMFA ? <StatusBadge tone="ok">Required for admins</StatusBadge> : <StatusBadge tone="warn">Optional for everyone</StatusBadge>,
                  ],
                ]}
              />
            </Section>
            <Section title="Audit">
              <Properties
                items={[
                  ['Events are kept for', mono(settings.data.auditRetention)],
                  ['When the audit store is down', settings.data.auditFailClosed ? 'Requests are refused' : 'Requests continue unrecorded'],
                ]}
              />
            </Section>
            <Section title="Single sign-on">
              {settings.data.oidc.enabled ? (
                <Properties
                  items={[
                    ['Identity provider', mono(settings.data.oidc.issuerURL)],
                    ['Client ID', mono(settings.data.oidc.clientID)],
                    ['Groups claim', mono(settings.data.oidc.groupsClaim)],
                    ['Scopes', settings.data.oidc.scopes?.length ? <span className="flex flex-wrap gap-1">{settings.data.oidc.scopes.map((s) => <Tag key={s}>{s}</Tag>)}</span> : undefined],
                    ['New users', settings.data.oidc.autoProvision ? 'Created at their first sign-in' : 'Must be added in k12r first'],
                  ]}
                />
              ) : (
                <p className="text-muted">Not configured. Users sign in with passwords set in k12r.</p>
              )}
            </Section>
          </>
        )}
      </PageBody>
    </>
  )
}
```

- [ ] **Step 5: Add the routes**

Em `web/src/app/router.tsx`, acrescente a `appRoutes` antes de `*`:

```tsx
  { path: 'profile', element: <ProfilePage /> },
  { path: 'settings', element: <RequireRole role="admin"><SettingsPage /></RequireRole> },
```

- [ ] **Step 6: Run the tests and the typecheck**

Run: `cd web && yarn typecheck && yarn test; cd ..`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add web/src
git commit -m "feat(web): add the profile and settings pages

People change their password, turn two-factor authentication on or
off, sign out other sessions and download a kubeconfig; admins see how
the manager is configured.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 14: Smoke com Playwright, README e verificação final

**Files:**
- Create: `web/playwright.config.ts`, `web/e2e/smoke.spec.ts`
- Modify: `web/package.json` (script `e2e`, dependência `@playwright/test`)
- Modify: `.github/workflows/web.yml`
- Modify: `README.md`

**Interfaces:**
- Consumes: o console inteiro (Tasks 1–13) e a build de `yarn build`.
- Produces: `yarn e2e` e `make web-e2e`, e o passo de smoke no CI.

- [ ] **Step 1: Install Playwright**

Pergunte ao usuário antes de baixar o navegador (~150 MB). Com o ok:

```bash
cd web
yarn add -D @playwright/test@^1.65.2
yarn playwright install chromium
cd ..
```

Em `web/package.json`, acrescente em `scripts`:

```json
    "e2e": "playwright test"
```

- [ ] **Step 2: Write the smoke tests**

`web/playwright.config.ts`:

```ts
import { defineConfig, devices } from '@playwright/test'

// Smoke tests run against the production build (vite preview) with the API
// mocked per test; the end-to-end suite against a real manager comes later.
export default defineConfig({
  testDir: 'e2e',
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? 'github' : 'list',
  use: { baseURL: 'http://localhost:4173', trace: 'retain-on-failure' },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: { command: 'yarn preview', url: 'http://localhost:4173', reuseExistingServer: !process.env.CI },
})
```

`web/e2e/smoke.spec.ts`:

```ts
import { expect, test, type Page } from '@playwright/test'

const me = {
  username: 'root',
  email: 'root@acme.com',
  authProvider: 'local',
  authMethod: 'session',
  roles: ['admin'],
  groups: [],
  clusters: ['dev'],
  mfaEnabled: true,
  mfaRequired: true,
  csrfToken: 'csrf',
}

const clusters = [
  { name: 'dev', phase: 'Connected', server: 'https://k12r.example.com/k8s/dev', accessible: true, kubernetesVersion: 'v1.36.2' },
  { name: 'prod-br', phase: 'Disconnected', server: 'https://k12r.example.com/k8s/prod-br', accessible: false },
]

async function fakeManager(page: Page, signedIn: boolean) {
  const errors: string[] = []
  page.on('pageerror', (e) => errors.push(e.message))
  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const key = `${req.method()} ${new URL(req.url()).pathname}`
    const json = (status: number, body?: unknown) =>
      route.fulfill({ status, contentType: 'application/json', body: body === undefined ? '' : JSON.stringify(body) })
    switch (key) {
      case 'GET /api/v1/me':
        return signedIn ? json(200, me) : json(401, { code: 'unauthenticated', message: 'authentication required' })
      case 'GET /api/v1/auth/providers':
        return json(200, { local: true, oidc: false })
      case 'POST /api/v1/auth/login':
        return json(200, { status: 'mfa_required' })
      case 'POST /api/v1/auth/mfa':
        signedIn = true
        return json(200, { status: 'ok' })
      case 'GET /api/v1/clusters':
        return json(200, { items: clusters })
      case 'GET /api/v1/users':
      case 'GET /api/v1/groups':
      case 'GET /api/v1/rolepermissions':
      case 'GET /api/v1/audit':
        return json(200, { items: [] })
      default:
        return json(404, { code: 'not_found', message: `not mocked: ${key}` })
    }
  })
  return errors
}

test('signs in with a TOTP code and returns to the page asked for', async ({ page }) => {
  const errors = await fakeManager(page, false)
  await page.goto('/clusters')
  await expect(page).toHaveURL(/\/login\?next=%2Fclusters$/)

  await page.getByLabel('Username').fill('root')
  await page.getByLabel('Password').fill('correct horse battery')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await page.getByLabel('Authentication code').fill('123456')
  await page.getByRole('button', { name: 'Verify' }).click()

  await expect(page).toHaveURL(/\/clusters$/)
  await expect(page.getByRole('table', { name: 'Clusters' })).toContainText('prod-br')
  expect(errors).toEqual([])
})

test('keeps the dark theme and finds a cluster with the command palette', async ({ page }) => {
  const errors = await fakeManager(page, true)
  await page.goto('/')
  await page.getByRole('button', { name: /^Theme:/ }).click()
  await page.getByRole('menuitemradio', { name: 'Dark' }).click()
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')
  await page.reload()
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')

  await page.keyboard.press('ControlOrMeta+k')
  await page.getByPlaceholder('Search clusters and pages…').fill('prod')
  await page.keyboard.press('Enter')
  await expect(page).toHaveURL(/\/clusters\/prod-br$/)
  await expect(page.getByRole('heading', { name: 'prod-br' })).toBeVisible()
  expect(errors).toEqual([])
})
```

- [ ] **Step 3: Run the smoke tests**

Run: `make web-e2e`
Expected: 2 testes PASS no Chromium.

- [ ] **Step 4: Add the smoke tests to CI**

Em `.github/workflows/web.yml`, depois do passo `Build`, acrescente:

```yaml
      - name: Install the Playwright browser
        run: yarn playwright install --with-deps chromium

      - name: Smoke tests
        run: yarn e2e
```

- [ ] **Step 5: Document the console**

Em `README.md`, atualize a linha **Estado atual** para dizer que a Fase 4 (API de gestão e console web) está pronta. Acrescente esta seção depois da seção de acesso de usuários:

````markdown
### Console web

O manager serve o console em `https://<external-url>/`. Pelo console você pode:

- entrar com senha + TOTP ou SSO;
- gerenciar clusters (com o comando de instalação do agente), usuários, grupos e permissões, com preview do RBAC aplicado;
- consultar o audit log com filtros compartilháveis pela URL;
- baixar um kubeconfig (a chave é gerada no navegador e só o CSR vai ao servidor).

O console é uma SPA React em `web/` (yarn), embutida no binário pelo pacote Go `web`:

```bash
make web-build build        # gera web/dist e compila o k12r com o console embutido
make web-test               # typecheck + testes unitários (Vitest)
make web-e2e                # smoke com Playwright (pede o Chromium na primeira vez)
```

Sem `make web-build`, o binário continua funcionando: a API e a CLI respondem, e `/` mostra
uma página pedindo a build do console.

Para desenvolver o console com hot reload contra um manager local:

```bash
go run ./cmd/k12r manager --metrics-secure=false --external-url https://localhost:8443
make web-dev                # http://localhost:5173
```

O dev server repassa `/api`, `/auth`, `/cli`, `/ca.crt` e `/k8s` ao manager (mude o alvo com
`K12R_API`). O SSO só funciona abrindo o manager direto, porque o IdP volta para o `--external-url`.
````

(O manager usa as mesmas variáveis de ambiente do `make run`, como `K12R_DATABASE_URL`.)

- [ ] **Step 6: Final verification**

Run:

```bash
make lint && make test
make web-test && make web-build && go build ./... && make web-e2e
```

Expected: tudo verde; `go test` não depende de Node.

Depois, com o ok do usuário para usar o kind (siga o README), suba o manager com a imagem nova (`make docker-build`, `kind load docker-image`, `make deploy`) e confira no navegador:

1. `/` sem sessão vai para `/login`. O admin inicial entra e, com `--require-mfa-for-admins`, cadastra o TOTP lendo o QR.
2. Cadastre um cluster: o comando do agente aparece e o evento `cluster.agent_token_viewed` entra no audit.
3. Crie uma permissão com preview e dê a um grupo. Na aba Access do cluster, a trilha `user → group → permission → cluster` aparece.
4. Em Meu perfil, baixe o kubeconfig e rode `KUBECONFIG=<arquivo> kubectl --context k12r-<cluster> get pods`.
5. `k12r login --server …` abre o login do console e volta para a CLI.
6. Alterne entre os temas claro e escuro e confira o contraste.
7. O console do navegador não mostra violações de CSP.

- [ ] **Step 7: Commit**

```bash
git add web/package.json web/yarn.lock web/playwright.config.ts web/e2e .github/workflows/web.yml README.md
git commit -m "test(web): add Playwright smoke tests and document the console

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```
