import { createContext, useCallback, useContext, useRef, useState, type ReactNode } from 'react'
import { cn } from './cn'

interface ToastInput {
  tone: 'ok' | 'danger'
  text: string
}
interface ToastItem extends ToastInput {
  id: number
}

const ToastContext = createContext<(t: ToastInput) => void>(() => {})

export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<ToastItem[]>([])
  const nextId = useRef(0)
  const push = useCallback((t: ToastInput) => {
    const id = ++nextId.current
    setItems((xs) => [...xs, { ...t, id }])
    window.setTimeout(() => setItems((xs) => xs.filter((x) => x.id !== id)), 5000)
  }, [])
  return (
    <ToastContext.Provider value={push}>
      {children}
      <div aria-live="polite" className="fixed right-4 bottom-4 z-50 flex w-80 flex-col gap-2">
        {items.map((t) => (
          <div key={t.id} className="flex items-start gap-2 border border-line bg-surface px-3 py-2 shadow-lg">
            <span aria-hidden className={cn('mt-1.5 size-1.5 shrink-0 rounded-full', t.tone === 'ok' ? 'bg-ok' : 'bg-danger')} />
            <p>{t.text}</p>
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  )
}

export const useToast = () => useContext(ToastContext)
