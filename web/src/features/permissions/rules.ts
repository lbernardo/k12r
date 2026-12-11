import { labelTags, parseLabels } from '@/lib/labels'
import { parseDuration, prettyDuration } from '@/lib/duration'
import { nameError } from '@/lib/names'
import { parse } from 'yaml'
import type { LabelSelector, PolicyRule, RolePermissionSpec } from '@/lib/types'
import { t } from '@/i18n'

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
  requestable: boolean
  maxDuration: string
  approverUsers: string[]
  approverGroups: string[]
}

export type FormErrors = Partial<Record<string, string>>

export const VERBS = ['get', 'list', 'watch', 'create', 'update', 'patch', 'delete', 'deletecollection'] as const
export const verbPresets = {
  read: ['get', 'list', 'watch'],
  write: ['get', 'list', 'watch', 'create', 'update', 'patch', 'delete'],
  all: ['*'],
}
export const clusterRoles = ['view', 'edit', 'admin', 'cluster-admin']
// The resources of the built-in API groups. Anything else (a CRD, a group added
// later) is not listed here, and can still be typed.
const resourcesByGroup: Record<string, string[]> = {
  core: ['pods', 'pods/log', 'pods/exec', 'pods/portforward', 'services', 'endpoints', 'configmaps', 'secrets', 'events', 'persistentvolumeclaims', 'namespaces', 'nodes', 'serviceaccounts', 'resourcequotas', 'limitranges'],
  apps: ['deployments', 'statefulsets', 'daemonsets', 'replicasets'],
  batch: ['jobs', 'cronjobs'],
  'networking.k8s.io': ['ingresses', 'networkpolicies', 'ingressclasses'],
  'rbac.authorization.k8s.io': ['roles', 'rolebindings', 'clusterroles', 'clusterrolebindings'],
  autoscaling: ['horizontalpodautoscalers'],
  policy: ['poddisruptionbudgets'],
  'storage.k8s.io': ['storageclasses', 'volumeattachments', 'csidrivers'],
}

/**
 * resourceSuggestions lists the resources worth suggesting for the API groups
 * of a rule. With no group, with * or with a group k12r does not know (a CRD),
 * it cannot tell what the groups hold, so it suggests everything it knows.
 */
export function resourceSuggestions(apiGroups: string[]): string[] {
  const known = apiGroups.length > 0 && apiGroups.every((g) => g in resourcesByGroup)
  if (!known) return [...new Set([...Object.values(resourcesByGroup).flat(), '*'])]
  return [...new Set([...apiGroups.flatMap((g) => resourcesByGroup[g] ?? []), '*'])]
}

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
  requestable: false,
  maxDuration: '',
  approverUsers: [],
  approverGroups: [],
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
    requestable: spec.requestable ?? false,
    maxDuration: spec.maxRequestDuration ? prettyDuration(spec.maxRequestDuration).replaceAll(' ', '') : '',
    approverUsers: spec.approvers?.users ?? [],
    approverGroups: spec.approvers?.groups ?? [],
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
  if (f.requestable) {
    spec.requestable = true
    const max = f.maxDuration.trim()
    // Keep the stored spelling ("4h0m0s") when the form shows the same duration ("4h").
    const unchanged = base?.maxRequestDuration && parseDuration(base.maxRequestDuration) === parseDuration(max)
    if (unchanged) spec.maxRequestDuration = base.maxRequestDuration
    else if (max) spec.maxRequestDuration = max
    else delete spec.maxRequestDuration
    if (f.approverUsers.length || f.approverGroups.length) {
      spec.approvers = {
        ...(f.approverUsers.length ? { users: f.approverUsers } : {}),
        ...(f.approverGroups.length ? { groups: f.approverGroups } : {}),
      }
    } else delete spec.approvers
  } else {
    delete spec.requestable
    delete spec.maxRequestDuration
    delete spec.approvers
  }
  return spec
}

export function validateForm(f: PermissionForm, { creating }: { creating: boolean }): FormErrors {
  const errors: FormErrors = {}
  if (creating) {
    const err = nameError(f.name)
    if (err) errors.name = err
  }
  if (!f.clusterNames.length && !f.selectorLabels.length) errors.clusters = t('Choose clusters by name, by label, or both.')
  if (!f.allNamespaces && !f.namespaces.length) errors.namespaces = t('Add at least one namespace, or choose all namespaces.')
  if (f.grantMode === 'clusterRole' && !f.clusterRoleRef.trim()) {
    errors.clusterRoleRef = t('Enter the name of a ClusterRole that exists in the target clusters.')
  }
  if (f.requestable && f.maxDuration.trim() && parseDuration(f.maxDuration) === null) {
    errors.maxDuration = t('Write a duration such as 30m, 2h or 1h30m.')
  }
  if (f.grantMode === 'rules') {
    f.rules.forEach((r, i) => {
      if (!r.verbs.length) errors[`rules.${i}`] = t('Choose at least one verb.')
      else if (!r.resources.length) errors[`rules.${i}`] = t('Add at least one resource, or * for all.')
    })
  }
  return errors
}

export function ruleSummary(r: PolicyRule): string {
  const verbs = r.verbs.includes('*') ? t('all verbs') : r.verbs.join(', ')
  const groups = (r.apiGroups ?? ['']).filter((g) => g !== '')
  let out = t('{verbs} on {resources}', { verbs, resources: (r.resources ?? []).join(', ') })
  if (groups.length) out += ` (${groups.join(', ')})`
  if (r.resourceNames?.length) out += t(' named {names}', { names: r.resourceNames.join(', ') })
  return out
}

/** The clusters a form selects now: named ones, plus those carrying every label of the selector. */
export function matchingClusters<C extends { name: string; labels?: Record<string, string> }>(f: PermissionForm, clusters: C[]): C[] {
  const wanted = f.selectorLabels.length ? parseLabels(f.selectorLabels) : null
  return clusters.filter(
    (c) =>
      f.clusterNames.includes(c.name) ||
      (wanted !== null && Object.entries(wanted).every(([k, v]) => c.labels?.[k] === v)),
  )
}

export const apiGroupSuggestions = ['core', 'apps', 'batch', 'networking.k8s.io', 'rbac.authorization.k8s.io', 'autoscaling', 'policy', 'storage.k8s.io', '*']

/**
 * rulesFromYaml reads the rules of a ClusterRole or Role pasted as YAML (several
 * documents, or a List, are fine: their rules are joined). It returns an error
 * message when there is nothing to import.
 */
export function rulesFromYaml(text: string): { rules: RuleDraft[] } | { error: string } {
  let docs: unknown[]
  try {
    docs = text.split(/^---\s*$/m).map((d) => parse(d)).filter((d) => d != null)
  } catch (e) {
    return { error: t('This is not valid YAML: {reason}', { reason: e instanceof Error ? (e.message.split('\n')[0] ?? '') : 'parse error' }) }
  }
  const objects = docs.flatMap((d) => (isRecord(d) && Array.isArray(d.items) ? d.items : [d]))
  const rules: RuleDraft[] = []
  for (const o of objects) {
    if (!isRecord(o) || (o.kind !== 'ClusterRole' && o.kind !== 'Role') || !Array.isArray(o.rules)) continue
    for (const r of o.rules) {
      if (!isRecord(r)) continue
      const list = (v: unknown) => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [])
      if (!list(r.verbs).length || !list(r.resources).length) continue
      rules.push({
        apiGroups: (r.apiGroups === undefined ? [''] : list(r.apiGroups)).map(toDraftGroup),
        resources: list(r.resources),
        verbs: list(r.verbs),
        resourceNames: list(r.resourceNames),
      })
    }
  }
  if (!rules.length) return { error: t('Paste a ClusterRole or a Role with rules that list verbs and resources.') }
  return { rules }
}

const isRecord = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)
