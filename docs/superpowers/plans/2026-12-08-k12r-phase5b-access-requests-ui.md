# k12r Phase 5b — Access Requests UI Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add the "Access requests" area to the web console: ask for temporary access, follow your requests, and approve, deny, revoke or cancel them, with a pending-review badge in the navigation and a review list on the overview.

**Architecture:** A new feature folder `web/src/features/access/` (list with tabs, request form, detail page, decision dialog) on top of the existing UI kit and `api` client. Server state goes through TanStack Query hooks in `web/src/lib/accessrequests.ts`. All permission decisions come from the server (`canReview`, `canRevoke` on each request); the UI never recomputes who may approve.

**Tech Stack:** React 19, react-router 7, TanStack Query 5, Tailwind 4 tokens, Radix (Dialog, Tabs), Vitest + Testing Library. Yarn only.

**Spec:** `docs/superpowers/specs/2026-12-08-k12r-design.md` (section 5, "Access Requests" page). API contract: `docs/superpowers/plans/2026-12-08-k12r-phase5a-access-requests-api.md` (must be merged first).

## Global Constraints

- Use `yarn` (never npm). Commands run from `web/`: `yarn typecheck`, `yarn test [filter]`, `yarn build`.
- Commit messages in English, ending with `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`.
- Visual direction "Operacional sóbrio": reuse `src/ui/*` and the existing tokens (`text-muted`, `border-line`, `bg-surface`, `StatusBadge`, `Tag`); no new colors or fonts. Sentence case; buttons say what they do ("Approve", "Deny", "Revoke access", "Cancel request", "Request access"); the same action keeps the same name in dialogs and toasts. Errors say what happened and what to do; empty states invite an action.
- Status is always color plus words (`StatusBadge`).
- Accessibility floor: every control has a label, dialogs trap focus (Radix), keyboard reachable, nothing relies on hover.
- No Playwright. Tests are Vitest with `mockApi` (see `src/test/mockApi.ts`); a route key is `"METHOD /path"` without the query string, and a handler receives `(body, url)`.
- API values: `duration` arrives as a Go duration (`"2h0m0s"`); show it with `prettyDuration`. Send durations as whole seconds (`"7200s"`).
- Out of scope: notifications, the CLI, deleting old requests, a "request access" link on the permission page.

## File Structure

| File | Responsibility |
|---|---|
| `web/src/lib/types.ts` | `AccessRequest`, `AccessRequestState`, `RequestablePermission` |
| `web/src/lib/duration.ts` (+test) | parse and format durations |
| `web/src/lib/accessrequests.ts` | query and mutation hooks, `usePendingReviews` |
| `web/src/ui/Status.tsx` | `requestTone(state)` |
| `web/src/test/fixtures.ts` | `request()` and `offer()` fixtures |
| `web/src/features/access/TagList.tsx` | tag list used by several pages |
| `web/src/features/access/AccessRequestsPage.tsx` (+test) | tabs: my requests, to review, all |
| `web/src/features/access/RequestAccessPage.tsx` (+test) | request form |
| `web/src/features/access/DecisionDialog.tsx` | comment dialog for approve, deny, revoke, cancel |
| `web/src/features/access/AccessRequestDetailPage.tsx` (+test) | one request and its actions |
| `web/src/app/nav.ts`, `Shell.tsx`, `Shell.test.tsx`, `router.tsx` | nav item, badge, routes |
| `web/src/features/overview/OverviewPage.tsx` (+test) | "Waiting for your review" section |
| `README.md` | one bullet in "Console web" |

---

### Task 1: Types, duration helpers, hooks

**Files:**
- Modify: `web/src/lib/types.ts` (append), `web/src/ui/Status.tsx`, `web/src/test/fixtures.ts`
- Create: `web/src/lib/duration.ts`, `web/src/lib/duration.test.ts`, `web/src/lib/accessrequests.ts`

**Interfaces:**
- Produces:
  - `type AccessRequestState`, `interface AccessRequest`, `interface RequestablePermission` (mirror `internal/apitypes`)
  - `parseDuration(input: string): number | null` (milliseconds), `formatDuration(ms: number): string`, `prettyDuration(goDuration: string): string`
  - `type Scope = 'mine' | 'review' | 'all'`, `requestsKey`, `useAccessRequests(scope, opts?)`, `useAccessRequest(name)`, `useRequestable()`, `useCreateRequest()`, `type Verb = 'approve' | 'deny' | 'revoke'`, `useDecide(verb)`, `usePendingReviews(): number`
  - `requestTone(state: string): Tone`
  - fixtures `request(over?: Partial<AccessRequest>): AccessRequest`, `offer(over?): RequestablePermission`

- [ ] **Step 1: Write the failing test** — `web/src/lib/duration.test.ts`:

```ts
import { formatDuration, parseDuration, prettyDuration } from './duration'

test('parses what people type and what the API sends', () => {
  expect(parseDuration('2h')).toBe(7_200_000)
  expect(parseDuration('90m')).toBe(5_400_000)
  expect(parseDuration('1h30m')).toBe(5_400_000)
  expect(parseDuration(' 1.5h ')).toBe(5_400_000)
  expect(parseDuration('2h0m0s')).toBe(7_200_000)
  expect(parseDuration('45S')).toBe(45_000)
})

test('rejects anything that is not a positive duration', () => {
  for (const bad of ['', 'soon', '0s', '-1h', '2', 'h', '1d', '1h 30m']) expect(parseDuration(bad)).toBeNull()
})

test('formats durations compactly', () => {
  expect(formatDuration(5_400_000)).toBe('1h 30m')
  expect(formatDuration(7_200_000)).toBe('2h')
  expect(formatDuration(30_000)).toBe('30s')
  expect(formatDuration(0)).toBe('0s')
})

test('prettyDuration shortens Go durations and leaves unknown text alone', () => {
  expect(prettyDuration('2h0m0s')).toBe('2h')
  expect(prettyDuration('30m0s')).toBe('30m')
  expect(prettyDuration('1h30m0s')).toBe('1h 30m')
  expect(prettyDuration('whenever')).toBe('whenever')
})
```

- [ ] **Step 2: Run it to see it fail**

Run: `cd web && yarn test src/lib/duration.test.ts`
Expected: FAIL (`Cannot find module './duration'`).

- [ ] **Step 3: Implement.** `web/src/lib/duration.ts`:

```ts
const unit = { h: 3_600_000, m: 60_000, s: 1_000 } as const

// parseDuration reads "30m", "2h", "1h30m" or a Go duration such as "2h0m0s"
// and returns milliseconds, or null when it is not a positive duration.
export function parseDuration(input: string): number | null {
  const s = input.trim().toLowerCase()
  if (!/^(\d+(\.\d+)?[hms])+$/.test(s)) return null
  let ms = 0
  for (const m of s.matchAll(/(\d+(?:\.\d+)?)([hms])/g)) ms += parseFloat(m[1]!) * unit[m[2] as keyof typeof unit]
  return ms > 0 ? ms : null
}

export function formatDuration(ms: number): string {
  const total = Math.round(ms / 1000)
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  return [h && `${h}h`, m && `${m}m`, s && `${s}s`].filter(Boolean).join(' ') || '0s'
}

// prettyDuration shows a Go duration ("2h0m0s") the way people write it ("2h").
export function prettyDuration(goDuration: string): string {
  const ms = parseDuration(goDuration)
  return ms === null ? goDuration : formatDuration(ms)
}
```

Append to `web/src/lib/types.ts`:

```ts
export type AccessRequestState = 'Pending' | 'Approved' | 'Denied' | 'Expired' | 'Revoked'

export interface AccessRequest {
  name: string
  user: string
  rolePermission: string
  clusters: string[]
  duration: string
  reason: string
  state: AccessRequestState
  message?: string
  createdAt: string
  reviewedBy?: string
  reviewComment?: string
  reviewedAt?: string
  expiresAt?: string
  canReview: boolean
  canRevoke: boolean
}

export interface RequestablePermission {
  name: string
  description?: string
  clusters: string[]
  namespaces: string[]
  maxDuration: string
  approvers: string[]
}
```

Add to `web/src/ui/Status.tsx`:

```tsx
export function requestTone(state: string): Tone {
  switch (state) {
    case 'Pending':
      return 'warn'
    case 'Approved':
      return 'ok'
    case 'Denied':
      return 'danger'
    default:
      return 'idle' // Expired, Revoked
  }
}
```

Add to `web/src/test/fixtures.ts` (extend the first import to `import type { AccessRequest, ClusterSummary, Me, RequestablePermission } from '@/lib/types'`):

```ts
export const request = (over: Partial<AccessRequest> = {}): AccessRequest => ({
  name: 'alice-prod-view-x7k2',
  user: 'alice',
  rolePermission: 'prod-view',
  clusters: ['dev'],
  duration: '2h0m0s',
  reason: 'INC-1234 investigation',
  state: 'Pending',
  createdAt: '2026-12-08T11:00:00Z',
  canReview: false,
  canRevoke: false,
  ...over,
})

export const offer = (over: Partial<RequestablePermission> = {}): RequestablePermission => ({
  name: 'prod-view',
  description: 'Read-only access to production',
  clusters: ['dev'],
  namespaces: ['default'],
  maxDuration: '4h0m0s',
  approvers: ['bob', 'group:leads'],
  ...over,
})
```

Create `web/src/lib/accessrequests.ts`:

```ts
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api, enc } from './api'
import type { AccessRequest, List, RequestablePermission } from './types'

export type Scope = 'mine' | 'review' | 'all'
export type Verb = 'approve' | 'deny' | 'revoke'

export const requestsKey = ['accessrequests'] as const

// useAccessRequests lists requests: "mine" are yours, "review" are those you
// may decide (never your own), "all" is for admins and viewers.
export function useAccessRequests(scope: Scope, opts: { state?: string; enabled?: boolean; refetchInterval?: number } = {}) {
  const qs = new URLSearchParams({ scope })
  if (opts.state) qs.set('state', opts.state)
  return useQuery({
    queryKey: [...requestsKey, 'list', scope, opts.state ?? ''],
    queryFn: ({ signal }) => api.get<List<AccessRequest>>(`/api/v1/accessrequests?${qs}`, signal).then((l) => l.items),
    enabled: opts.enabled ?? true,
    refetchInterval: opts.refetchInterval,
  })
}

export function useAccessRequest(name: string) {
  return useQuery({
    queryKey: [...requestsKey, 'one', name],
    queryFn: ({ signal }) => api.get<AccessRequest>(`/api/v1/accessrequests/${enc(name)}`, signal),
  })
}

export function useRequestable() {
  return useQuery({
    queryKey: ['requestable'],
    queryFn: ({ signal }) => api.get<List<RequestablePermission>>('/api/v1/requestable-permissions', signal).then((l) => l.items),
  })
}

export function useCreateRequest() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (body: { rolePermission: string; duration: string; reason: string }) =>
      api.post<AccessRequest>('/api/v1/accessrequests', body),
    onSuccess: (saved) => {
      qc.setQueryData([...requestsKey, 'one', saved.name], saved)
      void qc.invalidateQueries({ queryKey: [...requestsKey, 'list'] })
    },
  })
}

export function useDecide(verb: Verb) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ name, comment }: { name: string; comment: string }) =>
      api.post<AccessRequest>(`/api/v1/accessrequests/${enc(name)}/${verb}`, { comment }),
    onSuccess: (saved) => {
      qc.setQueryData([...requestsKey, 'one', saved.name], saved)
      void qc.invalidateQueries({ queryKey: [...requestsKey, 'list'] })
    },
  })
}

// usePendingReviews counts the requests waiting for the signed-in user; it
// refreshes every 30 seconds so the navigation badge stays honest.
export function usePendingReviews(): number {
  return useAccessRequests('review', { state: 'Pending', refetchInterval: 30_000 }).data?.length ?? 0
}
```

- [ ] **Step 4: Run it to see it pass**

Run: `cd web && yarn test src/lib/duration.test.ts && yarn typecheck`
Expected: PASS, no type errors.

- [ ] **Step 5: Commit**

```bash
git add web/src
git commit -m "feat(web): add access request types, duration helpers and query hooks"
```

---

### Task 2: List page, navigation and badge

**Files:**
- Create: `web/src/features/access/TagList.tsx`, `web/src/features/access/AccessRequestsPage.tsx`, `web/src/features/access/AccessRequestsPage.test.tsx`
- Modify: `web/src/app/nav.ts`, `web/src/app/Shell.tsx`, `web/src/app/Shell.test.tsx`, `web/src/app/router.tsx`

**Interfaces:**
- Consumes: Task 1 hooks, `requestTone`, fixtures; `DataTable`, `Column`, `Tabs/TabList/Tab/TabPanel`, `Select`, `StatusBadge`, `EmptyState`, `PageHeader/PageBody`, `buttonClass`, `formatRelative`, `useCurrentUser`, `canRead`.
- Produces: `TagList({ items }: { items?: string[] })`, `AccessRequestsPage`, route `/access`, nav item `Access requests`.

- [ ] **Step 1: Write the failing tests** — `web/src/features/access/AccessRequestsPage.test.tsx`:

```tsx
import { screen } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { requestTone } from '@/ui/Status'
import { admin, plain, request } from '@/test/fixtures'
import { mockApi } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { AccessRequestsPage } from './AccessRequestsPage'

const routes = [{ path: '/access', element: <RequireAuth><AccessRequestsPage /></RequireAuth> }]

const byScope = (data: Record<string, unknown[]>) => (_body: unknown, url: URL) => ({ items: data[url.searchParams.get('scope') ?? ''] ?? [] })

test('shows my requests with their state', async () => {
  mockApi({
    'GET /api/v1/me': plain,
    'GET /api/v1/accessrequests': byScope({ mine: [request({ state: 'Approved', expiresAt: '2026-12-08T14:00:00Z' })], review: [] }),
  })
  renderRoutes(routes, '/access')
  expect(await screen.findByText('prod-view')).toBeInTheDocument()
  expect(screen.getByText('2h')).toBeInTheDocument()
  expect(screen.getByText('INC-1234 investigation')).toBeInTheDocument()
  expect(screen.getByText('Approved')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: /prod-view/ })).toHaveAttribute('href', '/access/alice-prod-view-x7k2')
  expect(screen.getByRole('link', { name: 'Request access' })).toHaveAttribute('href', '/access/new')
  expect(screen.queryByRole('tab', { name: 'All requests' })).not.toBeInTheDocument()
})

test('invites to request access when there is nothing yet', async () => {
  mockApi({ 'GET /api/v1/me': plain, 'GET /api/v1/accessrequests': byScope({}) })
  renderRoutes(routes, '/access')
  expect(await screen.findByText("You haven't requested access yet")).toBeInTheDocument()
})

test('the review tab shows pending requests first and can switch state', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': plain,
    'GET /api/v1/accessrequests': byScope({ mine: [], review: [request({ user: 'dave', canReview: true })] }),
  })
  const { user } = renderRoutes(routes, '/access?tab=review')
  expect(await screen.findByRole('tab', { name: 'To review (1)' })).toHaveAttribute('aria-selected', 'true')
  expect(await screen.findByText('dave')).toBeInTheDocument()
  expect(calls.some((c) => c.path.includes('scope=review&state=Pending'))).toBe(true)

  await user.selectOptions(screen.getByLabelText('State'), 'Approved')
  await screen.findByText('dave')
  expect(calls.some((c) => c.path.includes('scope=review&state=Approved'))).toBe(true)
})

test('admins also get the all requests tab', async () => {
  mockApi({
    'GET /api/v1/me': admin,
    'GET /api/v1/accessrequests': byScope({ mine: [], review: [], all: [request({ user: 'dave' })] }),
  })
  const { user } = renderRoutes(routes, '/access')
  await user.click(await screen.findByRole('tab', { name: 'All requests' }))
  expect(await screen.findByText('dave')).toBeInTheDocument()
})

test('request states have a tone', () => {
  expect([requestTone('Pending'), requestTone('Approved'), requestTone('Denied'), requestTone('Expired'), requestTone('Revoked')]).toEqual([
    'warn', 'ok', 'danger', 'idle', 'idle',
  ])
})
```

Update `web/src/app/Shell.test.tsx`: the first test's expected labels become

```ts
  expect(labels(plain)).toEqual(['Overview', 'Clusters', 'Access requests', 'Audit log'])
  expect(labels(viewer)).toEqual(['Overview', 'Clusters', 'Access requests', 'Users', 'Groups', 'Permissions', 'Audit log'])
  expect(labels(admin)).toEqual(['Overview', 'Clusters', 'Access requests', 'Users', 'Groups', 'Permissions', 'Audit log', 'Settings'])
```

and add this test at the end of the file:

```tsx
test('the rail badges requests waiting for your review', async () => {
  mockApi({
    'GET /api/v1/me': plain,
    'GET /api/v1/clusters': { items: clusters },
    'GET /api/v1/accessrequests': { items: [request({ canReview: true }), request({ name: 'b', canReview: true })] },
  })
  renderRoutes(routes, '/')
  expect(await screen.findByText('2 to review')).toBeInTheDocument()
})
```

with `request` added to the fixtures import.

- [ ] **Step 2: Run them to see them fail**

Run: `cd web && yarn test src/features/access src/app/Shell.test.tsx`
Expected: FAIL (module not found, nav labels differ).

- [ ] **Step 3: Implement.** `web/src/features/access/TagList.tsx`:

```tsx
import { Tag } from '@/ui/Status'

export function TagList({ items }: { items?: string[] }) {
  if (!items?.length) return <span className="text-muted">—</span>
  return (
    <span className="flex flex-wrap gap-1">
      {items.map((x) => (
        <Tag key={x}>{x}</Tag>
      ))}
    </span>
  )
}
```

`web/src/features/access/AccessRequestsPage.tsx`:

```tsx
import { useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { enc } from '@/lib/api'
import { canRead, useCurrentUser } from '@/lib/auth'
import { useAccessRequests, usePendingReviews, type Scope } from '@/lib/accessrequests'
import { prettyDuration } from '@/lib/duration'
import { formatRelative } from '@/lib/time'
import type { AccessRequest } from '@/lib/types'
import { buttonClass } from '@/ui/Button'
import { DataTable, type Column } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Select } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { requestTone, StatusBadge } from '@/ui/Status'
import { Tab, TabList, TabPanel, Tabs } from '@/ui/Tabs'

const states = ['Pending', 'Approved', 'Denied', 'Expired', 'Revoked']

export function AccessRequestsPage() {
  const me = useCurrentUser()
  const reader = canRead(me)
  const [params, setParams] = useSearchParams()
  const asked = params.get('tab')
  const tab: Scope = asked === 'review' || (asked === 'all' && reader) ? asked : 'mine'
  const pending = usePendingReviews()
  return (
    <>
      <PageHeader
        title="Access requests"
        context="Ask for temporary access to a permission and review the requests you approve."
        actions={<Link to="/access/new" className={buttonClass('primary')}>Request access</Link>}
      />
      <PageBody>
        <Tabs value={tab} onValueChange={(v) => setParams(v === 'mine' ? {} : { tab: v }, { replace: true })}>
          <TabList label="Access requests">
            <Tab value="mine">My requests</Tab>
            <Tab value="review">{pending > 0 ? `To review (${pending})` : 'To review'}</Tab>
            {reader && <Tab value="all">All requests</Tab>}
          </TabList>
          <TabPanel value="mine"><RequestsTable scope="mine" /></TabPanel>
          <TabPanel value="review"><RequestsTable scope="review" /></TabPanel>
          {reader && <TabPanel value="all"><RequestsTable scope="all" /></TabPanel>}
        </Tabs>
      </PageBody>
    </>
  )
}

const empty: Record<Scope, { title: string; body: string }> = {
  mine: { title: "You haven't requested access yet", body: "When you need a permission you don't have, request it here and an approver will review it." },
  review: { title: 'Nothing to review', body: 'Requests for the permissions you approve appear here.' },
  all: { title: 'No requests yet', body: 'Every access request on the platform appears here.' },
}

function RequestsTable({ scope }: { scope: Scope }) {
  const [state, setState] = useState(scope === 'review' ? 'Pending' : '')
  const list = useAccessRequests(scope, { state })
  const columns: Column<AccessRequest>[] = [
    {
      key: 'permission',
      header: 'Permission',
      cell: (r) => (
        <span className="flex flex-col leading-tight">
          <span className="font-mono">{r.rolePermission}</span>
          <span className="text-xs text-muted">{r.clusters.join(', ') || 'no clusters'}</span>
        </span>
      ),
    },
    ...(scope === 'mine' ? [] : [{ key: 'user', header: 'Requested by', cell: (r: AccessRequest) => <span className="font-mono">{r.user}</span> }]),
    { key: 'duration', header: 'For', cell: (r) => prettyDuration(r.duration) },
    { key: 'reason', header: 'Reason', cell: (r) => <span className="block max-w-xs truncate" title={r.reason}>{r.reason}</span> },
    { key: 'state', header: 'State', cell: (r) => <StatusBadge tone={requestTone(r.state)}>{r.state}</StatusBadge> },
    { key: 'asked', header: 'Requested', cell: (r) => formatRelative(r.createdAt) },
    { key: 'ends', header: 'Access ends', cell: (r) => (r.state === 'Approved' ? formatRelative(r.expiresAt) : '—') },
  ]
  return (
    <div className="flex flex-col gap-3">
      <label className="flex items-center gap-2 text-xs text-muted">
        State
        <Select aria-label="State" className="w-40" value={state} onChange={(e) => setState(e.target.value)}>
          <option value="">All states</option>
          {states.map((s) => <option key={s} value={s}>{s}</option>)}
        </Select>
      </label>
      {list.isPending && <Loading />}
      {list.isError && <ErrorBanner error={list.error} onRetry={() => void list.refetch()} />}
      {list.data && (
        <DataTable
          caption="Access requests"
          columns={columns}
          rows={list.data}
          rowKey={(r) => r.name}
          rowHref={(r) => `/access/${enc(r.name)}`}
          empty={
            <EmptyState
              title={state ? `No ${state.toLowerCase()} requests` : empty[scope].title}
              body={state ? 'Choose another state to see more.' : empty[scope].body}
              action={scope === 'mine' && !state ? <Link to="/access/new" className={buttonClass('secondary')}>Request access</Link> : undefined}
            />
          }
        />
      )}
    </div>
  )
}
```

`web/src/app/nav.ts`: import `Hourglass` from `lucide-react` and add after Clusters:

```ts
  { to: '/access', label: 'Access requests', icon: Hourglass, need: 'any' },
```

`web/src/app/Shell.tsx`: add `import { usePendingReviews } from '@/lib/accessrequests'`, call `const pending = usePendingReviews()` after `useCurrentUser()`, and replace the `<span className="sr-only xl:not-sr-only">{item.label}</span>` line with:

```tsx
                <span className="sr-only xl:not-sr-only">{item.label}</span>
                {item.to === '/access' && pending > 0 && (
                  <>
                    <span className="sr-only">{`${pending} to review`}</span>
                    <span aria-hidden className="ml-auto hidden rounded-full bg-accent px-1.5 text-2xs font-medium text-accent-ink xl:inline">
                      {pending}
                    </span>
                  </>
                )}
```

`web/src/app/router.tsx`: import `AccessRequestsPage` from `@/features/access/AccessRequestsPage` and add `{ path: 'access', element: <AccessRequestsPage /> },` after the clusters routes. (Tasks 3 and 4 add `access/new` and `access/:name`.)

- [ ] **Step 4: Run them to see them pass**

Run: `cd web && yarn test src/features/access src/app && yarn typecheck`
Expected: PASS. If a test stalls on "Loading", an unmocked route is the cause: add the missing `GET` to its `mockApi` table.

- [ ] **Step 5: Commit**

```bash
git add web/src
git commit -m "feat(web): list access requests and badge the ones waiting for review"
```

---

### Task 3: Request form

**Files:**
- Create: `web/src/features/access/RequestAccessPage.tsx`, `web/src/features/access/RequestAccessPage.test.tsx`
- Modify: `web/src/app/router.tsx`

**Interfaces:**
- Consumes: `useRequestable`, `useCreateRequest`, `parseDuration`, `formatDuration`, `prettyDuration`, `TagList`, `Field/Input/Select/Textarea`, `Properties`, `ApiError`, `enc`, `useToast`.
- Produces: `RequestAccessPage`, route `/access/new` (query `?permission=<name>` preselects).

- [ ] **Step 1: Write the failing tests** — `web/src/features/access/RequestAccessPage.test.tsx`:

```tsx
import { screen } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { offer, plain, request } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { RequestAccessPage } from './RequestAccessPage'

const routes = [
  { path: '/access/new', element: <RequireAuth><RequestAccessPage /></RequireAuth> },
  { path: '/access/:name', element: <p>request page</p> },
]

test('asks for access and opens the new request', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': plain,
    'GET /api/v1/requestable-permissions': { items: [offer(), offer({ name: 'prod-edit', maxDuration: '1h0m0s' })] },
    'POST /api/v1/accessrequests': (body: unknown) => reply(201, request({ reason: (body as { reason: string }).reason })),
  })
  const { user, router } = renderRoutes(routes, '/access/new')
  await screen.findByLabelText('Permission')
  expect(screen.getByText('bob')).toBeInTheDocument()
  expect(screen.getByText('group:leads')).toBeInTheDocument()

  await user.clear(screen.getByLabelText('Duration'))
  await user.type(screen.getByLabelText('Duration'), '2h')
  await user.type(screen.getByLabelText('Reason'), 'INC-1234 investigation')
  await user.click(screen.getByRole('button', { name: 'Request access' }))

  await screen.findByText('request page')
  expect(router.state.location.pathname).toBe('/access/alice-prod-view-x7k2')
  expect(calls.find((c) => c.method === 'POST')!.body).toEqual({
    rolePermission: 'prod-view',
    duration: '7200s',
    reason: 'INC-1234 investigation',
  })
})

test('explains what is wrong before sending anything', async () => {
  const { calls } = mockApi({ 'GET /api/v1/me': plain, 'GET /api/v1/requestable-permissions': { items: [offer()] } })
  const { user } = renderRoutes(routes, '/access/new')
  await user.clear(await screen.findByLabelText('Duration'))
  await user.type(screen.getByLabelText('Duration'), '5h')
  await user.click(screen.getByRole('button', { name: 'Request access' }))

  expect(await screen.findByText('The longest request for prod-view is 4h')).toBeInTheDocument()
  expect(screen.getByText('Say why you need access so approvers can decide')).toBeInTheDocument()
  expect(calls.filter((c) => c.method === 'POST')).toHaveLength(0)
})

test('shows the server message when the request is refused', async () => {
  mockApi({
    'GET /api/v1/me': plain,
    'GET /api/v1/requestable-permissions': { items: [offer()] },
    'POST /api/v1/accessrequests': reply(409, { code: 'duplicate_request', message: 'you already have a pending request for prod-view' }),
  })
  const { user } = renderRoutes(routes, '/access/new')
  await user.type(await screen.findByLabelText('Reason'), 'again')
  await user.click(screen.getByRole('button', { name: 'Request access' }))
  expect(await screen.findByText('you already have a pending request for prod-view')).toBeInTheDocument()
})

test('says so when nothing can be requested', async () => {
  mockApi({ 'GET /api/v1/me': plain, 'GET /api/v1/requestable-permissions': { items: [] } })
  renderRoutes(routes, '/access/new')
  expect(await screen.findByText('Nothing can be requested yet')).toBeInTheDocument()
})
```

- [ ] **Step 2: Run them to see them fail**

Run: `cd web && yarn test src/features/access/RequestAccessPage.test.tsx`
Expected: FAIL (module not found).

- [ ] **Step 3: Implement.** `web/src/features/access/RequestAccessPage.tsx`:

```tsx
import { useId, useState, type FormEvent } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router'
import { useCreateRequest, useRequestable } from '@/lib/accessrequests'
import { ApiError, enc } from '@/lib/api'
import { formatDuration, parseDuration, prettyDuration } from '@/lib/duration'
import type { RequestablePermission } from '@/lib/types'
import { Button, buttonClass } from '@/ui/Button'
import { EmptyState } from '@/ui/EmptyState'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Field, Input, Select, Textarea } from '@/ui/Field'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Properties } from '@/ui/Section'
import { useToast } from '@/ui/Toast'
import { TagList } from './TagList'

const back = { to: '/access', label: 'Access requests' }

export function RequestAccessPage() {
  const offers = useRequestable()
  return (
    <>
      <PageHeader title="Request access" context="Ask for a permission for a limited time. An approver reviews it." back={back} />
      <PageBody>
        {offers.isPending && <Loading />}
        {offers.isError && <ErrorBanner error={offers.error} onRetry={() => void offers.refetch()} />}
        {offers.data && offers.data.length === 0 && (
          <EmptyState
            title="Nothing can be requested yet"
            body="An administrator has to mark a permission as requestable before anyone can ask for it."
          />
        )}
        {offers.data && offers.data.length > 0 && <RequestForm offers={offers.data} />}
      </PageBody>
    </>
  )
}

function RequestForm({ offers }: { offers: RequestablePermission[] }) {
  const id = useId()
  const navigate = useNavigate()
  const toast = useToast()
  const [params] = useSearchParams()
  const create = useCreateRequest()
  const [permission, setPermission] = useState(offers.find((o) => o.name === params.get('permission'))?.name ?? offers[0]!.name)
  const [duration, setDuration] = useState('1h')
  const [reason, setReason] = useState('')
  const [errors, setErrors] = useState<{ duration?: string; reason?: string }>({})
  const selected = offers.find((o) => o.name === permission)
  const max = selected?.maxDuration ? parseDuration(selected.maxDuration) : null

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!selected) return
    const ms = parseDuration(duration)
    const next: typeof errors = {}
    if (ms === null) next.duration = 'Enter a duration such as 30m, 2h or 1h30m'
    else if (max !== null && ms > max) next.duration = `The longest request for ${selected.name} is ${formatDuration(max)}`
    if (!reason.trim()) next.reason = 'Say why you need access so approvers can decide'
    setErrors(next)
    if (next.duration || next.reason || ms === null) return
    create
      .mutateAsync({ rolePermission: selected.name, duration: `${Math.round(ms / 1000)}s`, reason: reason.trim() })
      .then((saved) => {
        toast({ tone: 'ok', text: `Requested ${saved.rolePermission}` })
        navigate(`/access/${enc(saved.name)}`)
      }, () => undefined)
  }

  return (
    <form onSubmit={submit} noValidate className="flex max-w-xl flex-col gap-4">
      <Field id={`${id}-permission`} label="Permission">
        <Select id={`${id}-permission`} value={permission} onChange={(e) => setPermission(e.target.value)}>
          {offers.map((o) => <option key={o.name} value={o.name}>{o.name}</option>)}
        </Select>
      </Field>
      {selected && (
        <Properties
          items={[
            ['What it allows', selected.description || '—'],
            ['Clusters', <TagList key="c" items={selected.clusters} />],
            ['Namespaces', <TagList key="n" items={selected.namespaces} />],
            ['Approvers', <TagList key="a" items={selected.approvers} />],
            ['Longest request', selected.maxDuration ? prettyDuration(selected.maxDuration) : '—'],
          ]}
        />
      )}
      <Field
        id={`${id}-duration`}
        label="Duration"
        hint="Examples: 30m, 2h, 1h30m. Access ends on its own when the time is up."
        error={errors.duration}
      >
        <Input
          id={`${id}-duration`}
          mono
          value={duration}
          onChange={(e) => setDuration(e.target.value)}
          aria-invalid={!!errors.duration}
          aria-describedby={errors.duration ? `${id}-duration-error` : `${id}-duration-hint`}
        />
      </Field>
      <Field id={`${id}-reason`} label="Reason" hint="Approvers and the audit log see this. A ticket number helps." error={errors.reason}>
        <Textarea
          id={`${id}-reason`}
          value={reason}
          maxLength={500}
          onChange={(e) => setReason(e.target.value)}
          aria-invalid={!!errors.reason}
          aria-describedby={errors.reason ? `${id}-reason-error` : `${id}-reason-hint`}
        />
      </Field>
      {create.error && <ErrorBanner error={create.error instanceof ApiError ? create.error : new Error('The request could not be sent. Try again.')} />}
      <div className="flex gap-2">
        <Button type="submit" variant="primary" disabled={create.isPending}>Request access</Button>
        <Link to="/access" className={buttonClass('ghost')}>Cancel</Link>
      </div>
    </form>
  )
}
```

In `web/src/app/router.tsx` add the import `import { RequestAccessPage } from '@/features/access/RequestAccessPage'` and the route `{ path: 'access/new', element: <RequestAccessPage /> },` **before** the future `access/:name` route (React Router ranks static paths first anyway).

- [ ] **Step 4: Run them to see them pass**

Run: `cd web && yarn test src/features/access && yarn typecheck`
Expected: PASS. If `ErrorBanner` does not accept a plain `Error`, check its props in `src/ui/ErrorBanner.tsx` and pass what it expects (it takes `error: unknown` in the other pages).

- [ ] **Step 5: Commit**

```bash
git add web/src
git commit -m "feat(web): add the request access form"
```

---

### Task 4: Detail page and decisions

**Files:**
- Create: `web/src/features/access/DecisionDialog.tsx`, `web/src/features/access/AccessRequestDetailPage.tsx`, `web/src/features/access/AccessRequestDetailPage.test.tsx`
- Modify: `web/src/app/router.tsx`

**Interfaces:**
- Consumes: `useAccessRequest`, `useDecide`, `prettyDuration`, `requestTone`, `TagList`, `Dialog`, `Field/Textarea`, `Properties/Section`, `Button`, `formatTimestamp`, `formatRelative`, `canRead`, `useCurrentUser`, `useToast`.
- Produces: `DecisionDialog`, `AccessRequestDetailPage`, route `/access/:name`.

Behaviour: `canReview` shows **Approve** and **Deny**; `canRevoke` shows **Revoke access**, or **Cancel request** when the signed-in user is the requester and the request is still `Pending`. Deny needs a comment; the other decisions take an optional one. Server refusals (for example `not_pending`) show inside the dialog.

- [ ] **Step 1: Write the failing tests** — `web/src/features/access/AccessRequestDetailPage.test.tsx`:

```tsx
import { screen, within } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { admin, plain, request, viewer } from '@/test/fixtures'
import { mockApi, reply } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { AccessRequestDetailPage } from './AccessRequestDetailPage'

const routes = [{ path: '/access/:name', element: <RequireAuth><AccessRequestDetailPage /></RequireAuth> }]
const path = '/access/alice-prod-view-x7k2'
const url = 'GET /api/v1/accessrequests/alice-prod-view-x7k2'

test('an approver approves with a comment', async () => {
  const decided = request({ state: 'Approved', reviewedBy: 'root', reviewComment: 'go ahead', reviewedAt: '2026-12-08T12:00:00Z', expiresAt: '2026-12-08T14:00:00Z', canRevoke: true })
  const { calls } = mockApi({
    'GET /api/v1/me': admin,
    [url]: request({ canReview: true, canRevoke: true }),
    'POST /api/v1/accessrequests/alice-prod-view-x7k2/approve': decided,
  })
  const { user } = renderRoutes(routes, path)
  expect(await screen.findByText('INC-1234 investigation')).toBeInTheDocument()
  expect(screen.getByText('Pending')).toBeInTheDocument()

  await user.click(screen.getByRole('button', { name: 'Approve' }))
  const dialog = await screen.findByRole('dialog')
  await user.type(within(dialog).getByLabelText('Comment (optional)'), 'go ahead')
  await user.click(within(dialog).getByRole('button', { name: 'Approve' }))

  expect(await screen.findByText('Approved')).toBeInTheDocument()
  expect(screen.getByText('go ahead')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Approve' })).not.toBeInTheDocument()
  expect(calls.find((c) => c.method === 'POST')!.body).toEqual({ comment: 'go ahead' })
})

test('denying needs a comment', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': admin,
    [url]: request({ canReview: true, canRevoke: true }),
    'POST /api/v1/accessrequests/alice-prod-view-x7k2/deny': request({ state: 'Denied', reviewedBy: 'root', reviewComment: 'use staging' }),
  })
  const { user } = renderRoutes(routes, path)
  await user.click(await screen.findByRole('button', { name: 'Deny' }))
  const dialog = await screen.findByRole('dialog')
  await user.click(within(dialog).getByRole('button', { name: 'Deny' }))
  expect(await within(dialog).findByText('Say why you are denying so the requester knows what to do next')).toBeInTheDocument()
  expect(calls.filter((c) => c.method === 'POST')).toHaveLength(0)

  await user.type(within(dialog).getByLabelText('Comment'), 'use staging')
  await user.click(within(dialog).getByRole('button', { name: 'Deny' }))
  expect(await screen.findByText('Denied')).toBeInTheDocument()
  expect(calls.find((c) => c.method === 'POST')!.body).toEqual({ comment: 'use staging' })
})

test('the requester cancels a pending request', async () => {
  const { calls } = mockApi({
    'GET /api/v1/me': plain,
    [url]: request({ canRevoke: true }),
    'POST /api/v1/accessrequests/alice-prod-view-x7k2/revoke': request({ state: 'Revoked', message: 'cancelled by requester', reviewedBy: 'alice' }),
  })
  const { user } = renderRoutes(routes, path)
  expect(screen.queryByRole('button', { name: 'Approve' })).not.toBeInTheDocument()
  await user.click(await screen.findByRole('button', { name: 'Cancel request' }))
  const dialog = await screen.findByRole('dialog')
  await user.click(within(dialog).getByRole('button', { name: 'Cancel request' }))
  expect(await screen.findByText('Revoked')).toBeInTheDocument()
  expect(calls.find((c) => c.method === 'POST')!.path).toBe('/api/v1/accessrequests/alice-prod-view-x7k2/revoke')
})

test('an approver revokes active access', async () => {
  mockApi({
    'GET /api/v1/me': admin,
    [url]: request({ state: 'Approved', expiresAt: '2026-12-08T14:00:00Z', reviewedBy: 'bob', canRevoke: true }),
  })
  const { user } = renderRoutes(routes, path)
  await user.click(await screen.findByRole('button', { name: 'Revoke access' }))
  expect(await within(await screen.findByRole('dialog')).findByText(/alice loses prod-view immediately/)).toBeInTheDocument()
})

test('shows a server refusal inside the dialog', async () => {
  mockApi({
    'GET /api/v1/me': admin,
    [url]: request({ canReview: true, canRevoke: true }),
    'POST /api/v1/accessrequests/alice-prod-view-x7k2/approve': reply(409, { code: 'not_pending', message: 'this request is not waiting for a decision' }),
  })
  const { user } = renderRoutes(routes, path)
  await user.click(await screen.findByRole('button', { name: 'Approve' }))
  const dialog = await screen.findByRole('dialog')
  await user.click(within(dialog).getByRole('button', { name: 'Approve' }))
  expect(await within(dialog).findByText('this request is not waiting for a decision')).toBeInTheDocument()
})

test('viewers read a request without actions, and unknown requests say so', async () => {
  mockApi({ 'GET /api/v1/me': viewer, [url]: request() })
  renderRoutes(routes, path)
  expect(await screen.findByText('INC-1234 investigation')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'prod-view' })).toHaveAttribute('href', '/permissions/prod-view')
  expect(screen.queryByRole('button')).not.toBeInTheDocument()
})

test('an unknown request shows the server message', async () => {
  mockApi({ 'GET /api/v1/me': plain, [url]: reply(404, { code: 'not_found', message: 'accessrequests alice-prod-view-x7k2 not found' }) })
  renderRoutes(routes, path)
  expect(await screen.findByText('accessrequests alice-prod-view-x7k2 not found')).toBeInTheDocument()
})
```

- [ ] **Step 2: Run them to see them fail**

Run: `cd web && yarn test src/features/access/AccessRequestDetailPage.test.tsx`
Expected: FAIL (module not found).

- [ ] **Step 3: Implement.** `web/src/features/access/DecisionDialog.tsx`:

```tsx
import { useEffect, useId, useState, type FormEvent, type ReactNode } from 'react'
import { Button, type Variant } from '@/ui/Button'
import { Dialog } from '@/ui/Dialog'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Field, Textarea } from '@/ui/Field'

// DecisionDialog collects the comment of approve, deny, revoke and cancel.
// A server refusal stays in the dialog so the person can read it and close.
export function DecisionDialog({ open, onOpenChange, title, intro, actionLabel, variant = 'primary', requiredMessage, onSubmit }: {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: ReactNode
  intro: ReactNode
  actionLabel: string
  variant?: Variant
  // When set, the comment is required and this is shown if it is empty.
  requiredMessage?: string
  onSubmit: (comment: string) => Promise<unknown>
}) {
  const id = useId()
  const [comment, setComment] = useState('')
  const [fieldError, setFieldError] = useState<string>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<unknown>(null)
  useEffect(() => {
    if (!open) {
      setComment('')
      setFieldError(undefined)
      setError(null)
    }
  }, [open])

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (busy) return
    if (requiredMessage && !comment.trim()) {
      setFieldError(requiredMessage)
      return
    }
    setBusy(true)
    setError(null)
    try {
      await onSubmit(comment.trim())
      onOpenChange(false)
    } catch (err) {
      setError(err)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={title}
      footer={
        <>
          <Button variant="ghost" onClick={() => onOpenChange(false)}>Close</Button>
          <Button type="submit" form={`${id}-form`} variant={variant} disabled={busy}>{actionLabel}</Button>
        </>
      }
    >
      <form id={`${id}-form`} onSubmit={submit} noValidate className="flex flex-col gap-4">
        <p className="text-ink">{intro}</p>
        <Field id={`${id}-comment`} label={requiredMessage ? 'Comment' : 'Comment (optional)'} error={fieldError}>
          <Textarea
            id={`${id}-comment`}
            value={comment}
            maxLength={500}
            onChange={(e) => setComment(e.target.value)}
            aria-invalid={!!fieldError}
            aria-describedby={fieldError ? `${id}-comment-error` : undefined}
          />
        </Field>
        {error != null && <ErrorBanner error={error} />}
      </form>
    </Dialog>
  )
}
```

`web/src/features/access/AccessRequestDetailPage.tsx`:

```tsx
import { useState, type ReactNode } from 'react'
import { Link, useParams } from 'react-router'
import { useAccessRequest, useDecide, type Verb } from '@/lib/accessrequests'
import { enc } from '@/lib/api'
import { canRead, useCurrentUser } from '@/lib/auth'
import { prettyDuration } from '@/lib/duration'
import { formatRelative, formatTimestamp } from '@/lib/time'
import { Button } from '@/ui/Button'
import { ErrorBanner } from '@/ui/ErrorBanner'
import { Loading } from '@/ui/Loading'
import { PageBody, PageHeader } from '@/ui/PageHeader'
import { Properties, Section } from '@/ui/Section'
import { requestTone, StatusBadge } from '@/ui/Status'
import { useToast } from '@/ui/Toast'
import { DecisionDialog } from './DecisionDialog'
import { TagList } from './TagList'

export function AccessRequestDetailPage() {
  const { name = '' } = useParams()
  const me = useCurrentUser()
  const toast = useToast()
  const req = useAccessRequest(name)
  const decisions = { approve: useDecide('approve'), deny: useDecide('deny'), revoke: useDecide('revoke') }
  const [dialog, setDialog] = useState<Verb | null>(null)

  if (req.isPending) return <Loading />
  if (req.isError) return <PageBody><ErrorBanner error={req.error} onRetry={() => void req.refetch()} /></PageBody>
  const r = req.data
  const cancelling = r.user === me.username && r.state === 'Pending'
  const where = r.clusters.join(', ') || 'no clusters'

  const decide = (verb: Verb, text: string) => (comment: string) =>
    decisions[verb].mutateAsync({ name: r.name, comment }).then(() => toast({ tone: 'ok', text }))

  const details: ([string, ReactNode] | false)[] = [
    [
      'Permission',
      canRead(me) ? (
        <Link to={`/permissions/${enc(r.rolePermission)}`} className="font-mono text-accent hover:underline">{r.rolePermission}</Link>
      ) : (
        <span className="font-mono">{r.rolePermission}</span>
      ),
    ],
    ['Clusters', <TagList key="c" items={r.clusters} />],
    ['Requested by', <span key="u" className="font-mono">{r.user}</span>],
    ['For', prettyDuration(r.duration)],
    ['Reason', <span key="r" className="whitespace-pre-wrap">{r.reason}</span>],
    ['Requested', formatTimestamp(r.createdAt)],
    [
      'State',
      <span key="s" className="flex flex-col gap-0.5">
        <StatusBadge tone={requestTone(r.state)}>{r.state}</StatusBadge>
        {r.message && <span className="text-xs text-muted">{r.message}</span>}
      </span>,
    ],
  ]
  const decision: ([string, ReactNode] | false)[] = [
    ['Decided by', <span key="b" className="font-mono">{r.reviewedBy}</span>],
    ['Decided', formatTimestamp(r.reviewedAt)],
    ['Comment', r.reviewComment || '—'],
    !!r.expiresAt && ['Access ends', `${formatTimestamp(r.expiresAt)} (${formatRelative(r.expiresAt)})`],
  ]
  const only = (xs: ([string, ReactNode] | false)[]) => xs.filter((x): x is [string, ReactNode] => !!x)

  return (
    <>
      <PageHeader
        title={`Access to ${r.rolePermission}`}
        context={`Requested by ${r.user} ${formatRelative(r.createdAt)}`}
        back={{ to: '/access', label: 'Access requests' }}
        actions={
          <>
            {r.canReview && <Button variant="primary" onClick={() => setDialog('approve')}>Approve</Button>}
            {r.canReview && <Button onClick={() => setDialog('deny')}>Deny</Button>}
            {r.canRevoke && (
              <Button variant="danger" onClick={() => setDialog('revoke')}>{cancelling ? 'Cancel request' : 'Revoke access'}</Button>
            )}
          </>
        }
      />
      <PageBody>
        <Section title="Request">
          <Properties items={only(details)} />
        </Section>
        {r.reviewedBy && (
          <Section title="Decision">
            <Properties items={only(decision)} />
          </Section>
        )}
      </PageBody>

      <DecisionDialog
        open={dialog === 'approve'}
        onOpenChange={(o) => !o && setDialog(null)}
        title={`Approve access for ${r.user}`}
        intro={`${r.user} gets ${r.rolePermission} on ${where} for ${prettyDuration(r.duration)}, starting now.`}
        actionLabel="Approve"
        onSubmit={decide('approve', `Approved ${r.user}'s access to ${r.rolePermission}`)}
      />
      <DecisionDialog
        open={dialog === 'deny'}
        onOpenChange={(o) => !o && setDialog(null)}
        title="Deny request"
        intro={`${r.user} sees your comment and can ask again.`}
        actionLabel="Deny"
        requiredMessage="Say why you are denying so the requester knows what to do next"
        onSubmit={decide('deny', `Denied ${r.user}'s access to ${r.rolePermission}`)}
      />
      <DecisionDialog
        open={dialog === 'revoke'}
        onOpenChange={(o) => !o && setDialog(null)}
        title={cancelling ? 'Cancel request' : 'Revoke access'}
        intro={cancelling ? 'The request is withdrawn and nobody has to review it.' : `${r.user} loses ${r.rolePermission} immediately.`}
        actionLabel={cancelling ? 'Cancel request' : 'Revoke access'}
        variant="danger"
        onSubmit={decide('revoke', cancelling ? `Cancelled your request for ${r.rolePermission}` : `Revoked ${r.user}'s access to ${r.rolePermission}`)}
      />
    </>
  )
}
```

In `web/src/app/router.tsx` import `AccessRequestDetailPage` from `@/features/access/AccessRequestDetailPage` and add `{ path: 'access/:name', element: <AccessRequestDetailPage /> },` after `access/new`.

- [ ] **Step 4: Run them to see them pass**

Run: `cd web && yarn test src/features/access && yarn typecheck`
Expected: PASS. If the viewer test finds a button, it is the user menu or theme toggle only when the page is rendered inside the Shell; these tests render the page alone, so any button means an action leaked: fix the page, not the test.

- [ ] **Step 5: Commit**

```bash
git add web/src
git commit -m "feat(web): show an access request and let approvers decide it"
```

---

### Task 5: Overview, README and a full check

**Files:**
- Modify: `web/src/features/overview/OverviewPage.tsx`, `README.md`
- Create: `web/src/features/overview/Overview.test.tsx`

**Interfaces:**
- Consumes: `useAccessRequests`, `prettyDuration`, `formatRelative`, `buttonClass`.
- Produces: the "Waiting for your review" section and a "Request access" action in the empty clusters state.

- [ ] **Step 1: Write the failing test** — `web/src/features/overview/Overview.test.tsx`:

```tsx
import { screen } from '@testing-library/react'
import { RequireAuth } from '@/lib/auth'
import { clusters, plain, request } from '@/test/fixtures'
import { mockApi } from '@/test/mockApi'
import { renderRoutes } from '@/test/render'
import { OverviewPage } from './OverviewPage'

const routes = [{ path: '/', element: <RequireAuth><OverviewPage /></RequireAuth> }]

test('approvers see what waits for them, linked to the request', async () => {
  mockApi({
    'GET /api/v1/me': plain,
    'GET /api/v1/clusters': { items: clusters },
    'GET /api/v1/audit': { items: [] },
    'GET /api/v1/accessrequests': { items: [request({ user: 'dave', canReview: true })] },
  })
  renderRoutes(routes, '/')
  expect(await screen.findByText('Waiting for your review')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: /dave/ })).toHaveAttribute('href', '/access/alice-prod-view-x7k2')
  expect(screen.getByRole('link', { name: 'Open all' })).toHaveAttribute('href', '/access?tab=review')
})

test('without anything to review the section stays out of the way', async () => {
  mockApi({
    'GET /api/v1/me': plain,
    'GET /api/v1/clusters': { items: [{ ...clusters[1]! }] },
    'GET /api/v1/audit': { items: [] },
    'GET /api/v1/accessrequests': { items: [] },
  })
  renderRoutes(routes, '/')
  expect(await screen.findByText('No clusters for you yet')).toBeInTheDocument()
  expect(screen.queryByText('Waiting for your review')).not.toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Request access' })).toHaveAttribute('href', '/access/new')
})
```

- [ ] **Step 2: Run it to see it fail**

Run: `cd web && yarn test src/features/overview`
Expected: FAIL (section and link missing).

- [ ] **Step 3: Implement.** In `web/src/features/overview/OverviewPage.tsx`:

1. Add imports:

```tsx
import { useAccessRequests } from '@/lib/accessrequests'
import { prettyDuration } from '@/lib/duration'
import { buttonClass } from '@/ui/Button'
```

2. Inside `OverviewPage`, next to the other queries:

```tsx
  const toReview = useAccessRequests('review', { state: 'Pending', refetchInterval: 30_000 })
```

3. In the JSX, as the first child of `<PageBody>` (above "Your clusters"):

```tsx
        {toReview.data && toReview.data.length > 0 && (
          <Section
            title="Waiting for your review"
            description="Requests for the permissions you approve."
            actions={<Link to="/access?tab=review" className="text-sm font-medium text-accent hover:underline">Open all</Link>}
          >
            <DataTable
              caption="Requests waiting for your review"
              columns={[
                { key: 'user', header: 'Requested by', cell: (r) => <span className="font-mono">{r.user}</span> },
                { key: 'permission', header: 'Permission', cell: (r) => <span className="font-mono">{r.rolePermission}</span> },
                { key: 'duration', header: 'For', cell: (r) => prettyDuration(r.duration) },
                { key: 'reason', header: 'Reason', cell: (r) => <span className="block max-w-xs truncate" title={r.reason}>{r.reason}</span> },
                { key: 'asked', header: 'Requested', cell: (r) => formatRelative(r.createdAt) },
              ]}
              rows={toReview.data.slice(0, 5)}
              rowKey={(r) => r.name}
              rowHref={(r) => `/access/${enc(r.name)}`}
            />
          </Section>
        )}
```

4. Replace the clusters empty state with:

```tsx
              empty={
                <EmptyState
                  title="No clusters for you yet"
                  body="Request temporary access to a permission, or ask an administrator to give you one."
                  action={<Link to="/access/new" className={buttonClass('secondary')}>Request access</Link>}
                />
              }
```

In `README.md`, in the "Console web" bullet list add (Portuguese, same style as the other bullets):

```markdown
- pedir acesso temporário, e aprovar, negar ou revogar pedidos (Access requests);
```

- [ ] **Step 4: Full check**

Run:

```bash
cd web && yarn typecheck && yarn test && yarn build
cd .. && go build ./... && git status --short
```

Expected: typecheck clean, all web tests pass (the 57 from before plus the new ones), build OK, `git status` shows only files from this task. Run the Go tests of the embed package too: `go test ./internal/api/... -count=1`.

- [ ] **Step 5: Manual check (needs the 5a API merged).** Start the stack as in the README (`make run` and `make web-dev`), create a requestable RolePermission (`requestable: true`, `maxRequestDuration: 4h`, `approvers.users: [bob]`) and two users without roles, then in two browser profiles: alice requests it at `/access/new`; bob sees the badge `1 to review`, opens it from the overview, approves; alice's request shows `Approved` and `kubectl` works for her through the proxy; bob revokes it and access stops. Report anything that differs from this description; do not fix UI details outside this plan without asking.

- [ ] **Step 6: Commit**

```bash
git add web/src README.md
git commit -m "feat(web): surface pending reviews on the overview"
```
