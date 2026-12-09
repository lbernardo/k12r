import { useMutation } from '@tanstack/react-query'
import { Download } from 'lucide-react'
import { downloadText } from '@/lib/download'
import { createKubeconfig } from '@/lib/kubeconfig'
import { formatRelative } from '@/lib/time'
import type { ClusterSummary } from '@/lib/types'
import { Button } from '@/ui/Button'
import { errorMessage } from '@/ui/ErrorBanner'
import { useToast } from '@/ui/Toast'

export function KubeconfigButton({ clusters }: { clusters: ClusterSummary[] }) {
  const toast = useToast()
  const reachable = clusters.filter((c) => c.accessible).length
  const make = useMutation({
    mutationFn: () => createKubeconfig(clusters),
    onSuccess: (k) => {
      downloadText(k.filename, k.text, 'application/yaml')
      toast({ tone: 'ok', text: `Downloaded ${k.filename}. Its certificate expires ${formatRelative(k.expiresAt)}.` })
    },
    onError: (e) => toast({ tone: 'danger', text: errorMessage(e) }),
  })
  return (
    <Button
      variant="primary"
      disabled={reachable === 0 || make.isPending}
      title={reachable === 0 ? 'You have no clusters to connect to yet' : undefined}
      onClick={() => make.mutate()}
    >
      <Download aria-hidden className="size-4" />
      {make.isPending ? 'Creating…' : 'Download kubeconfig'}
    </Button>
  )
}
