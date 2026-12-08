import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api, enc } from './api'
import type { ClusterSummary, List, ObjectMeta } from './types'

export type Resource = 'users' | 'groups' | 'rolepermissions' | 'clusters'

export interface KubeResource {
  metadata: ObjectMeta
  spec: unknown
}

export const resourceKey = (r: Resource, name?: string): readonly string[] => (name === undefined ? ['res', r] : ['res', r, name])
export const objectPath = (r: Resource, name?: string) => `/api/v1/${r}${name === undefined ? '' : `/${enc(name)}`}`

export const clustersKey = ['clusters'] as const

// useClusters lists clusters; admins and viewers get all of them with
// `accessible` set, everyone else only those they can reach.
export function useClusters() {
  return useQuery({
    queryKey: clustersKey,
    queryFn: ({ signal }) => api.get<List<ClusterSummary>>('/api/v1/clusters', signal).then((l) => l.items),
  })
}

export function useList<T>(r: Exclude<Resource, 'clusters'>, enabled = true) {
  return useQuery({
    queryKey: resourceKey(r),
    queryFn: ({ signal }) => api.get<List<T>>(objectPath(r), signal).then((l) => l.items),
    enabled,
  })
}

export function useObject<T>(r: Resource, name: string, enabled = true) {
  return useQuery({
    queryKey: resourceKey(r, name),
    queryFn: ({ signal }) => api.get<T>(objectPath(r, name), signal),
    enabled,
  })
}

// useSave creates the object when it has no resourceVersion and replaces it
// otherwise (the server answers 409 if someone changed it in between).
export function useSave<T extends KubeResource>(r: Resource) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (obj: T) =>
      obj.metadata.resourceVersion ? api.put<T>(objectPath(r, obj.metadata.name), obj) : api.post<T>(objectPath(r), obj),
    onSuccess: (saved) => {
      qc.setQueryData(resourceKey(r, saved.metadata.name), saved)
      void qc.invalidateQueries({ queryKey: resourceKey(r), exact: true })
      if (r === 'clusters') void qc.invalidateQueries({ queryKey: clustersKey })
    },
  })
}

export function useRemove(r: Resource) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (name: string) => api.del(objectPath(r, name)),
    onSuccess: (_, name) => {
      qc.removeQueries({ queryKey: resourceKey(r, name) })
      void qc.invalidateQueries({ queryKey: resourceKey(r), exact: true })
      if (r === 'clusters') void qc.invalidateQueries({ queryKey: clustersKey })
    },
  })
}
