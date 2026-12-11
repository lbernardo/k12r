import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { cn } from './cn'
import { t } from '@/i18n'

export interface Column<T> {
  key: string
  header: string
  cell: (row: T) => ReactNode
  className?: string
}

// DataTable is a dense table. With rowHref the first cell holds a link that
// covers the whole row, so the row is one keyboard stop.
export function DataTable<T>({ columns, rows, rowKey, rowHref, empty, caption }: {
  columns: Column<T>[]
  rows: T[]
  rowKey: (row: T) => string
  rowHref?: (row: T) => string
  empty?: ReactNode
  caption: string
}) {
  if (rows.length === 0 && empty) return <>{empty}</>
  return (
    <div className="overflow-x-auto border border-line bg-surface">
      <table className="w-full border-collapse text-left text-[13px]">
        <caption className="sr-only">{caption}</caption>
        <thead>
          <tr className="border-b border-line">
            {columns.map((c) => (
              <th key={c.key} scope="col" className={cn('h-8 px-3 text-2xs font-medium tracking-wider text-muted uppercase', c.className)}>
                {t(c.header)}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => {
            const href = rowHref?.(row)
            return (
              <tr
                key={rowKey(row)}
                className={cn('border-b border-line last:border-b-0', href && 'relative focus-within:bg-raised hover:bg-raised')}
              >
                {columns.map((c, i) => (
                  <td key={c.key} className={cn('h-9 px-3 align-middle', c.className)}>
                    {i === 0 && href ? (
                      <Link to={href} className="after:absolute after:inset-0 focus-visible:outline-none">
                        {c.cell(row)}
                      </Link>
                    ) : (
                      c.cell(row)
                    )}
                  </td>
                ))}
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}
