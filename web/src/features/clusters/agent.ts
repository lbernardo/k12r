import type { AgentInstall } from '@/lib/types'

export function shellQuote(v: string): string {
  return /^[A-Za-z0-9._:/@=+-]+$/.test(v) ? v : `'${v.replace(/'/g, `'\\''`)}'`
}

// agentCommands installs the agent in the cluster kubectl points at. Running
// it again updates the secret.
export function agentCommands(a: AgentInstall): string {
  return [
    'kubectl create namespace k12r-system --dry-run=client -o yaml | kubectl apply -f -',
    'kubectl -n k12r-system create secret generic k12r-agent \\',
    `  --from-literal=cluster=${shellQuote(a.cluster)} \\`,
    `  --from-literal=manager-address=${shellQuote(a.tunnelAddress)} \\`,
    `  --from-literal=token=${shellQuote(a.token)} \\`,
    '  --from-file=ca.crt=k12r-ca.crt \\',
    '  --dry-run=client -o yaml | kubectl apply -f -',
    'kubectl apply -k config/agent',
  ].join('\n')
}
