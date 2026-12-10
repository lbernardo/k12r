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
