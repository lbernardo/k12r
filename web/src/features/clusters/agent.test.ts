import { agentCommands, shellQuote } from './agent'

test('shellQuote leaves safe values alone and quotes the rest', () => {
  expect(shellQuote('k12r.example.com:7443')).toBe('k12r.example.com:7443')
  expect(shellQuote("it's")).toBe(`'it'\\''s'`)
})

test('agentCommands installs the agent chart', () => {
  const out = agentCommands({ cluster: 'dev', token: 'tok en', tunnelAddress: 'k12r.example.com:7443', caCert: 'PEM' })
  expect(out).toBe(
    [
      'helm upgrade --install k12r-agent oci://registry-1.docker.io/lbernardo12/k12r-agent --version 0.1.0 \\',
      '  --namespace k12r-system --create-namespace \\',
      '  --set cluster=dev \\',
      '  --set managerAddress=k12r.example.com:7443 \\',
      "  --set token='tok en' \\",
      '  --set-file caCert=k12r-ca.crt',
    ].join('\n'),
  )
})
