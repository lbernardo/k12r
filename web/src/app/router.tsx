import { createBrowserRouter, type RouteObject } from 'react-router'
import { AccessRequestDetailPage } from '@/features/access/AccessRequestDetailPage'
import { AccessRequestsPage } from '@/features/access/AccessRequestsPage'
import { RequestAccessPage } from '@/features/access/RequestAccessPage'
import { AuditPage } from '@/features/audit/AuditPage'
import { LoginPage } from '@/features/auth/LoginPage'
import { ClusterDetailPage } from '@/features/clusters/ClusterDetailPage'
import { ClusterFormPage } from '@/features/clusters/ClusterFormPage'
import { ClustersPage } from '@/features/clusters/ClustersPage'
import { LogsPage } from '@/features/resources/LogsPage'
import { TerminalPage } from '@/features/resources/TerminalPage'
import { OverviewPage } from '@/features/overview/OverviewPage'
import { GroupDetailPage } from '@/features/groups/GroupDetailPage'
import { GroupFormPage } from '@/features/groups/GroupFormPage'
import { GroupsPage } from '@/features/groups/GroupsPage'
import { PermissionDetailPage } from '@/features/permissions/PermissionDetailPage'
import { PermissionFormPage } from '@/features/permissions/PermissionFormPage'
import { PermissionsPage } from '@/features/permissions/PermissionsPage'
import { ProfilePage } from '@/features/profile/ProfilePage'
import { SettingsLayout } from '@/features/settings/SettingsLayout'
import { settingsSections } from '@/features/settings/sections'
import { UserDetailPage } from '@/features/users/UserDetailPage'
import { UserFormPage } from '@/features/users/UserFormPage'
import { UsersPage } from '@/features/users/UsersPage'
import { RequireAuth, RequireRole } from '@/lib/auth'
import { NotFound } from './NotFound'
import { Shell } from './Shell'

// appRoutes are the signed-in pages; each feature adds its routes here.
export const appRoutes: RouteObject[] = [
  { index: true, element: <OverviewPage /> },
  { path: 'clusters', element: <ClustersPage /> },
  { path: 'clusters/new', element: <RequireRole role="admin"><ClusterFormPage /></RequireRole> },
  { path: 'clusters/:name', element: <ClusterDetailPage /> },
  { path: 'clusters/:name/logs/:ns/:pod', element: <LogsPage /> },
  { path: 'clusters/:name/terminal/:ns/:pod', element: <TerminalPage /> },
  { path: 'clusters/:name/edit', element: <RequireRole role="admin"><ClusterFormPage /></RequireRole> },
  { path: 'access', element: <AccessRequestsPage /> },
  { path: 'access/new', element: <RequestAccessPage /> },
  { path: 'access/:name', element: <AccessRequestDetailPage /> },
  { path: 'users', element: <RequireRole role="reader"><UsersPage /></RequireRole> },
  { path: 'users/new', element: <RequireRole role="admin"><UserFormPage /></RequireRole> },
  { path: 'users/:name', element: <RequireRole role="reader"><UserDetailPage /></RequireRole> },
  { path: 'users/:name/edit', element: <RequireRole role="admin"><UserFormPage /></RequireRole> },
  { path: 'groups', element: <RequireRole role="reader"><GroupsPage /></RequireRole> },
  { path: 'groups/new', element: <RequireRole role="admin"><GroupFormPage /></RequireRole> },
  { path: 'groups/:name', element: <RequireRole role="reader"><GroupDetailPage /></RequireRole> },
  { path: 'groups/:name/edit', element: <RequireRole role="admin"><GroupFormPage /></RequireRole> },
  { path: 'permissions', element: <RequireRole role="reader"><PermissionsPage /></RequireRole> },
  { path: 'permissions/new', element: <RequireRole role="admin"><PermissionFormPage /></RequireRole> },
  { path: 'permissions/:name', element: <RequireRole role="reader"><PermissionDetailPage /></RequireRole> },
  { path: 'permissions/:name/edit', element: <RequireRole role="admin"><PermissionFormPage /></RequireRole> },
  { path: 'audit', element: <AuditPage /> },
  { path: 'profile', element: <ProfilePage /> },
  {
    path: 'settings',
    element: <RequireRole role="admin"><SettingsLayout /></RequireRole>,
    children: settingsSections.map((s) => (s.path ? { path: s.path, element: s.element } : { index: true, element: s.element })),
  },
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
