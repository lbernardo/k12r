import { QueryClientProvider, type QueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { RouterProvider } from 'react-router'
import { meKey } from '@/lib/auth'
import { makeQueryClient } from '@/lib/queryClient'
import { ToastProvider } from '@/ui/Toast'
import { createRouter } from './router'

export function App() {
  // A 401 anywhere reloads /me; <RequireAuth> then sends the user to sign in.
  const [queryClient] = useState(() => {
    const qc: QueryClient = makeQueryClient(() => void qc.invalidateQueries({ queryKey: meKey }))
    return qc
  })
  const [router] = useState(createRouter)
  return (
    <QueryClientProvider client={queryClient}>
      <ToastProvider>
        <RouterProvider router={router} />
      </ToastProvider>
    </QueryClientProvider>
  )
}
