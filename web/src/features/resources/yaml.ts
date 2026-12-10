import { stringify } from 'yaml'
import type { KubeObject } from '@/lib/kube'
import type { KindDef } from '@/lib/kinds'

// objectYaml renders an object the way kubectl get -o yaml does, minus the
// managedFields noise. Items of a list come without apiVersion and kind, so
// they are filled in from the kind being browsed.
export function objectYaml(o: KubeObject, kind?: KindDef): string {
  const { managedFields: _managedFields, ...metadata } = o.metadata // eslint-disable-line @typescript-eslint/no-unused-vars
  const { apiVersion, kind: k, ...rest } = o
  return stringify({ apiVersion: apiVersion ?? kind?.apiVersion, kind: k ?? kind?.kind, ...rest, metadata })
}
