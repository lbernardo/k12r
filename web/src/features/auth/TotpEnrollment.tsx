import QRCode from 'qrcode'
import { useEffect, useState } from 'react'
import type { MFAEnrollment } from '@/lib/types'
import { t } from '@/i18n'

export const formatSecret = (secret: string) => secret.match(/.{1,4}/g)?.join(' ') ?? secret

// TotpEnrollment shows the QR code (rendered locally, never sent anywhere)
// and the key for apps that cannot scan.
export function TotpEnrollment({ enrollment }: { enrollment: MFAEnrollment }) {
  const [src, setSrc] = useState<string | null>(null)
  useEffect(() => {
    let live = true
    QRCode.toString(enrollment.uri, { type: 'svg', margin: 1, errorCorrectionLevel: 'M', color: { dark: '#0e1726', light: '#ffffff' } })
      .then((svg) => live && setSrc(`data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`))
      .catch(() => live && setSrc(null))
    return () => {
      live = false
    }
  }, [enrollment.uri])

  return (
    <div className="flex flex-col gap-3">
      <p className="text-muted">{t('Scan the code with an authenticator app, then enter the 6-digit code it shows.')}</p>
      <div className="grid size-44 place-items-center self-center border border-line bg-[#ffffff] p-2">
        {src ? <img src={src} alt={t('QR code for your authenticator app')} className="size-40" /> : <span className="text-muted">…</span>}
      </div>
      <div>
        <p className="text-xs text-muted">{t("Can't scan? Enter this key:")}</p>
        <p className="font-mono text-sm tracking-wide select-all">{formatSecret(enrollment.secret)}</p>
      </div>
    </div>
  )
}
