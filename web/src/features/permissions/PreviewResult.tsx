import { useMutation } from '@tanstack/react-query'
import { stringify } from 'yaml'
import { api } from '@/lib/api'
import type { RolePermissionPreview, RolePermissionSpec } from '@/lib/types'
import { AccessPath, grantPath } from '@/ui/AccessPath'
import { CodeBlock } from '@/ui/CodeBlock'
import { DataTable } from '@/ui/DataTable'
import { EmptyState } from '@/ui/EmptyState'
import { Tag } from '@/ui/Status'
import { t } from '@/i18n'

export function usePreview() {
  return useMutation({
    mutationFn: (rp: { metadata: { name: string }; spec: RolePermissionSpec }) =>
      api.post<RolePermissionPreview>('/api/v1/rolepermissions/preview', rp),
  })
}

export const objectsYaml = (objects: unknown[]) => objects.map((o) => stringify(o).trimEnd()).join('\n---\n')

export function PreviewResult({ preview }: { preview: RolePermissionPreview }) {
  return (
    <div className="flex flex-col gap-5">
      <div>
        <h3 className="mb-1.5 text-xs font-medium text-muted">{t('Matching clusters')}</h3>
        {preview.matchedClusters.length ? (
          <span className="flex flex-wrap gap-1">{preview.matchedClusters.map((c) => <Tag key={c}>{c}</Tag>)}</span>
        ) : (
          <p className="text-warn">{t('No cluster matches yet. Check the names and labels.')}</p>
        )}
      </div>
      <div>
        <h3 className="mb-1.5 text-xs font-medium text-muted">{t('Who gets access')}</h3>
        <DataTable
          caption={t('Who gets access')}
          columns={[
            { key: 'path', header: t('Access'), cell: (g) => <AccessPath segments={grantPath(g)} linked={false} /> },
          ]}
          rows={preview.grants}
          rowKey={(g) => `${g.user}/${g.cluster}/${g.source}`}
          empty={<EmptyState title={t('Nobody has it yet')} body={t('Give it to users or groups after creating it.')} />}
        />
      </div>
      {Object.entries(preview.objects).map(([cluster, objects]) => (
        <div key={cluster}>
          <h3 className="mb-1.5 text-xs font-medium text-muted">
            {t('Applied in')} <span className="font-mono text-ink">{cluster}</span>
          </h3>
          <CodeBlock copy={objectsYaml(objects)}>{objectsYaml(objects)}</CodeBlock>
        </div>
      ))}
    </div>
  )
}
