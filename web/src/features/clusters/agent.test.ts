import { agentCommands, shellQuote } from './agent'

test('shellQuote leaves safe values alone and quotes the rest', () => {
  expect(shellQuote('k12r.example.com:7443')).toBe('k12r.example.com:7443')
  expect(shellQuote("it's")).toBe(`'it'\\''s'`)
})

test('agentCommands creates the secret idempotently and applies the manifests', () => {
  const out = agentCommands({ cluster: 'dev', token: 'tok en', tunnelAddress: 'k12r.example.com:7443', caCert: 'PEM' })
  expect(out).toBe(
    [
      'kubectl create namespace k12r-system --dry-run=client -o yaml | kubectl apply -f -',
      'kubectl -n k12r-system create secret generic k12r-agent \\',
      '  --from-literal=cluster=dev \\',
      '  --from-literal=manager-address=k12r.example.com:7443 \\',
      "  --from-literal=token='tok en' \\",
      '  --from-file=ca.crt=k12r-ca.crt \\',
      '  --dry-run=client -o yaml | kubectl apply -f -',
      'kubectl apply -k config/agent',
    ].join('\n'),
  )
})
