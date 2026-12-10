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
    // A pending request changes under the page: the controller validates a new
    // one, and an approver may decide it. Keep it fresh until it is decided.
    refetchInterval: (q) => (q.state.data?.state === 'Pending' ? 5_000 : false),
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
