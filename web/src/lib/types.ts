// Mirrors internal/apitypes and the CRDs in api/v1alpha1.

export type Role = 'admin' | 'viewer'
export type Provider = 'local' | 'oidc'

export interface Me {
  username: string
  email: string
  displayName?: string
  authProvider: Provider
  authMethod: string
  roles: Role[]
  groups: string[]
  clusters: string[]
  mfaEnabled: boolean
  mfaRequired: boolean
  csrfToken?: string
}

export interface List<T> {
  items: T[]
}

export interface ObjectMeta {
  name: string
  resourceVersion?: string
  uid?: string
  creationTimestamp?: string
  labels?: Record<string, string>
}

export interface Condition {
  type: string
  status: 'True' | 'False' | 'Unknown'
  reason?: string
  message?: string
  lastTransitionTime?: string
}

export interface Grant {
  user: string
  cluster: string
  rolePermission: string
  source: string // "direct", "group:<name>" or "request:<name>"
  expiresAt?: string
}

export interface User {
  metadata: ObjectMeta
  spec: {
    email: string
    displayName?: string
    authProvider?: Provider
    disabled?: boolean
    roles?: Role[]
    rolePermissions?: string[]
  }
  status?: {
    groups?: string[]
    idpGroups?: string[]
    effectivePermissions?: Omit<Grant, 'user'>[]
    lastLogin?: string
    mfaEnabled?: boolean
  }
}

export interface Group {
  metadata: ObjectMeta
  spec: {
    displayName?: string
    members?: string[]
    oidcGroups?: string[]
    rolePermissions?: string[]
  }
}

export interface PolicyRule {
  apiGroups?: string[]
  resources?: string[]
  verbs: string[]
  resourceNames?: string[]
}

export interface LabelSelectorRequirement {
  key: string
  operator: 'In' | 'NotIn' | 'Exists' | 'DoesNotExist'
  values?: string[]
}

export interface LabelSelector {
  matchLabels?: Record<string, string>
  matchExpressions?: LabelSelectorRequirement[]
}

export interface RolePermissionSpec {
  description?: string
  clusters: { names?: string[]; selector?: LabelSelector }
  namespaces: string[]
  clusterRoleRef?: string
  rules?: PolicyRule[]
  requestable?: boolean
  maxRequestDuration?: string
  approvers?: { users?: string[]; groups?: string[] }
}

export interface RolePermission {
  metadata: ObjectMeta
  spec: RolePermissionSpec
  status?: { matchedClusters?: string[]; conditions?: Condition[] }
}

export type ClusterPhase = 'Pending' | 'Connected' | 'Disconnected'

export interface ClusterObject {
  metadata: ObjectMeta
  spec: { displayName?: string; description?: string }
  status?: {
    phase?: ClusterPhase
    lastHeartbeat?: string
    kubernetesVersion?: string
    agentVersion?: string
    rbacSync?: { lastSyncTime?: string; appliedObjects?: number; error?: string }
    conditions?: Condition[]
  }
}

export interface ClusterSummary {
  name: string
  displayName?: string
  description?: string
  labels?: Record<string, string>
  phase: ClusterPhase | ''
  server: string
  accessible: boolean
  lastHeartbeat?: string
  kubernetesVersion?: string
  agentVersion?: string
}

export interface AgentInstall {
  cluster: string
  token: string
  tunnelAddress: string
  caCert: string
}

export interface Session {
  id: string
  createdAt: string
  expiresAt: string
  lastSeenAt: string
  sourceIP: string
  userAgent: string
  current: boolean
}

export interface AuditEvent {
  id: number
  time: string
  type: string
  username: string
  groups: string[]
  cluster?: string
  verb?: string
  resource?: string
  subresource?: string
  namespace?: string
  name?: string
  statusCode: number
  latencyMs: number
  sourceIP?: string
  userAgent?: string
  requestID?: string
  details: Record<string, unknown>
}

export interface AuditPage {
  items: AuditEvent[]
  next?: string
}

export interface Settings {
  externalURL: string
  tunnelAddress: string
  certTTL: string
  /** The deployment's value (--cert-ttl); certTTL is the one in effect. */
  certTTLDefault?: string
  certTTLEditable: boolean
  sessionTTL: string
  auditRetention: string
  auditFailClosed: boolean
  requireAdminMFA: boolean
  oidc: OIDCSettings
}

/** Single sign-on as the API reports it; the client secret is never included. */
export interface OIDCSettings {
  enabled: boolean
  /** "helm" when the deployment sets it (read-only here), "console" when an admin did. */
  source?: 'helm' | 'console'
  issuerURL?: string
  clientID?: string
  secretSet: boolean
  groupsClaim?: string
  scopes?: string[]
  autoProvision: boolean
  redirectURL?: string
}

export interface OIDCConfigRequest {
  issuerURL: string
  clientID: string
  clientSecret?: string
  groupsClaim?: string
  scopes?: string[]
  autoProvision: boolean
}

export interface OIDCTestResult {
  issuer: string
  authorizationEndpoint: string
  tokenEndpoint: string
  warnings?: string[]
}

export type LoginStatus = 'ok' | 'mfa_required' | 'mfa_enrollment_required'

export interface MFAEnrollment {
  secret: string
  uri: string
}

export type MFAMethod = 'totp' | 'webauthn'

export interface LoginResponse {
  status: LoginStatus
  methods?: MFAMethod[]
  enrollment?: MFAEnrollment
}

export interface AuthProviders {
  local: boolean
  oidc: boolean
  webauthn?: boolean
}

export interface SecurityKey {
  id: string
  name: string
  createdAt: string
  lastUsedAt?: string
}

export interface MFAStatus {
  totp: boolean
  securityKeys: SecurityKey[]
}

export interface KubeObject {
  apiVersion?: string
  kind: string
  metadata: { name: string; namespace?: string }
  [field: string]: unknown
}

export interface RolePermissionPreview {
  matchedClusters: string[]
  grants: Grant[]
  objects: Record<string, KubeObject[]>
}

export interface Certificate {
  username: string
  certificate: string
  serverCA?: string
  expiresAt: string
  server: string
}

export interface ClusterAccess {
  user: string
  rolePermission: string
  source: string
  expiresAt?: string
}

export type AccessRequestState = 'Pending' | 'Approved' | 'Denied' | 'Expired' | 'Revoked'

export interface AccessRequest {
  name: string
  user: string
  rolePermission: string
  clusters: string[]
  duration: string
  reason: string
  state: AccessRequestState
  message?: string
  createdAt: string
  reviewedBy?: string
  reviewComment?: string
  reviewedAt?: string
  expiresAt?: string
  canReview: boolean
  canRevoke: boolean
}

export interface RequestablePermission {
  name: string
  description?: string
  clusters: string[]
  namespaces: string[]
  maxDuration: string
  approvers: string[]
}

export interface BackupS3 {
  endpoint: string
  region: string
  bucket: string
  prefix: string
  usePathStyle: boolean
  accessKeyId: string
}

export interface BackupResult {
  time: string
  ok: boolean
  trigger: 'schedule' | 'manual'
  key?: string
  size?: number
  durationMs: number
  pruned?: number
  error?: string
}

export interface BackupSettings {
  readOnly: boolean
  enabled: boolean
  schedule: string
  retention: number
  s3: BackupS3
  secretAccessKeySet: boolean
  passphraseSet: boolean
  lastResult?: BackupResult
  running: boolean
}

export interface BackupUpdate {
  enabled: boolean
  schedule: string
  retention: number
  s3: BackupS3
  secretAccessKey?: string
  passphrase?: string
  clearPassphrase?: boolean
}

export interface BackupObject {
  key: string
  size: number
  createdAt: string
  encrypted: boolean
  status: 'complete'
}
