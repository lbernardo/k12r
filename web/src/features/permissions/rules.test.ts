import type { RolePermissionSpec } from '@/lib/types'
import { emptyForm, fromSpec, ruleSummary, toSpec, validateForm } from './rules'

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
