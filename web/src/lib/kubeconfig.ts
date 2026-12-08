import 'reflect-metadata'
import * as x509 from '@peculiar/x509'
import { stringify } from 'yaml'
import { api } from './api'
import type { Certificate, ClusterSummary } from './types'

const ecdsa = { name: 'ECDSA', namedCurve: 'P-256', hash: 'SHA-256' } as const

export function bytesToBase64(bytes: Uint8Array): string {
  let s = ''
  for (const b of bytes) s += String.fromCharCode(b)
  return btoa(s)
}

const textToBase64 = (text: string) => bytesToBase64(new TextEncoder().encode(text))

export function toPem(der: ArrayBuffer, label: string): string {
  const lines = bytesToBase64(new Uint8Array(der)).match(/.{1,64}/g) ?? []
  return `-----BEGIN ${label}-----\n${lines.join('\n')}\n-----END ${label}-----\n`
}

// newKeyAndCSR creates a P-256 key in the browser. Only the CSR is sent to
// the server; the private key goes straight into the downloaded file.
export async function newKeyAndCSR(): Promise<{ csrPem: string; keyPem: string }> {
  x509.cryptoProvider.set(globalThis.crypto)
  const keys = await globalThis.crypto.subtle.generateKey(ecdsa, true, ['sign', 'verify'])
  const csr = await x509.Pkcs10CertificateRequestGenerator.create({ name: 'CN=k12r-web', keys, signingAlgorithm: ecdsa })
  const pkcs8 = await globalThis.crypto.subtle.exportKey('pkcs8', keys.privateKey)
  return { csrPem: csr.toString('pem'), keyPem: toPem(pkcs8, 'PRIVATE KEY') }
}

// kubeUserName matches the user entry `k12r login` writes.
export function kubeUserName(server: string): string {
  const u = new URL(server)
  return `k12r@${u.hostname}${u.port ? `-${u.port}` : ''}`
}

export function buildKubeconfig({ cert, keyPem, clusters }: { cert: Certificate; keyPem: string; clusters: ClusterSummary[] }): string {
  const user = kubeUserName(cert.server)
  const ca = cert.serverCA ? { 'certificate-authority-data': textToBase64(cert.serverCA) } : {}
  const contexts = clusters.map((c) => ({ name: `k12r-${c.name}`, context: { cluster: `k12r-${c.name}`, user } }))
  return stringify({
    apiVersion: 'v1',
    kind: 'Config',
    preferences: {},
    clusters: clusters.map((c) => ({ name: `k12r-${c.name}`, cluster: { server: c.server, ...ca } })),
    users: [
      {
        name: user,
        user: { 'client-certificate-data': textToBase64(cert.certificate), 'client-key-data': textToBase64(keyPem) },
      },
    ],
    contexts,
    'current-context': contexts[0]?.name ?? '',
  })
}

export async function createKubeconfig(clusters: ClusterSummary[]) {
  const { csrPem, keyPem } = await newKeyAndCSR()
  const cert = await api.post<Certificate>('/api/v1/certificates', { csr: csrPem })
  return {
    filename: `k12r-${new URL(cert.server).hostname}.kubeconfig`,
    text: buildKubeconfig({ cert, keyPem, clusters: clusters.filter((c) => c.accessible) }),
    expiresAt: cert.expiresAt,
  }
}
