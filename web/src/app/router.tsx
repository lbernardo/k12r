import { createBrowserRouter, type RouteObject } from 'react-router'
import { LoginPage } from '@/features/auth/LoginPage'
import { ClusterDetailPage } from '@/features/clusters/ClusterDetailPage'
import { ClusterFormPage } from '@/features/clusters/ClusterFormPage'
import { ClustersPage } from '@/features/clusters/ClustersPage'
import { OverviewPage } from '@/features/overview/OverviewPage'
import { RequireAuth, RequireRole } from '@/lib/auth'
import { NotFound } from './NotFound'
import { Shell } from './Shell'

// appRoutes are the signed-in pages; each feature adds its routes here.
export const appRoutes: RouteObject[] = [
  { index: true, element: <OverviewPage /> },
  { path: 'clusters', element: <ClustersPage /> },
  { path: 'clusters/new', element: <RequireRole role="admin"><ClusterFormPage /></RequireRole> },
  { path: 'clusters/:name', element: <ClusterDetailPage /> },
  { path: 'clusters/:name/edit', element: <RequireRole role="admin"><ClusterFormPage /></RequireRole> },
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
