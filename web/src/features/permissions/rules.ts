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
