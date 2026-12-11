import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api, enc } from './api'
import { msg } from '@/i18n'

export type ChannelKind = 'webhook' | 'slack' | 'teams' | 'discord' | 'email'

export interface NotificationChannel {
  id: string
  name: string
  kind: ChannelKind
  enabled: boolean
  events: string[]
  url?: string // generic webhook only
  target?: string // host of a secret URL (Slack, Teams, Discord)
  allowPrivate: boolean
  host?: string
  port?: number
  tls?: string
  username?: string
  from?: string
  to?: string[]
  // Names of the secrets that are stored ("url", "secret", "password"); never their values.
  secretsSet: string[]
  lastAttemptAt?: string
  lastOK?: boolean
  lastError?: string
  lastEvent?: string
  createdAt: string
}

export interface ChannelInput {
  name: string
  kind: ChannelKind
  enabled: boolean
  events: string[]
  url?: string
  allowPrivate?: boolean
  secret?: string
  rotateSecret?: boolean
  host?: string
  port?: number
  tls?: string
  username?: string
  password?: string
  from?: string
  to?: string[]
}

export type SavedChannel = NotificationChannel & { generatedSecret?: string }

export const kindLabels: Record<ChannelKind, string> = {
  webhook: msg('Webhook'),
  slack: msg('Slack'),
  teams: msg('Microsoft Teams'),
  discord: msg('Discord'),
  email: msg('E-mail (SMTP)'),
}

export const eventLabels: Record<string, string> = {
  'request.created': msg('Request created'),
  'request.approved': msg('Request approved'),
  'request.denied': msg('Request denied'),
  'request.revoked': msg('Request revoked or cancelled'),
  'request.expired': msg('Access expired'),
  test: msg('Test'),
}

const key = ['notification-channels'] as const

export function useChannels() {
  return useQuery({
    queryKey: key,
    queryFn: ({ signal }) => api.get<{ items: NotificationChannel[]; events: string[] }>('/api/v1/notifications/channels', signal),
  })
}

export function useSaveChannel(id?: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (in_: ChannelInput) =>
      id ? api.put<SavedChannel>(`/api/v1/notifications/channels/${enc(id)}`, in_) : api.post<SavedChannel>('/api/v1/notifications/channels', in_),
    onSuccess: () => qc.invalidateQueries({ queryKey: key }),
  })
}

export function useDeleteChannel() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => api.del(`/api/v1/notifications/channels/${enc(id)}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: key }),
  })
}

export function useTestChannel() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => api.post(`/api/v1/notifications/channels/${enc(id)}/test`),
    // Success and failure both change the channel's last status.
    onSettled: () => qc.invalidateQueries({ queryKey: key }),
  })
}
