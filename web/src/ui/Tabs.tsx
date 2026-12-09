import * as T from '@radix-ui/react-tabs'
import type { ReactNode } from 'react'

export const Tabs = T.Root

export function TabList({ children, label }: { children: ReactNode; label: string }) {
  return (
    <T.List aria-label={label} className="flex gap-5 border-b border-line">
      {children}
    </T.List>
  )
}

export function Tab({ value, children }: { value: string; children: ReactNode }) {
  return (
    <T.Trigger
      value={value}
      className="-mb-px border-b-2 border-transparent pb-2 text-sm text-muted hover:text-ink data-[state=active]:border-accent data-[state=active]:font-medium data-[state=active]:text-ink"
    >
      {children}
    </T.Trigger>
  )
}

export function TabPanel({ value, children }: { value: string; children: ReactNode }) {
  return (
    <T.Content value={value} className="pt-4 focus-visible:outline-none">
      {children}
    </T.Content>
  )
}
