import { Tag } from '@/ui/Status'

export function TagList({ items }: { items?: string[] }) {
  if (!items?.length) return <span className="text-muted">—</span>
  return (
    <span className="flex flex-wrap gap-1">
      {items.map((x) => (
        <Tag key={x}>{x}</Tag>
      ))}
    </span>
  )
}
