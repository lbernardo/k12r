import { stringify } from 'yaml'
import type { KubeObject } from '@/lib/kube'

// objectYaml renders an object the way kubectl get -o yaml does, minus the
// managedFields noise.
export function objectYaml(o: KubeObject): string {
  const { managedFields: _managedFields, ...metadata } = o.metadata // eslint-disable-line @typescript-eslint/no-unused-vars
  return stringify({ ...o, metadata })
}
