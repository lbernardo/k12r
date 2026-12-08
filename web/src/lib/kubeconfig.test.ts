// @vitest-environment node
import * as x509 from '@peculiar/x509'
import { parse } from 'yaml'
import { clusters } from '@/test/fixtures'
import { mockApi } from '@/test/mockApi'
import { buildKubeconfig, createKubeconfig, kubeUserName, newKeyAndCSR } from './kubeconfig'

const pemToDer = (pem: string) => Uint8Array.from(atob(pem.replace(/-----[^-]+-----|\s/g, '')), (c) => c.charCodeAt(0))

const cert = {
  username: 'vera',
  certificate: '-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n',
  serverCA: '-----BEGIN CERTIFICATE-----\nMIIC\n-----END CERTIFICATE-----\n',
  expiresAt: '2026-12-08T20:00:00Z',
  server: 'https://k12r.example.com:8443',
}

test('newKeyAndCSR signs a P-256 request and keeps a PKCS#8 key', async () => {
  const { csrPem, keyPem } = await newKeyAndCSR()
  const csr = new x509.Pkcs10CertificateRequest(csrPem)
  expect(await csr.verify()).toBe(true)
  expect(csr.publicKey.algorithm).toMatchObject({ name: 'ECDSA', namedCurve: 'P-256' })
  expect(keyPem.startsWith('-----BEGIN PRIVATE KEY-----\n')).toBe(true)
  await expect(
    crypto.subtle.importKey('pkcs8', pemToDer(keyPem), { name: 'ECDSA', namedCurve: 'P-256' }, false, ['sign']),
  ).resolves.toBeDefined()
})

test('kubeUserName matches the CLI', () => {
  expect(kubeUserName('https://k12r.example.com:8443')).toBe('k12r@k12r.example.com-8443')
  expect(kubeUserName('https://k12r.example.com')).toBe('k12r@k12r.example.com')
})

test('buildKubeconfig embeds the certificate, the key and one context per cluster', () => {
  const kc = parse(buildKubeconfig({ cert, keyPem: '-----BEGIN PRIVATE KEY-----\nK\n-----END PRIVATE KEY-----\n', clusters }))
  expect(kc.contexts.map((c: { name: string }) => c.name)).toEqual(['k12r-dev', 'k12r-prod-br'])
  expect(kc['current-context']).toBe('k12r-dev')
  expect(kc.clusters[0].cluster.server).toBe('https://k12r.example.com/k8s/dev')
  expect(atob(kc.clusters[0].cluster['certificate-authority-data'])).toBe(cert.serverCA)
  expect(kc.users[0].name).toBe('k12r@k12r.example.com-8443')
  expect(atob(kc.users[0].user['client-certificate-data'])).toBe(cert.certificate)
  expect(atob(kc.users[0].user['client-key-data'])).toContain('BEGIN PRIVATE KEY')

  const publicCA = parse(buildKubeconfig({ cert: { ...cert, serverCA: undefined }, keyPem: 'k', clusters }))
  expect(publicCA.clusters[0].cluster).not.toHaveProperty('certificate-authority-data')
})

test('createKubeconfig sends only the CSR and keeps reachable clusters', async () => {
  const { calls } = mockApi({ 'POST /api/v1/certificates': cert })
  const out = await createKubeconfig(clusters)
  const body = calls[0]!.body as { csr: string }
  expect(Object.keys(body)).toEqual(['csr'])
  expect(body.csr).toMatch(/^-----BEGIN CERTIFICATE REQUEST-----/)
  expect(out.filename).toBe('k12r-k12r.example.com.kubeconfig')
  expect(parse(out.text).contexts.map((c: { name: string }) => c.name)).toEqual(['k12r-dev'])
})
