import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { Navigate, useLocation, useNavigate, type NavigateFunction } from 'react-router'
import { EmptyState } from '@/ui/EmptyState'
import { FullPageError } from '@/ui/ErrorBanner'
import { FullPageLoading } from '@/ui/Loading'
import { api, setCsrfToken } from './api'
import { isUnauthorized } from './queryClient'
import type { Me } from './types'
import { t } from '@/i18n'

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
        title={t("You can't open this page")}
        body={t(role === 'admin' ? 'It needs the admin role. Ask an administrator if you need access.' : 'It needs the admin or viewer role. Ask an administrator if you need access.')}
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
