import './index.css'
import './i18n'

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter, Navigate, Route, Routes, useSearchParams } from 'react-router'

import { ApiError } from '@/api/client'
import { AppLayout } from '@/app/layout'
import { page } from '@/app/lazy'
import { AdminLayout } from '@/features/admin/common'
import { LoginPage } from '@/features/auth/auth'

// Each page is its own chunk, loaded when first opened; sign-in and the shells load at once.
const AuditPage = page(() => import('@/features/admin/audit'), 'AuditPage')
const CustomFieldsPage = page(() => import('@/features/admin/custom-fields'), 'CustomFieldsPage')
const EmployeeDetailPage = page(() => import('@/features/admin/employees'), 'EmployeeDetailPage')
const EmployeesPage = page(() => import('@/features/admin/employees'), 'EmployeesPage')
const ProvidersPage = page(() => import('@/features/admin/providers'), 'ProvidersPage')
const ReferencesPage = page(() => import('@/features/admin/references'), 'ReferencesPage')
const SettingsPage = page(() => import('@/features/admin/settings'), 'SettingsPage')
const StructurePage = page(() => import('@/features/admin/structure'), 'StructurePage')
const ProfilePage = page(() => import('@/features/auth/profile'), 'ProfilePage')
const DashboardPage = page(() => import('@/features/dashboard/dashboard'), 'DashboardPage')
const SvodPage = page(() => import('@/features/dashboard/svod'), 'SvodPage')
const NotificationsPage = page(() => import('@/features/notifications/notifications'), 'NotificationsPage')
const DraftsPage = page(() => import('@/features/tasks/drafts'), 'DraftsPage')
/** The new-task form now opens as a dialog over the task list; old /new links still work. */
function NewTaskRedirect() {
  const [params] = useSearchParams()
  const draft = params.get('draft')
  return <Navigate to={draft ? `/tasks?draft=${draft}` : '/tasks?new=1'} replace />
}

const SeriesPage = page(() => import('@/features/tasks/series'), 'SeriesPage')
const TaskCardPage = page(() => import('@/features/tasks/task-card'), 'TaskCardPage')
const TaskListPage = page(() => import('@/features/tasks/task-list'), 'TaskListPage')

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 15_000,
      refetchOnWindowFocus: false,
      // A refusal (not signed in, not allowed, not found) will not change on a retry.
      retry: (count, error) => !(error instanceof ApiError && error.status < 500) && count < 2,
    },
    mutations: {
      // The session ended while the page was open: back to sign-in.
      onError: (error) => {
        if (error instanceof ApiError && error.code === 'AUTH-NO-SESSION') queryClient.setQueryData(['me'], null)
      },
    },
  },
})

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <BrowserRouter>
        <Routes>
          <Route path="/login" element={<LoginPage />} />
          <Route element={<AppLayout />}>
            <Route index element={<DashboardPage />} />
            <Route path="/svod" element={<SvodPage />} />
            <Route path="/tasks" element={<TaskListPage />} />
            <Route path="/tasks/:id" element={<TaskCardPage />} />
            <Route path="/new" element={<NewTaskRedirect />} />
            <Route path="/drafts" element={<DraftsPage />} />
            <Route path="/series" element={<SeriesPage />} />
            <Route path="/profile" element={<ProfilePage />} />
            <Route path="/notifications" element={<NotificationsPage />} />
            <Route path="/admin" element={<AdminLayout />}>
              <Route index element={<Navigate to="/admin/references" replace />} />
              <Route path="references" element={<ReferencesPage />} />
              <Route path="custom-fields" element={<CustomFieldsPage />} />
              <Route path="structure" element={<StructurePage />} />
              <Route path="employees" element={<EmployeesPage />} />
              <Route path="employees/:id" element={<EmployeeDetailPage />} />
              <Route path="settings" element={<SettingsPage />} />
              <Route path="providers" element={<ProvidersPage />} />
              <Route path="audit" element={<AuditPage />} />
            </Route>
            <Route path="*" element={<Navigate to="/" replace />} />
          </Route>
        </Routes>
      </BrowserRouter>
    </QueryClientProvider>
  </StrictMode>,
)
