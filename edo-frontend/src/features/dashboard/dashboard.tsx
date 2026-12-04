import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { api } from '@/api/client'
import { Card, PageHead, QueryState } from '@/components/ui'
import { hasRole, useMe } from '@/features/auth/auth'

import { SharedFilterBar, qs, useSharedFilters } from './filters'
import { OverviewCard } from './overview'
import { Donut, StatTiles, type Summary, type TileFilter } from './tiles'

/** «Главная»: the shared filters, the cards, and the overview table — or, for those who see
 *  no structure (executors), the ring chart of their own tasks. */
export function DashboardPage() {
  const { t } = useTranslation()
  const me = useMe()
  const { shared } = useSharedFilters()
  const toList = (f: TileFilter) => `/tasks?${qs(shared, f.status ? `status=${f.status}` : '', f.deadlineGroup ? `deadlineGroup=${f.deadlineGroup}` : '')}`
  const overview = hasRole(me.data, 'GIVER', 'HEAD') // structure and executor breakdowns (FR-038, FR-039)

  const summary = useQuery({
    queryKey: ['dashboard', 'summary', shared],
    queryFn: () => api.get<Summary>(`/dashboard/summary?${shared}`),
    placeholderData: keepPreviousData,
  })

  return (
    <div className="stack">
      <PageHead title={t('dash.title')} sub={t('dash.subtitle')} img="home" />
      <SharedFilterBar structure={false} />
      {summary.data ? <StatTiles summary={summary.data} href={toList} /> : <QueryState loading={summary.isLoading} error={summary.error} onRetry={() => void summary.refetch()} />}
      {overview ? (
        <OverviewCard />
      ) : (
        summary.data && (
          <div className="grid g3">
            <Card className="dn-card">
              <Donut summary={summary.data} href={toList} />
            </Card>
          </div>
        )
      )}
    </div>
  )
}
