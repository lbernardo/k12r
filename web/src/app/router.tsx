import { createBrowserRouter, type RouteObject } from 'react-router'
import { RequireAuth } from '@/lib/auth'
import { NotFound } from './NotFound'
import { Shell } from './Shell'

// appRoutes are the signed-in pages; each feature adds its routes here.
export const appRoutes: RouteObject[] = [
  { path: '*', element: <NotFound /> },
]

export const routes: RouteObject[] = [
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
