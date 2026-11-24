// Pieces shared by the administration screens.
import clsx from 'clsx'
import { type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { NavLink, Navigate, Outlet } from 'react-router'

import { Field, Pill, inputClass } from '@/components/ui'
import { hasRole, useMe } from '@/features/auth/auth'
import { LANGUAGES } from '@/i18n'

/** A name kept in the three interface languages; Uzbek Latin is required. */
export type Names = Record<string, string>

export function NameFields({ value, onChange, label }: { value: Names; onChange: (v: Names) => void; label: string }) {
  return (
    <div className="grid gap-2 md:grid-cols-3">
      {LANGUAGES.map((l) => (
        <Field key={l.code} label={`${label} — ${l.label}${l.code === 'uz' ? ' *' : ''}`}>
          <input className={inputClass} value={value[l.code] ?? ''} required={l.code === 'uz'} onChange={(e) => onChange({ ...value, [l.code]: e.target.value })} />
        </Field>
      ))}
    </div>
  )
}

/** Drops empty translations, so the backend falls back to Uzbek for them. */
export function cleanNames(n: Names): Names {
  return Object.fromEntries(Object.entries(n).filter(([, v]) => v.trim() !== ''))
}

export function ActivePill({ active }: { active: boolean }) {
  const { t } = useTranslation()
  return <Pill tone={active ? 'ok' : 'neutral'}>{t(active ? 'admin.active' : 'admin.inactive')}</Pill>
}

export function Check({ label, checked, onChange }: { label: ReactNode; checked: boolean; onChange: (v: boolean) => void }) {
  return (
    <label className="flex items-center gap-2">
      <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} />
      {label}
    </label>
  )
}

export function Tabs<T extends string>({ value, onChange, items }: { value: T; onChange: (v: T) => void; items: { key: T; label: string }[] }) {
  return (
    <div className="mb-3 flex flex-wrap gap-1" role="tablist">
      {items.map((i) => (
        <button
          key={i.key}
          type="button"
          role="tab"
          aria-selected={value === i.key}
          className={clsx('rounded-full px-4 py-1.5 text-sm font-medium', value === i.key ? 'bg-primary text-white' : 'text-nav hover:bg-chip')}
          onClick={() => onChange(i.key)}
        >
          {i.label}
        </button>
      ))}
    </div>
  )
}

const sections = ['references', 'custom-fields', 'structure', 'employees', 'settings', 'providers', 'audit'] as const

/** The administration area: its own row of sections, for administrators only. */
export function AdminLayout() {
  const { t } = useTranslation()
  const me = useMe()
  if (!hasRole(me.data, 'ADMIN')) return <Navigate to="/tasks" replace />
  return (
    <div className="flex flex-col gap-4">
      <nav className="flex flex-wrap gap-1 rounded-card bg-white p-2">
        {sections.map((s) => (
          <NavLink
            key={s}
            to={`/admin/${s}`}
            className={({ isActive }) => clsx('rounded-control px-3 py-1.5 text-sm font-medium', isActive ? 'bg-chip text-accent' : 'text-nav hover:bg-chip')}
          >
            {t(`admin.section.${s}`)}
          </NavLink>
        ))}
      </nav>
      <Outlet />
    </div>
  )
}
