import { useTranslation } from 'react-i18next'

import type { DeadlineGroup, ExecutorStatus, TaskStatus } from '@/api/types'
import { Pill, formatDate } from '@/components/ui'

export function StatusPill({ status, late }: { status: TaskStatus; late?: boolean }) {
  const { t } = useTranslation()
  const tone = status === 'DONE' ? 'ok' : status === 'OVERDUE' ? 'bad' : 'info'
  return (
    <Pill tone={tone}>
      {t(`status.${status}`)}
      {status === 'DONE' && late ? ` (${t('status.late')})` : ''}
    </Pill>
  )
}

export function ExecutorStatusPill({ status }: { status: ExecutorStatus | null }) {
  const { t } = useTranslation()
  if (!status) return <span className="text-muted">{t('exStatus.none')}</span>
  const tone = status === 'RELEASED' ? 'ok' : status === 'RETURNED' ? 'warn' : status === 'RESULT_SUBMITTED' ? 'info' : 'neutral'
  return <Pill tone={tone}>{t(`exStatus.${status}`)}</Pill>
}

/** The deadline with how far away it is: plain above three days, amber within three, red when passed. */
export function DueCell({ dueDate, daysLeft, group, done }: { dueDate: string | null; daysLeft: number | null; group: DeadlineGroup | null; done: boolean }) {
  const { t } = useTranslation()
  if (!dueDate) return <span className="text-muted">{t('deadline.none')}</span>
  let note = ''
  let tone = 'text-muted'
  if (!done && daysLeft !== null) {
    if (daysLeft < 0) {
      note = t('deadline.late', { count: -daysLeft })
      tone = 'text-bad'
    } else if (daysLeft === 0) {
      note = t('deadline.today')
      tone = 'text-warn'
    } else {
      note = t('deadline.left', { count: daysLeft })
      if (group === 'NEAR') tone = 'text-warn'
    }
  }
  return (
    <span className="whitespace-nowrap">
      {formatDate(dueDate)}
      {note && <span className={`ml-1 text-xs ${tone}`}>· {note}</span>}
    </span>
  )
}
