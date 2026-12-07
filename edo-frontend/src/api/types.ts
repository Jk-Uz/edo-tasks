// Shapes the backend returns. Kept by hand for now; they can be generated from the
// backend's OpenAPI description once it publishes one.

export type Role = 'GIVER' | 'EXECUTOR' | 'HEAD' | 'ADMIN'

export type Me = {
  id: number
  fullName: string
  login: string
  locale: string
  roles: { role: Role; scopeUnitId: number | null }[]
}

export type Provider = { code: string; type: 'LOCAL' | 'OIDC' | 'SAML2' | 'CUSTOM'; name: string }

export type TaskStatus = 'IN_PROGRESS' | 'OVERDUE' | 'DONE'
export type DeadlineGroup = 'NEAR' | 'TODAY' | 'OVERDUE'
export type ExecutorStatus = 'IN_PROGRESS' | 'RESULT_SUBMITTED' | 'RETURNED' | 'RELEASED' | 'REMOVED'
export type ExecutorRole = 'MAIN' | 'CO' | 'EQUAL'

export type TaskItem = {
  id: number
  number: string
  docType: string
  taskType: string
  form: string
  summary: string
  giver: string
  executors: string
  dueDate: string | null
  status: TaskStatus
  daysLeft: number | null
  deadlineGroup: DeadlineGroup | null
  completedLate: boolean
  needsReassign: boolean
  recurrence: string
  myRole: ExecutorRole | null
  /** Results waiting for the giver to release or return (only for those who manage the task). */
  awaitingReview: number
  /** Values of the custom fields shown as list columns, by field code. */
  custom: Record<string, unknown>
}

export type Ref = { id: number; code: string; label: string }

export type TaskExecutor = {
  id: number
  employeeId: number
  fullName: string
  unitName: string | null
  role: ExecutorRole
  status: ExecutorStatus | null
  removed: boolean
  stopRequested: boolean
  actions: string[]
}

export type TaskCard = {
  id: number
  number: string
  docType: Ref
  taskType: Ref
  form: Ref
  text: string
  basisDocNo: string | null
  basisDocDate: string | null
  custom: Record<string, unknown>
  giver: { id: number; name: string }
  distribution: 'MAIN_WITH_CO' | 'EQUAL'
  recurrence: string
  dueDate: string | null
  status: TaskStatus
  daysLeft: number | null
  deadlineGroup: DeadlineGroup | null
  completedLate: boolean
  needsReassign: boolean
  closedByMain: boolean
  seriesId: number | null
  sentAt: string
  executors: TaskExecutor[]
  my: { executorId: number; role: ExecutorRole; status: ExecutorStatus | null } | null
  canManage: boolean
  actions: string[]
  files: FileRef[]
}

export type Entry = {
  id: number
  kind: 'RESULT' | 'ADDITION' | 'CO_COMMENT' | 'RETURN' | 'SERIES_DECISION'
  executor: string | null
  /** The task_executor the entry belongs to, when it belongs to one. */
  executorId: number | null
  author: { id: number; name: string }
  text: string
  stopSeries: boolean
  createdAt: string
  withdrawn: boolean
  files: FileRef[]
}

export type HistoryLine = {
  at: string
  action: string
  actor: string | null
  executor: string | null
  comment: string | null
}

export type Notification = {
  id: number
  type: string
  taskId: number | null
  text: string
  createdAt: string
  read: boolean
}

export type RefItem = { id: number; code: string; label: string }
export type TaskForm = { docTypes: RefItem[]; taskTypes: RefItem[]; taskForms: RefItem[]; maxExecutors?: number }
/** A person as the pickers and unit member lists return them; blockName is the top-level unit
 *  (equal to unitName for a person placed in a block). */
export type Employee = { id: number; fullName: string; unitId?: number | null; unitName: string | null; blockName?: string | null }

/** The one role a person holds, as the employee screens show and set it (spec §3). */
export const USER_ROLES = ['ADMIN', 'CONTROLLER', 'DEPUTY', 'EXECUTOR'] as const
export type UserRole = (typeof USER_ROLES)[number]

export type FileRef = {
  id: number
  name: string
  size: number
  contentType: string
  scanStatus: 'PENDING' | 'CLEAN' | 'SKIPPED' | 'INFECTED'
  uploadedBy?: number
  withdrawn?: boolean
}
