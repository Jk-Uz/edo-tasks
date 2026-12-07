import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { api, query } from '@/api/client'
import type { Employee } from '@/api/types'
import { inputClass } from '@/components/ui'

/** Finds an active employee who can execute tasks (ijrochi or rais o'rinbosari) by name or
 *  bo'lim — every word must match (FR-004). `exclude` hides people already chosen. */
export function EmployeePicker({ onPick, exclude = [], placeholder }: { onPick: (e: Employee) => void; exclude?: number[]; placeholder?: string }) {
  const { t, i18n } = useTranslation()
  const [text, setText] = useState('')
  const found = useQuery({
    queryKey: ['employees', 'pick', text, i18n.language],
    queryFn: () => api.page<Employee>('/employees' + query({ q: text, status: 'ACTIVE', executors: true, size: 8 })),
    enabled: text.trim().length >= 2,
  })
  const options = (found.data?.items ?? []).filter((e) => !exclude.includes(e.id))
  return (
    <div className="picker">
      <input className={inputClass} placeholder={placeholder ?? t('new.findEmployee')} aria-label={t('new.findEmployee')} value={text} onChange={(e) => setText(e.target.value)} />
      {text.trim().length >= 2 && (
        <ul>
          {found.isLoading && <li className="muted px-2.5 py-2">{t('app.loading')}</li>}
          {!found.isLoading && options.length === 0 && <li className="muted px-2.5 py-2">{t('app.empty')}</li>}
          {options.map((e) => (
            <li key={e.id}>
              <button
                type="button"
                onClick={() => {
                  onPick(e)
                  setText('')
                }}
              >
                {e.fullName}
                <span className="muted small block">{[e.unitName, e.blockName !== e.unitName && e.blockName].filter(Boolean).join(' · ')}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
