import type { ClusterSummary, Me } from '@/lib/types'

export const viewer: Me = {
  username: 'vera',
  email: 'vera@acme.com',
  authProvider: 'local',
  authMethod: 'session',
  roles: ['viewer'],
  groups: [],
  clusters: ['dev'],
  mfaEnabled: false,
  mfaRequired: false,
  csrfToken: 'csrf-vera',
}

export const admin: Me = { ...viewer, username: 'root', email: 'root@acme.com', roles: ['admin'], csrfToken: 'csrf-root' }

export const plain: Me = { ...viewer, username: 'alice', email: 'alice@acme.com', roles: [], csrfToken: 'csrf-alice' }

export const clusters: ClusterSummary[] = [
  {
    name: 'dev',
    displayName: 'Development',
    labels: { env: 'dev' },
    phase: 'Connected',
    server: 'https://k12r.example.com/k8s/dev',
    accessible: true,
    lastHeartbeat: '2026-12-08T11:59:48Z',
    kubernetesVersion: 'v1.36.2',
    agentVersion: '0.4.0',
  },
  {
    name: 'prod-br',
    labels: { env: 'prod' },
    phase: 'Disconnected',
    server: 'https://k12r.example.com/k8s/prod-br',
    accessible: false,
  },
]
