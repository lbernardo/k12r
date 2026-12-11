import { Link } from 'react-router'
import { enc } from '@/lib/api'
import type { KindDef } from '@/lib/kinds'
import type { KubeObject } from '@/lib/kube'
import { buttonClass } from '@/ui/Button'
import { CopyButton } from '@/ui/CopyButton'
import { Drawer } from '@/ui/Drawer'
import { objectYaml } from './yaml'
import { t } from '@/i18n'

export function ObjectDrawer({ cluster, kind, object, onClose }: {
  cluster: string
  kind: KindDef
  object: KubeObject | undefined
  onClose: () => void
}) {
  const text = object ? objectYaml(object, kind) : ''
  const ns = object?.metadata.namespace
  return (
    <Drawer open={!!object} onOpenChange={(open) => !open && onClose()} title={object ? `${kind.label} / ${object.metadata.name}` : kind.label}>
      {object && (
        <div className="flex flex-col gap-3">
          <div className="flex items-center gap-2">
            {kind.id === 'pods' && ns && (
              <>
                <Link to={`/clusters/${enc(cluster)}/logs/${enc(ns)}/${enc(object.metadata.name)}`} className={buttonClass('secondary', 'sm')}>
                  {t('Logs')}
                </Link>
                <a
                  href={`/clusters/${enc(cluster)}/terminal/${enc(ns)}/${enc(object.metadata.name)}`}
                  target="_blank"
                  rel="noopener"
                  className={buttonClass('secondary', 'sm')}
                >
                  {t('Terminal')}
                </a>
              </>
            )}
            <span className="ml-auto">
              <CopyButton text={text} label={t('Copy YAML')} />
            </span>
          </div>
          <pre className="font-mono text-xs whitespace-pre-wrap">{text}</pre>
        </div>
      )}
    </Drawer>
  )
}
