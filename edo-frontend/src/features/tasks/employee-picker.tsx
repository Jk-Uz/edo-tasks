import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { api, query } from '@/api/client'
import type { Employee } from '@/api/types'
import { inputClass } from '@/components/ui'

/** Finds an active employee by name, position, unit or organisation — every word must match
 *  (FR-004). `exclude` hides people already chosen. */
export function EmployeePicker({ onPick, exclude = [], placeholder }: { onPick: (e: Employee) => void; exclude?: number[]; placeholder?: string }) {
  const { t, i18n } = useTranslation()
  const [text, setText] = useState('')
  const found = useQuery({
    queryKey: ['employees', 'pick', text, i18n.language],
    queryFn: () => api.page<Employee>('/employees' + query({ q: text, status: 'ACTIVE', size: 8 })),
    enabled: text.trim().length >= 2,
  })
  const options = (found.data?.items ?? []).filter((e) => !exclude.includes(e.id))
  return (
    <div className="relative">
      <input className={inputClass} placeholder={placeholder ?? t('new.findEmployee')} aria-label={t('new.findEmployee')} value={text} onChange={(e) => setText(e.target.value)} />
      {text.trim().length >= 2 && (
        <ul className="absolute z-10 mt-1 max-h-60 w-full overflow-y-auto rounded-control border border-line bg-white shadow-lg">
          {found.isLoading && <li className="px-3 py-2 text-muted">{t('app.loading')}</li>}
          {!found.isLoading && options.length === 0 && <li className="px-3 py-2 text-muted">{t('app.empty')}</li>}
          {options.map((e) => (
            <li key={e.id}>
              <button
                type="button"
                className="w-full px-3 py-2 text-left hover:bg-chip"
                onClick={() => {
                  onPick(e)
                  setText('')
                }}
              >
                {e.fullName}
                <span className="block text-xs text-muted">{[e.positionName, e.unitName, e.organizationName].filter(Boolean).join(' · ')}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
