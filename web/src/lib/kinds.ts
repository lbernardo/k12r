import { ageOf, podStatus, type KubeObject } from './kube'
import { msg, t } from '@/i18n'

export interface KindDef {
  id: string
  label: string
  path: string
  // apiVersion and kind are what a list item leaves out: the API server only
  // sets them on the list itself.
  apiVersion: string
  kind: string
  namespaced: boolean
  columns: { header: string; cell: (o: KubeObject) => string }[]
}

type Obj = Record<string, any> // eslint-disable-line @typescript-eslint/no-explicit-any
const spec = (o: KubeObject) => (o.spec ?? {}) as Obj
const status = (o: KubeObject) => (o.status ?? {}) as Obj

const name = { header: msg('Name'), cell: (o: KubeObject) => o.metadata.name }
const age = { header: msg('Age'), cell: (o: KubeObject) => ageOf(o) }
const replicas = {
  header: 'Ready',
  cell: (o: KubeObject) => `${status(o).readyReplicas ?? 0}/${spec(o).replicas ?? 0}`,
}

const kindNames: Record<string, string> = {
  pods: 'Pod', deployments: 'Deployment', statefulsets: 'StatefulSet', daemonsets: 'DaemonSet',
  jobs: 'Job', cronjobs: 'CronJob', services: 'Service', configmaps: 'ConfigMap', events: 'Event',
  ingresses: 'Ingress', nodes: 'Node', namespaces: 'Namespace',
}

// apiVersionOf reads "v1" or "apps/v1" from /api/v1/... or /apis/apps/v1/...
const apiVersionOf = (path: string) => {
  const [, root, a, b] = path.split('/')
  return root === 'api' ? (a ?? '') : `${a}/${b}`
}

const def = (id: string, label: string, path: string, columns: KindDef['columns'] = []): KindDef => ({
  id,
  label,
  path,
  apiVersion: apiVersionOf(path),
  kind: kindNames[id] ?? '',
  namespaced: path.includes('{ns}'),
  columns: [name, ...columns, age],
})

export const kinds: KindDef[] = [
  def('pods', 'Pods', '/api/v1/{ns}pods', [
    { header: 'Ready', cell: (o) => podStatus(o).ready },
    { header: msg('Status'), cell: (o) => podStatus(o).phase },
    { header: msg('Restarts'), cell: (o) => String(podStatus(o).restarts) },
  ]),
  def('deployments', 'Deployments', '/apis/apps/v1/{ns}deployments', [replicas]),
  def('statefulsets', 'StatefulSets', '/apis/apps/v1/{ns}statefulsets', [replicas]),
  def('daemonsets', 'DaemonSets', '/apis/apps/v1/{ns}daemonsets'),
  def('jobs', 'Jobs', '/apis/batch/v1/{ns}jobs'),
  def('cronjobs', 'CronJobs', '/apis/batch/v1/{ns}cronjobs'),
  def('services', 'Services', '/api/v1/{ns}services', [
    { header: msg('Type'), cell: (o) => String(spec(o).type ?? '') },
    { header: msg('Cluster IP'), cell: (o) => String(spec(o).clusterIP ?? '') },
  ]),
  def('configmaps', 'ConfigMaps', '/api/v1/{ns}configmaps'),
  def('events', 'Events', '/api/v1/{ns}events', [
    { header: msg('Reason'), cell: (o) => String(o.reason ?? '') },
    { header: msg('Message'), cell: (o) => String(o.message ?? '') },
  ]),
  def('ingresses', 'Ingresses', '/apis/networking.k8s.io/v1/{ns}ingresses'),
  def('nodes', 'Nodes', '/api/v1/nodes', [
    {
      header: msg('Status'),
      cell: (o) => {
        const c = ((status(o).conditions ?? []) as { type: string; status: string }[]).find((x) => x.type === 'Ready')
        return c?.status === 'True' ? 'Ready' : 'NotReady'
      },
    },
  ]),
  def('namespaces', 'Namespaces', '/api/v1/namespaces'),
]

export function kindById(id: string): KindDef {
  const k = kinds.find((x) => x.id === id)
  if (!k) throw new Error(t('Unknown kind {id}', { id }))
  return k
}
