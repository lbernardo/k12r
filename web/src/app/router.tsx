import { createBrowserRouter, type RouteObject } from 'react-router'
import { LoginPage } from '@/features/auth/LoginPage'
import { RequireAuth } from '@/lib/auth'
import { NotFound } from './NotFound'
import { Shell } from './Shell'

// appRoutes are the signed-in pages; each feature adds its routes here.
export const appRoutes: RouteObject[] = [
  { path: '*', element: <NotFound /> },
]

export const routes: RouteObject[] = [
  { path: '/login', element: <LoginPage /> },
  {
    element: (
      <RequireAuth>
        <Shell />
      </RequireAuth>
    ),
    children: appRoutes,
  },
]

export const createRouter = () => createBrowserRouter(routes)
