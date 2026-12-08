import type { ReactNode } from 'react'
import { CopyButton } from './CopyButton'

export function CodeBlock({ children, copy }: { children: ReactNode; copy?: string }) {
  return (
    <div className="relative">
      <pre className="overflow-x-auto border border-line bg-raised p-3 pr-24 font-mono text-xs leading-5 text-ink">{children}</pre>
      {copy !== undefined && (
        <div className="absolute top-1.5 right-1.5">
          <CopyButton text={copy} />
        </div>
      )}
    </div>
  )
}
