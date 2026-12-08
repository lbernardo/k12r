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
