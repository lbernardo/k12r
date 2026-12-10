import { kindById } from '@/lib/kinds'
import { objectYaml } from './yaml'

const item = { metadata: { name: 'web', namespace: 'a', managedFields: [{ manager: 'x' }] } }

test('list items get apiVersion and kind from the browsed kind, first in the document', () => {
  const y = objectYaml(item, kindById('deployments'))
  expect(y.startsWith('apiVersion: apps/v1\nkind: Deployment\nmetadata:')).toBe(true)
  expect(y).not.toContain('managedFields')
  expect(objectYaml(item, kindById('pods')).startsWith('apiVersion: v1\nkind: Pod\n')).toBe(true)
  expect(objectYaml(item, kindById('ingresses'))).toContain('apiVersion: networking.k8s.io/v1')
})

test('an object that already has apiVersion and kind keeps them', () => {
  const y = objectYaml({ apiVersion: 'v1', kind: 'Pod', ...item }, kindById('deployments'))
  expect(y).toContain('kind: Pod')
  expect(y).not.toContain('Deployment')
})
