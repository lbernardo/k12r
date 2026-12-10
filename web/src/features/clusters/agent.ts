import type { AgentInstall } from '@/lib/types'

export function shellQuote(v: string): string {
  return /^[A-Za-z0-9._:/@=+-]+$/.test(v) ? v : `'${v.replace(/'/g, `'\\''`)}'`
}

// agentCommands installs the agent chart in the cluster kubectl points at.
// Running it again upgrades the release. The chart path is relative to a
// checkout of the repository until the charts are published.
export function agentCommands(a: AgentInstall): string {
  return [
    'helm upgrade --install k12r-agent ./deploy/helm/k12r-agent \\',
    '  --namespace k12r-system --create-namespace \\',
    `  --set cluster=${shellQuote(a.cluster)} \\`,
    `  --set managerAddress=${shellQuote(a.tunnelAddress)} \\`,
    `  --set token=${shellQuote(a.token)} \\`,
    '  --set-file caCert=k12r-ca.crt',
  ].join('\n')
}
