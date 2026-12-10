# k12r Phase 6b — Resource Browser, Logs and Terminal (Web Console) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** In the web console, a user with access to a cluster can browse its resources, read an object as YAML, follow pod logs, and open a terminal in a pod.

**Architecture:** Everything goes through the Phase 6a route `GET /api/v1/clusters/{cluster}/kube/<Kubernetes API path>` with the browser session (same RBAC, same audit as kubectl). Lists poll every few seconds (no watch: YAGNI). Logs use `fetch` with a streamed body. The terminal is a WebSocket to the exec subresource speaking the Kubernetes `v4.channel.k8s.io` protocol (binary frames, first byte = channel) rendered by xterm.js. Protocol and URL logic live in plain TS modules that tests drive with fakes; React components stay thin.

**Tech Stack:** React 19, react-router 7, TanStack Query 5, Tailwind, Radix, `yaml`, `@xterm/xterm` + `@xterm/addon-fit` (new), Vitest + Testing Library + `mockApi`.

**Spec:** `docs/superpowers/specs/2026-12-08-k12r-design.md` (section "Web terminal e browser de recursos", pages "Cluster → Recursos" and "Cluster → Terminal"). Backend: `docs/superpowers/plans/2026-12-10-k12r-phase6a-console-kube-access.md` (already merged).

## Global Constraints

- Node tooling: **yarn only** (never npm). Add dependencies with `yarn add`. Run everything from `web/`.
- UI copy in English, sentence case, verbs for actions; errors say what happened and what to do. Match existing components in `web/src/ui/` (`DataTable`, `Drawer`, `Select`, `Input`, `Field`, `Button`, `PageHeader`, `Tabs`, `EmptyState`, `ErrorBanner`, `Loading`, `StatusBadge`).
- The console never shows Secrets: the kind catalog has no Secrets entry, and the server refuses them anyway (403 `secrets_hidden`).
- The console route is read-only (GET). Do not add any write call to a cluster.
- CSP is `script-src 'self'`, `connect-src 'self' wss://<host>`: no inline scripts, no CDN, no `eval`. xterm must be bundled; use only the DOM renderer (no WebGL/canvas addons).
- Every task: `yarn typecheck && yarn test` must pass before committing; the last task also runs `yarn build`.
- Commits in English, ending with `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`. Do not push.
- Out of scope: watch streams, editing objects, port-forward, attach, terminal session recording, a terminal tab bar (each terminal opens in its own browser tab), checking `pods/exec` permission up front (the connect error says so).

## Server behaviour the UI relies on (Phase 6a)

| Case | What the browser sees |
|---|---|
| Console proxy refusal (secrets, proxy, bad path, upgrade other than exec) | 403 `metav1.Status` JSON: `{"kind":"Status","code":403,"reason":"Forbidden","message":"..."}` |
| No access to the cluster / cluster not connected | 403 / 503 `metav1.Status` |
| No session | 401 API error `{"code":"unauthenticated","message":...}` |
| Cluster RBAC denies | 403 `metav1.Status` from the API server |
| WebSocket without a valid `Origin` | 403 API error `bad_origin` before the upgrade |

Note `Status.code` is a **number**, while the API error `code` is a string.

## File Structure

| File | Responsibility |
|---|---|
| `web/src/lib/api.ts` | error parsing accepts `metav1.Status` bodies |
| `web/src/lib/kube.ts` | `kubePath`, `kubeList` hooks, `useNamespaces`, age and status helpers |
| `web/src/lib/kinds.ts` | catalog of browsable kinds with API path and columns |
| `web/src/features/resources/ResourcesPanel.tsx` | kind and namespace pickers, filter, table |
| `web/src/features/resources/ObjectDrawer.tsx` | YAML view and pod actions |
| `web/src/lib/logstream.ts` | streaming log reader |
| `web/src/features/resources/LogsPage.tsx` | log viewer page |
| `web/src/lib/exec.ts` | exec URL, channel frames, `ExecSession` |
| `web/src/features/resources/TerminalPage.tsx` | xterm.js page |
| `web/src/app/router.tsx` | routes `clusters/:name/logs/:ns/:pod` and `clusters/:name/terminal/:ns/:pod` |
| `web/src/features/clusters/ClusterDetailPage.tsx` | new "Resources" tab |
| `web/vite.config.ts` | proxy WebSocket upgrades in dev |
| `README.md` | short note |

---

### Task 1: Kube client helpers and the kind catalog

**Files:**
- Modify: `web/src/lib/api.ts`
- Create: `web/src/lib/kube.ts`, `web/src/lib/kinds.ts`, `web/src/lib/kube.test.ts`
- Test: `web/src/lib/api.test.ts` (extend if it exists, else add the case to `kube.test.ts`)

**Interfaces:**
- Consumes: `api`, `enc`, `ApiError` from `lib/api.ts`; `useQuery`.
- Produces:
  - `kubePath(cluster: string, apiPath: string): string` → `/api/v1/clusters/<cluster>/kube<apiPath>`.
  - `interface KubeObject { apiVersion?: string; kind?: string; metadata: { name: string; namespace?: string; creationTimestamp?: string; labels?: Record<string,string>; managedFields?: unknown; [k: string]: unknown }; [k: string]: unknown }`
  - `useKubeList(cluster: string, kind: KindDef, namespace: string, enabled?: boolean)` → TanStack query of `KubeObject[]`, `refetchInterval: 5000`.
  - `useNamespaces(cluster: string, enabled?: boolean)` → query of `string[]`.
  - `interface KindDef { id: string; label: string; path: string; namespaced: boolean; columns: { header: string; cell: (o: KubeObject) => string }[] }` and `export const kinds: KindDef[]`, `kindById(id: string): KindDef`.
  - `ageOf(o: KubeObject, now?: Date): string`; `podStatus(o: KubeObject): { phase: string; ready: string; restarts: number }`.

- [ ] **Step 1: Failing tests.** `web/src/lib/api.test.ts` case (or in `kube.test.ts`): a 403 whose body is `{"kind":"Status","code":403,"reason":"Forbidden","message":"the console does not show Secrets; use kubectl for them"}` makes `api.get` reject with an `ApiError` having `status 403`, `code 'Forbidden'`, and that message. Today `code` would be the number 403. Then `kube.test.ts`:

```ts
import { kubePath } from './kube'
import { kindById, kinds } from './kinds'
import { ageOf, podStatus } from './kube'

test('kubePath goes through the console route', () => {
  expect(kubePath('dev', '/api/v1/namespaces/a/pods')).toBe('/api/v1/clusters/dev/kube/api/v1/namespaces/a/pods')
  expect(kubePath('we ird', '/version')).toBe('/api/v1/clusters/we%20ird/kube/version')
})

test('the catalog has no secrets and every kind has a name column', () => {
  expect(kinds.map((k) => k.id)).not.toContain('secrets')
  for (const k of kinds) expect(k.columns.length).toBeGreaterThan(0)
  expect(kindById('pods').namespaced).toBe(true)
  expect(kindById('nodes').namespaced).toBe(false)
})

test('ageOf is compact', () => {
  const o = { metadata: { name: 'x', creationTimestamp: '2026-12-10T10:00:00Z' } }
  expect(ageOf(o, new Date('2026-12-10T12:30:00Z'))).toBe('2h')
  expect(ageOf(o, new Date('2026-12-13T12:00:00Z'))).toBe('3d')
  expect(ageOf({ metadata: { name: 'x' } })).toBe('—')
})

test('podStatus reads phase, readiness and restarts', () => {
  const pod = {
    metadata: { name: 'p' },
    status: {
      phase: 'Running',
      containerStatuses: [
        { ready: true, restartCount: 1 },
        { ready: false, restartCount: 2, state: { waiting: { reason: 'CrashLoopBackOff' } } },
      ],
    },
  }
  expect(podStatus(pod)).toEqual({ phase: 'CrashLoopBackOff', ready: '1/2', restarts: 3 })
  expect(podStatus({ metadata: { name: 'q' }, status: { phase: 'Pending' } })).toEqual({ phase: 'Pending', ready: '0/0', restarts: 0 })
})
```

- [ ] **Step 2: Run to see failure:** `cd web && yarn test src/lib` → fails (missing modules, wrong `code`).

- [ ] **Step 3: Implement.**
  - `api.ts`, in the `!res.ok` branch, accept both shapes:

```ts
    const err = (data ?? {}) as { code?: unknown; reason?: string; message?: string; details?: { causes?: Cause[] } }
    const code = typeof err.code === 'string' ? err.code : (err.reason ?? `http_${res.status}`)
    throw new ApiError(res.status, code, err.message ?? `The server answered ${res.status} ${res.statusText}.`, err.details?.causes ?? [])
```

  - `kube.ts`:

```ts
import { useQuery } from '@tanstack/react-query'
import { api, enc } from './api'
import type { KindDef } from './kinds'

export interface KubeObject {
  apiVersion?: string
  kind?: string
  metadata: { name: string; namespace?: string; creationTimestamp?: string; labels?: Record<string, string>; managedFields?: unknown; [k: string]: unknown }
  [k: string]: unknown
}

export const kubePath = (cluster: string, apiPath: string) => `/api/v1/clusters/${enc(cluster)}/kube${apiPath}`

const listPath = (kind: KindDef, namespace: string) =>
  kind.namespaced && namespace ? kind.path.replace('{ns}', `namespaces/${enc(namespace)}/`) : kind.path.replace('{ns}', '')

export function useKubeList(cluster: string, kind: KindDef, namespace: string, enabled = true) {
  return useQuery({
    queryKey: ['kube', cluster, kind.id, namespace],
    queryFn: ({ signal }) => api.get<{ items: KubeObject[] }>(kubePath(cluster, listPath(kind, namespace)), signal).then((l) => l.items ?? []),
    refetchInterval: 5000,
    enabled,
  })
}

export function useNamespaces(cluster: string, enabled = true) {
  return useQuery({
    queryKey: ['kube', cluster, 'namespace-names'],
    queryFn: ({ signal }) =>
      api.get<{ items: KubeObject[] }>(kubePath(cluster, '/api/v1/namespaces'), signal).then((l) => (l.items ?? []).map((o) => o.metadata.name).sort()),
    enabled,
    retry: false,
  })
}

export function ageOf(o: KubeObject, now: Date = new Date()): string {
  const t = o.metadata.creationTimestamp
  if (!t) return '—'
  const s = Math.max(0, Math.floor((now.getTime() - new Date(t).getTime()) / 1000))
  if (s < 60) return `${s}s`
  if (s < 3600) return `${Math.floor(s / 60)}m`
  if (s < 86400) return `${Math.floor(s / 3600)}h`
  return `${Math.floor(s / 86400)}d`
}

interface ContainerStatus { ready?: boolean; restartCount?: number; state?: { waiting?: { reason?: string }; terminated?: { reason?: string } } }

export function podStatus(o: KubeObject): { phase: string; ready: string; restarts: number } {
  const st = (o.status ?? {}) as { phase?: string; containerStatuses?: ContainerStatus[] }
  const cs = st.containerStatuses ?? []
  const stuck = cs.map((c) => c.state?.waiting?.reason ?? c.state?.terminated?.reason).find((r) => r && r !== 'Completed')
  return {
    phase: stuck ?? st.phase ?? 'Unknown',
    ready: `${cs.filter((c) => c.ready).length}/${cs.length}`,
    restarts: cs.reduce((n, c) => n + (c.restartCount ?? 0), 0),
  }
}
```

  - `kinds.ts`: `KindDef` as in Interfaces; `path` holds `{ns}` where the namespace segment goes, for example `'/api/v1/{ns}pods'`, `'/apis/apps/v1/{ns}deployments'`. Cluster-scoped kinds have no `{ns}`. Catalog (id, label, path): `pods` Pods `/api/v1/{ns}pods`; `deployments` `/apis/apps/v1/{ns}deployments`; `statefulsets`, `daemonsets` (apps/v1); `jobs`, `cronjobs` (`/apis/batch/v1/{ns}…`); `services`, `configmaps`, `events` (`/api/v1/{ns}…`); `ingresses` (`/apis/networking.k8s.io/v1/{ns}ingresses`); `nodes` (`/api/v1/nodes`, not namespaced); `namespaces` (`/api/v1/namespaces`, not namespaced). Columns: every kind starts with `Name`; add `Ready`/`Status`/`Restarts` for pods through `podStatus`; `Ready` (`status.readyReplicas ?? 0`/`spec.replicas`) for deployments and statefulsets; `Type`/`Cluster IP` for services; `Reason`/`Message` for events (`reason`, `message` are top-level fields); `Status` for nodes (Ready condition status → `Ready`/`NotReady`); everything ends with `Age` using `ageOf`. `kindById` throws on unknown ids, so route params are validated by callers with `kinds.find`.

- [ ] **Step 4: Run to see pass:** `yarn typecheck && yarn test src/lib`.
- [ ] **Step 5: Commit** `feat(web): add kube helpers and the resource kind catalog`.

---

### Task 2: Resources tab and object drawer

**Files:**
- Create: `web/src/features/resources/ResourcesPanel.tsx`, `web/src/features/resources/ObjectDrawer.tsx`, `web/src/features/resources/yaml.ts`, `web/src/features/resources/ResourcesPanel.test.tsx`
- Modify: `web/src/features/clusters/ClusterDetailPage.tsx`

**Interfaces:**
- Consumes: Task 1 (`kinds`, `useKubeList`, `useNamespaces`, `KubeObject`, `ageOf`), `yaml` (`stringify`), `DataTable`, `Drawer`, `Select`, `Input`.
- Produces:
  - `ResourcesPanel({ cluster }: { cluster: string })`. State in the URL search params so links are shareable: `kind` (default `pods`), `ns` (default `default`; empty string means all namespaces), `obj` (selected object name), `q` (filter).
  - `ObjectDrawer({ cluster, kind, object, onClose })` with an exported `objectYaml(o: KubeObject): string` from `yaml.ts` that drops `metadata.managedFields` before `stringify`.
  - Pod actions in the drawer and the table: links `/clusters/<cluster>/logs/<ns>/<pod>` and `/clusters/<cluster>/terminal/<ns>/<pod>` (the latter with `target="_blank"`); built in Tasks 3 and 4, but the links are rendered here so the panel has one owner. Until the routes exist they 404 inside the app; that is fine between tasks.

- [ ] **Step 1: Failing tests** in `ResourcesPanel.test.tsx` using `mockApi` and `renderRoutes` as other pages do (see `AccessRequestsPage.test.tsx` for `plain`/`admin` fixtures and `RequireAuth`). Mock:
  - `GET /api/v1/clusters/dev/kube/api/v1/namespaces` → `{items:[{metadata:{name:'default'}},{metadata:{name:'prod'}}]}`
  - `GET /api/v1/clusters/dev/kube/api/v1/namespaces/default/pods` → two pods (one `Running` 2/2, one with a container waiting `CrashLoopBackOff`)
  - `GET /api/v1/clusters/dev/kube/api/v1/pods` for the all-namespaces case.
  Cases:
  1. lists the pods with Name, Ready, Status, Restarts and Age, and the crashing pod shows `CrashLoopBackOff`;
  2. choosing "All namespaces" requests `/api/v1/pods` and adds a Namespace column;
  3. typing in the filter box hides rows whose name does not contain the text;
  4. switching the kind to Deployments requests `/apis/apps/v1/namespaces/default/deployments`;
  5. clicking a row opens the drawer (`?obj=<name>` in the URL) showing YAML that contains `kind: Pod` and does **not** contain `managedFields`, plus a `Logs` link with the right href and a `Terminal` link with `target="_blank"`;
  6. a 403 from the cluster (`reply(403, {kind:'Status',code:403,reason:'Forbidden',message:'pods is forbidden: ...'})`) shows the message in an `ErrorBanner` with a retry;
  7. if the namespaces call fails (403), the namespace control becomes a text input and listing still works for the typed namespace.

- [ ] **Step 2: Run to see failure:** `yarn test src/features/resources`.

- [ ] **Step 3: Implement.** `ResourcesPanel`:
  - Reads `kind`, `ns`, `obj`, `q` from `useSearchParams`; updates with `setParams(next, { replace: true })`, dropping defaults to keep URLs short.
  - Toolbar: `Select` for kind (all `kinds`), namespace `Select` (options: `All namespaces` plus `useNamespaces` names; hidden for non-namespaced kinds), `Input` filter with `aria-label="Filter by name"`.
  - If `useNamespaces` is in error, render `<Input aria-label="Namespace" />` instead of the select.
  - Table: `DataTable` with the kind's columns (first column is a button-styled name that sets `obj`; add a `Namespace` column when `ns === ''` and the kind is namespaced); rows filtered by `q` (case-insensitive substring of `metadata.name`), sorted by name. Empty state: `No <label> in <ns>` with a hint to change namespace.
  - Selected object found by `metadata.name` (and namespace when all namespaces are shown: use `obj=<ns>/<name>` in that case).
  - Show `ErrorBanner` on query error with `onRetry`, `Loading` while pending.
  `ObjectDrawer`: `Drawer` with title `<kind label> / <name>`, body `<pre className="font-mono text-xs whitespace-pre-wrap">` of `objectYaml`, with the `CopyButton` from `ui/CopyButton.tsx` (read its props first). For `pods` it also renders the two action links as `buttonClass()` links.
  - `ClusterDetailPage.tsx`: add `{summary?.accessible && <Tab value="resources">Resources</Tab>}` after Overview/Access and a matching `TabPanel` rendering `<ResourcesPanel cluster={name} />`. The existing `?tab=` handling keeps working; the panel's own params (`kind`, `ns`, `obj`, `q`) share the same search params, so when the tab changes `setParams` already replaces everything, which is what we want.

- [ ] **Step 4: Run:** `yarn typecheck && yarn test`.
- [ ] **Step 5: Commit** `feat(web): browse cluster resources from the console`.

---

### Task 3: Pod logs

**Files:**
- Create: `web/src/lib/logstream.ts`, `web/src/lib/logstream.test.ts`, `web/src/features/resources/LogsPage.tsx`, `web/src/features/resources/LogsPage.test.tsx`
- Modify: `web/src/app/router.tsx`

**Interfaces:**
- Consumes: `kubePath`, `ApiError`, `enc`, `useKubeList` is not used; the pod itself is read with `api.get<KubeObject>(kubePath(cluster, '/api/v1/namespaces/<ns>/pods/<pod>'))`.
- Produces:
  - `streamLog(url: string, opts: { signal: AbortSignal; onText: (chunk: string) => void }): Promise<void>` — resolves when the stream ends, rejects with `ApiError` for non-2xx, resolves quietly on abort.
  - `appendLines(buffer: string[], chunk: string, carry: string, max: number): { lines: string[]; carry: string }` — splits on `\n`, keeps an unfinished last line in `carry`, trims to the last `max` lines.
  - Route `clusters/:name/logs/:ns/:pod` rendering `LogsPage`, query params `container` and `previous=1`.

- [ ] **Step 1: Failing tests.** `logstream.test.ts`:

```ts
import { appendLines, streamLog } from './logstream'

test('appendLines keeps a partial last line for the next chunk', () => {
  let r = appendLines([], 'one\ntwo\nthr', '', 100)
  expect(r).toEqual({ lines: ['one', 'two'], carry: 'thr' })
  r = appendLines(r.lines, 'ee\nfour\n', r.carry, 100)
  expect(r).toEqual({ lines: ['one', 'two', 'three', 'four'], carry: '' })
})

test('appendLines keeps only the last max lines', () => {
  const r = appendLines(['a', 'b'], 'c\nd\n', '', 3)
  expect(r.lines).toEqual(['b', 'c', 'd'])
})

test('streamLog delivers chunks and ends with the body', async () => {
  const enc = new TextEncoder()
  const body = new ReadableStream({ start(c) { c.enqueue(enc.encode('hello\n')); c.enqueue(enc.encode('world\n')); c.close() } })
  vi.stubGlobal('fetch', vi.fn(async () => new Response(body, { status: 200 })))
  const got: string[] = []
  await streamLog('/x', { signal: new AbortController().signal, onText: (t) => got.push(t) })
  expect(got.join('')).toBe('hello\nworld\n')
})

test('streamLog turns a Status body into an ApiError', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ kind: 'Status', code: 403, reason: 'Forbidden', message: 'pods/log is forbidden' }), { status: 403 })))
  await expect(streamLog('/x', { signal: new AbortController().signal, onText: () => {} })).rejects.toMatchObject({ status: 403, message: 'pods/log is forbidden' })
})

test('streamLog resolves quietly when aborted', async () => {
  const ctl = new AbortController()
  vi.stubGlobal('fetch', vi.fn(async (_u: string, init: RequestInit) => {
    await new Promise((_, rej) => init.signal?.addEventListener('abort', () => rej(new DOMException('aborted', 'AbortError'))))
  }))
  const p = streamLog('/x', { signal: ctl.signal, onText: () => {} })
  ctl.abort()
  await expect(p).resolves.toBeUndefined()
})
```

`LogsPage.test.tsx` (mock `GET .../pods/web-1` with two containers `app`,`sidecar`, and stub `fetch` for the log URL by a `mockApi` handler returning a `Response` with a streamed body): shows lines, shows a container select defaulting to the first container, changing it re-requests with `container=sidecar`, the `Previous container` checkbox adds `previous=true`, `Pause` stops appending new text, and an error shows an `ErrorBanner`.

- [ ] **Step 2: Run to see failure.**

- [ ] **Step 3: Implement.** `logstream.ts`:

```ts
import { ApiError } from './api'

export function appendLines(buffer: string[], chunk: string, carry: string, max: number): { lines: string[]; carry: string } {
  const parts = (carry + chunk).split('\n')
  const rest = parts.pop() ?? ''
  const lines = buffer.concat(parts)
  return { lines: lines.length > max ? lines.slice(lines.length - max) : lines, carry: rest }
}

export async function streamLog(url: string, opts: { signal: AbortSignal; onText: (chunk: string) => void }): Promise<void> {
  try {
    const res = await fetch(url, { credentials: 'same-origin', signal: opts.signal, headers: { Accept: 'text/plain' } })
    if (!res.ok) {
      const text = await res.text()
      let body: { code?: unknown; reason?: string; message?: string } = {}
      try { body = JSON.parse(text) } catch { /* not JSON */ }
      throw new ApiError(res.status, typeof body.code === 'string' ? body.code : (body.reason ?? `http_${res.status}`), body.message ?? text.slice(0, 200))
    }
    if (!res.body) return
    const reader = res.body.pipeThrough(new TextDecoderStream()).getReader()
    for (;;) {
      const { done, value } = await reader.read()
      if (done) return
      opts.onText(value)
    }
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') return
    throw e
  }
}
```

  `LogsPage`: header `PageHeader` back link to `/clusters/<name>?tab=resources`, title `<pod>`, context `<ns> · logs`. Controls row: container `Select` (from the pod's `spec.containers` and `spec.initContainers`), `Checkbox` "Previous container", `Button` Pause/Resume, `Button` "Download" (blob of the current lines through `lib/download.ts`; read it for its helper), a "Follow" toggle that keeps the view scrolled to the bottom (on by default; scrolling up turns it off). Effect keyed on `[container, previous]`: abort the old stream, clear lines, start `streamLog(kubePath(cluster, '/api/v1/namespaces/<ns>/pods/<pod>/log') + '?follow=true&tailLines=500&container=…&previous=…', …)`; `onText` appends with `appendLines(…, 5000)` unless paused (paused chunks are dropped, shown by a "Paused: new lines are skipped" note). On end, show "Stream ended" in muted text; on error, `ErrorBanner` with Retry (increment a `attempt` state). `<pre aria-label="Log output" className="… font-mono text-xs overflow-auto h-[calc(100vh-14rem)]">`. Route in `router.tsx`: `{ path: 'clusters/:name/logs/:ns/:pod', element: <LogsPage /> }` before the `clusters/:name/edit` route is irrelevant (distinct paths); place it next to the other cluster routes.

- [ ] **Step 4: Run:** `yarn typecheck && yarn test`.
- [ ] **Step 5: Commit** `feat(web): stream pod logs in the console`.

---

### Task 4: Terminal, dev proxy, docs and final check

**Files:**
- Create: `web/src/lib/exec.ts`, `web/src/lib/exec.test.ts`, `web/src/features/resources/TerminalPage.tsx`, `web/src/features/resources/TerminalPage.test.tsx`
- Modify: `web/package.json`, `web/yarn.lock` (via `yarn add`), `web/vite.config.ts`, `web/src/app/router.tsx`, `README.md`

**Interfaces:**
- Consumes: `kubePath`, `KubeObject`; `@xterm/xterm` (`Terminal`), `@xterm/addon-fit` (`FitAddon`), `@xterm/xterm/css/xterm.css`.
- Produces:
  - `execUrl(loc: { protocol: string; host: string }, cluster: string, ns: string, pod: string, container: string, command: string[]): string`
  - `encodeInput(text: string): Uint8Array`, `encodeResize(cols: number, rows: number): Uint8Array`, `decodeFrame(data: ArrayBuffer): { channel: number; text: string; bytes: Uint8Array }`
  - `class ExecSession` with constructor `(url: string, handlers: { onOutput(bytes: Uint8Array): void; onStatus(text: string, ok: boolean): void; onClose(reason: 'exit' | 'closed' | 'error'): void }, wsFactory?: (url: string, protocols: string[]) => WebSocket)`, methods `sendInput(text)`, `resize(cols, rows)`, `close()`.
  - Route `clusters/:name/terminal/:ns/:pod`, query `container`.

Protocol (Kubernetes `v4.channel.k8s.io`): subprotocol list `['v4.channel.k8s.io']`; each message is binary, first byte is the channel: `0` stdin (client → server), `1` stdout, `2` stderr, `3` error/status (JSON `metav1.Status`; `status: "Success"` means the process exited cleanly), `4` resize (client → server, JSON `{"Width":cols,"Height":rows}`). With `tty=true` the server sends stderr merged into stdout.

- [ ] **Step 1: Failing tests.** `exec.test.ts`:

```ts
import { decodeFrame, encodeInput, encodeResize, execUrl, ExecSession } from './exec'

class FakeSocket {
  static last: FakeSocket
  binaryType = ''
  readyState = 0
  sent: Uint8Array[] = []
  onopen: (() => void) | null = null
  onmessage: ((e: { data: ArrayBuffer }) => void) | null = null
  onclose: ((e: { code: number }) => void) | null = null
  onerror: (() => void) | null = null
  constructor(public url: string, public protocols: string[]) { FakeSocket.last = this }
  send(d: Uint8Array) { this.sent.push(d) }
  close() { this.readyState = 3; this.onclose?.({ code: 1000 }) }
}
const frame = (channel: number, text: string) => { const b = new TextEncoder().encode(text); const o = new Uint8Array(b.length + 1); o[0] = channel; o.set(b, 1); return o.buffer }
const factory = (u: string, p: string[]) => new FakeSocket(u, p) as unknown as WebSocket

test('execUrl asks for a tty shell on the console route', () => {
  const u = new URL(execUrl({ protocol: 'https:', host: 'k12r.test' }, 'dev', 'a', 'web-1', 'app', ['/bin/sh']))
  expect(u.protocol).toBe('wss:')
  expect(u.host).toBe('k12r.test')
  expect(u.pathname).toBe('/api/v1/clusters/dev/kube/api/v1/namespaces/a/pods/web-1/exec')
  expect(u.searchParams.getAll('command')).toEqual(['/bin/sh'])
  expect(u.searchParams.get('container')).toBe('app')
  for (const k of ['stdin', 'stdout', 'tty']) expect(u.searchParams.get(k)).toBe('true')
  expect(u.searchParams.get('stderr')).toBeNull()
  expect(new URL(execUrl({ protocol: 'http:', host: 'x' }, 'dev', 'a', 'p', '', ['sh'])).protocol).toBe('ws:')
})

test('frames carry the channel in the first byte', () => {
  expect([...encodeInput('ls')]).toEqual([0, 108, 115])
  const r = encodeResize(80, 24)
  expect(r[0]).toBe(4)
  expect(JSON.parse(new TextDecoder().decode(r.slice(1)))).toEqual({ Width: 80, Height: 24 })
  expect(decodeFrame(frame(1, 'hi'))).toMatchObject({ channel: 1, text: 'hi' })
})

test('ExecSession wires output, input, resize and the exit status', () => {
  const out: string[] = [], status: [string, boolean][] = [], closed: string[] = []
  const s = new ExecSession('wss://x/exec', {
    onOutput: (b) => out.push(new TextDecoder().decode(b)),
    onStatus: (t, ok) => status.push([t, ok]),
    onClose: (r) => closed.push(r),
  }, factory)
  const ws = FakeSocket.last
  expect(ws.protocols).toEqual(['v4.channel.k8s.io'])
  expect(ws.binaryType).toBe('arraybuffer')
  ws.readyState = 1
  ws.onopen?.()
  s.sendInput('ls\n')
  s.resize(100, 30)
  expect(ws.sent.some((m) => m[0] === 0)).toBe(true)
  expect(ws.sent.some((m) => m[0] === 4)).toBe(true)
  ws.onmessage?.({ data: frame(1, 'out') })
  ws.onmessage?.({ data: frame(3, JSON.stringify({ status: 'Success' })) })
  expect(out).toEqual(['out'])
  expect(status).toEqual([['', true]])
  ws.close()
  expect(closed).toEqual(['exit'])
})

test('a failure status is reported with its message and closes as an error', () => {
  const status: [string, boolean][] = [], closed: string[] = []
  new ExecSession('wss://x/exec', { onOutput: () => {}, onStatus: (t, ok) => status.push([t, ok]), onClose: (r) => closed.push(r) }, factory)
  const ws = FakeSocket.last
  ws.onmessage?.({ data: frame(3, JSON.stringify({ status: 'Failure', message: 'command terminated with exit code 1' })) })
  ws.close()
  expect(status).toEqual([['command terminated with exit code 1', false]])
  expect(closed).toEqual(['exit'])
})

test('a socket that closes before any status is "closed"; an error event is "error"', () => {
  const closed: string[] = []
  new ExecSession('wss://x/exec', { onOutput: () => {}, onStatus: () => {}, onClose: (r) => closed.push(r) }, factory)
  FakeSocket.last.close()
  new ExecSession('wss://x/exec', { onOutput: () => {}, onStatus: () => {}, onClose: (r) => closed.push(r) }, factory)
  FakeSocket.last.onerror?.()
  expect(closed).toEqual(['closed', 'error'])
})
```

`TerminalPage.test.tsx`: `vi.mock('@xterm/xterm', …)` and `vi.mock('@xterm/addon-fit', …)` with minimal fakes (`Terminal` with `open`, `loadAddon`, `write`, `onData`, `onResize`, `dispose`, `cols`, `rows`; `FitAddon` with `fit`, `proposeDimensions`), `vi.mock('@/lib/exec')` partially so `ExecSession` is a spy class. Mock `GET /api/v1/clusters/dev/kube/api/v1/namespaces/a/pods/web-1` with two containers. Cases: renders a container select and a shell select (`/bin/sh` default, `/bin/bash`), `Connect` starts a session with the right URL; output from the session is written to the terminal; typing (`onData`) is sent as input; `Disconnect` closes it; a close with reason `error` shows a message mentioning that the terminal may be blocked by permissions (`pods/exec`) and a `Reconnect` button.

- [ ] **Step 2: Run to see failure:** `yarn test src/lib/exec src/features/resources/Terminal`.

- [ ] **Step 3: Implement.**
  - `yarn add @xterm/xterm @xterm/addon-fit` (never npm). Check `web/scripts/fence-node-modules.mjs` still runs on install.
  - `exec.ts`:

```ts
import { kubePath } from './kube'

const PROTOCOL = 'v4.channel.k8s.io'
const STDIN = 0, STDOUT = 1, STDERR = 2, ERROR = 3, RESIZE = 4

export function execUrl(loc: { protocol: string; host: string }, cluster: string, ns: string, pod: string, container: string, command: string[]): string {
  const q = new URLSearchParams()
  for (const c of command) q.append('command', c)
  if (container) q.set('container', container)
  q.set('stdin', 'true')
  q.set('stdout', 'true')
  q.set('tty', 'true')
  const scheme = loc.protocol === 'https:' ? 'wss' : 'ws'
  const path = kubePath(cluster, `/api/v1/namespaces/${encodeURIComponent(ns)}/pods/${encodeURIComponent(pod)}/exec`)
  return `${scheme}://${loc.host}${path}?${q}`
}

function frame(channel: number, payload: Uint8Array): Uint8Array {
  const out = new Uint8Array(payload.length + 1)
  out[0] = channel
  out.set(payload, 1)
  return out
}

export const encodeInput = (text: string) => frame(STDIN, new TextEncoder().encode(text))
export const encodeResize = (cols: number, rows: number) => frame(RESIZE, new TextEncoder().encode(JSON.stringify({ Width: cols, Height: rows })))

export function decodeFrame(data: ArrayBuffer): { channel: number; text: string; bytes: Uint8Array } {
  const all = new Uint8Array(data)
  const bytes = all.slice(1)
  return { channel: all[0] ?? -1, text: new TextDecoder().decode(bytes), bytes }
}

export interface ExecHandlers {
  onOutput(bytes: Uint8Array): void
  onStatus(text: string, ok: boolean): void
  onClose(reason: 'exit' | 'closed' | 'error'): void
}

export class ExecSession {
  private ws: WebSocket
  private finished = false
  private ended = false

  constructor(url: string, private h: ExecHandlers, wsFactory: (url: string, protocols: string[]) => WebSocket = (u, p) => new WebSocket(u, p)) {
    this.ws = wsFactory(url, [PROTOCOL])
    this.ws.binaryType = 'arraybuffer'
    this.ws.onmessage = (e) => {
      const f = decodeFrame(e.data as ArrayBuffer)
      if (f.channel === STDOUT || f.channel === STDERR) this.h.onOutput(f.bytes)
      else if (f.channel === ERROR) this.status(f.text)
    }
    this.ws.onerror = () => this.end('error')
    this.ws.onclose = () => this.end(this.finished ? 'exit' : 'closed')
  }

  private status(text: string) {
    this.finished = true
    try {
      const s = JSON.parse(text) as { status?: string; message?: string }
      this.h.onStatus(s.status === 'Success' ? '' : (s.message ?? 'The command failed.'), s.status === 'Success')
    } catch {
      this.h.onStatus(text, false)
    }
  }

  private end(reason: 'exit' | 'closed' | 'error') {
    if (this.ended) return
    this.ended = true
    this.h.onClose(reason)
  }

  private send(b: Uint8Array) {
    if (this.ws.readyState === 1) this.ws.send(b) // OPEN
  }

  sendInput(text: string) { this.send(encodeInput(text)) }
  resize(cols: number, rows: number) { this.send(encodeResize(cols, rows)) }
  close() { this.ws.close() }
}
```

  `send` compares with the literal `1` (OPEN) so tests do not depend on a global `WebSocket`; the test's fake sets `readyState = 1` before `onopen`.
  - `TerminalPage.tsx`: reads `name`, `ns`, `pod` from params and `container` from the search params; fetches the pod with `api.get<KubeObject>(kubePath(…))` for container names; controls bar: container `Select`, shell `Select` (`/bin/sh`, `/bin/bash`), `Button` Connect/Disconnect/Reconnect; a status line (`Connecting…`, `Connected`, `Session ended`, or the error). The terminal host is `<div ref className="h-[calc(100vh-12rem)] bg-black p-2">`. On Connect: create `new Terminal({ cursorBlink: true, fontFamily: 'IBM Plex Mono, monospace', fontSize: 13, theme: { background: '#0b0d10' } })`, `FitAddon`, `open(host)`, `fit()`, then `new ExecSession(execUrl(window.location, …), {…})`; `term.onData` → `sendInput`; `term.onResize({cols,rows})` → `resize`; on socket open send an initial `resize(term.cols, term.rows)`; a `ResizeObserver` on the host calls `fit()`. `onOutput` → `term.write(bytes)`. `onClose('error')` → message `Could not open the terminal. You may lack permission to run commands in this pod (pods/exec), or the pod is not running.`; `onClose('closed')` without an earlier status → `The connection closed.`; `onClose('exit')` → `Session ended.` plus the failure text if any. Unmount cleanup closes the session and disposes the terminal. Import `@xterm/xterm/css/xterm.css` in this file (Vite handles it; the CSP allows `style-src 'self'`).
  - Route in `router.tsx`: `{ path: 'clusters/:name/terminal/:ns/:pod', element: <TerminalPage /> }`.
  - `vite.config.ts`: add `ws: true` to every proxy entry (`{ target, changeOrigin: true, secure: false, ws: true, headers: … }`) so `/api/v1/clusters/…/exec` upgrades pass in dev; the dev origin header already equals the manager's external URL.
  - README (Portuguese, in the section added in 6a): one paragraph saying the console now has "Resources" in the cluster page (pods, workloads, services, events; no Secrets), pod logs and terminal; terminals need `pods/exec` in the user's cluster RBAC and the dev server needs `ws: true` (already set).

- [ ] **Step 4: Full check.**

Run: `cd web && yarn typecheck && yarn test && yarn build`
Expected: all green; `yarn build` output must not include a separate `eval`/inline script (the `scripts/keep-dist.mjs` step still passes).
Then from the repo root: `go build ./... && go test ./internal/api/... -count=1` (the embedded `web/dist` must still be served; `spa_test` covers it).

- [ ] **Step 5: Commit** `feat(web): open pod terminals with xterm.js and document the resource browser`.
