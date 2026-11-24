import './index.css'
import './i18n'

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter, Navigate, Route, Routes } from 'react-router'

import { ApiError } from '@/api/client'
import { AppLayout } from '@/app/layout'
import { AuditPage } from '@/features/admin/audit'
import { AdminLayout } from '@/features/admin/common'
import { CustomFieldsPage } from '@/features/admin/custom-fields'
import { EmployeeDetailPage, EmployeesPage } from '@/features/admin/employees'
import { ProvidersPage } from '@/features/admin/providers'
import { ReferencesPage } from '@/features/admin/references'
import { SettingsPage } from '@/features/admin/settings'
import { StructurePage } from '@/features/admin/structure'
import { LoginPage } from '@/features/auth/auth'
import { ProfilePage } from '@/features/auth/profile'
import { DashboardPage } from '@/features/dashboard/dashboard'
import { SvodPage } from '@/features/dashboard/svod'
import { NotificationsPage } from '@/features/notifications/notifications'
import { DraftsPage } from '@/features/tasks/drafts'
import { NewTaskPage } from '@/features/tasks/new-task'
import { SeriesPage } from '@/features/tasks/series'
import { TaskCardPage } from '@/features/tasks/task-card'
import { TaskListPage } from '@/features/tasks/task-list'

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
            <Route path="/new" element={<NewTaskPage />} />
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
