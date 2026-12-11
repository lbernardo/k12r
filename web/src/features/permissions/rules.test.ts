import type { RolePermissionSpec } from '@/lib/types'
import { emptyForm, fromSpec, matchingClusters, resourceSuggestions, ruleSummary, rulesFromYaml, toSpec, validateForm } from './rules'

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

test('toSpec writes the request settings only while the permission is requestable', () => {
  const base = { ...emptyForm(), clusterNames: ['prod'], allNamespaces: true, clusterRoleRef: 'view' }
  const on = toSpec({ ...base, requestable: true, maxDuration: '2h', approverUsers: ['root'], approverGroups: ['sre'] })
  expect(on).toMatchObject({ requestable: true, maxRequestDuration: '2h', approvers: { users: ['root'], groups: ['sre'] } })

  const off = toSpec({ ...base, requestable: false, maxDuration: '2h', approverGroups: ['sre'] }, on)
  expect(off).not.toHaveProperty('requestable')
  expect(off).not.toHaveProperty('maxRequestDuration')
  expect(off).not.toHaveProperty('approvers')

  const noLimit = toSpec({ ...base, requestable: true }, on)
  expect(noLimit).toEqual({ clusters: { names: ['prod'] }, namespaces: ['*'], clusterRoleRef: 'view', requestable: true })
})

test('validateForm checks the maximum request duration', () => {
  const ok = { ...emptyForm(), name: 'a', clusterNames: ['x'], allNamespaces: true, requestable: true }
  expect(validateForm({ ...ok, maxDuration: '90m' }, { creating: true })).toEqual({})
  expect(validateForm({ ...ok, maxDuration: 'soon' }, { creating: true }).maxDuration).toMatch(/duration/)
  expect(validateForm({ ...ok, requestable: false, maxDuration: 'soon' }, { creating: true })).toEqual({})
})

test('matchingClusters follows names and labels', () => {
  const list: { name: string; labels?: Record<string, string> }[] = [
    { name: 'dev', labels: { env: 'dev', tier: 'a' } },
    { name: 'prod', labels: { env: 'prod' } },
    { name: 'bare' },
  ]
  const form = { ...emptyForm(), clusterNames: ['bare'], selectorLabels: ['env=dev'] }
  expect(matchingClusters(form, list).map((c) => c.name)).toEqual(['dev', 'bare'])
  expect(matchingClusters({ ...emptyForm(), selectorLabels: ['env=dev', 'tier=b'] }, list)).toEqual([])
})

test('rulesFromYaml reads the rules of a ClusterRole or a Role', () => {
  const yaml = `apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata: {name: reader, namespace: x}
rules:
- apiGroups: [""]
  resources: [pods, pods/log]
  verbs: [get, list]
- apiGroups: [apps]
  resources: [deployments]
  resourceNames: [web]
  verbs: ["*"]
---
kind: ClusterRole
rules:
- resources: [nodes]
  verbs: [get]
`
  expect(rulesFromYaml(yaml)).toEqual({
    rules: [
      { apiGroups: ['core'], resources: ['pods', 'pods/log'], verbs: ['get', 'list'], resourceNames: [] },
      { apiGroups: ['apps'], resources: ['deployments'], verbs: ['*'], resourceNames: ['web'] },
      { apiGroups: ['core'], resources: ['nodes'], verbs: ['get'], resourceNames: [] },
    ],
  })
})

test('rulesFromYaml explains what it cannot import', () => {
  expect(rulesFromYaml('kind: Deployment\nspec: {}')).toHaveProperty('error', expect.stringMatching(/ClusterRole or a Role/))
  expect(rulesFromYaml('a: [unclosed')).toHaveProperty('error', expect.stringMatching(/not valid YAML/))
})

describe('resourceSuggestions', () => {
  it('follows the API groups of the rule', () => {
    expect(resourceSuggestions(['apps'])).toEqual(['deployments', 'statefulsets', 'daemonsets', 'replicasets', '*'])
    expect(resourceSuggestions(['apps', 'batch'])).toContain('cronjobs')
    expect(resourceSuggestions(['apps'])).not.toContain('pods')
  })
  it('suggests everything when it cannot know what the groups hold', () => {
    expect(resourceSuggestions([])).toContain('pods')
    expect(resourceSuggestions(['*'])).toContain('jobs')
    expect(resourceSuggestions(['apps', 'argoproj.io'])).toContain('pods')
  })
})
