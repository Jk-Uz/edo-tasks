import clsx from 'clsx'
import { useTranslation } from 'react-i18next'

import { DateInput } from '@/components/date-input'
import { formatDate } from '@/components/ui'

export type CustomFieldDef = {
  code: string
  label: Record<string, string>
  type: 'TEXT' | 'LONG_TEXT' | 'NUMBER' | 'DATE' | 'BOOLEAN' | 'SELECT' | 'MULTI_SELECT'
  options: { code: string; label: Record<string, string>; active: boolean }[]
  required: boolean
  showInList?: boolean
  filterable?: boolean
}

export const pick = (names: Record<string, string>, lang: string) => names[lang] || names.uz || ''

/** One of the installation's own task fields, drawn compactly as in the prototype's task
 *  block: the field's name is the placeholder (with «*» when required). `invalid` marks a
 *  required field still empty after a send attempt. */
export function CustomFieldInput({ def: f, value, onChange, invalid }: { def: CustomFieldDef; value: unknown; onChange: (v: unknown) => void; invalid?: boolean }) {
  const { i18n } = useTranslation()
  const lang = i18n.language
  const name = pick(f.label, lang)
  const label = name + (f.required ? ' *' : '')
  const options = f.options.filter((o) => o.active)
  const empty = value === undefined || value === null || value === '' || (Array.isArray(value) && value.length === 0)
  const bad = invalid && f.required && empty
  switch (f.type) {
    case 'LONG_TEXT':
      return (
        <textarea
          className={clsx('inp col-span-full', bad && 'inv')}
          aria-label={name}
          title={name}
          placeholder={label}
          required={f.required}
          value={(value as string) ?? ''}
          onChange={(e) => onChange(e.target.value)}
        />
      )
    case 'BOOLEAN':
      return (
        <label className="check">
          <input type="checkbox" checked={value === true} onChange={(e) => onChange(e.target.checked)} />
          {label}
        </label>
      )
    case 'SELECT':
      return (
        <select
          className={clsx('inp', empty && 'ph', bad && 'inv')}
          aria-label={name}
          title={name}
          required={f.required}
          value={(value as string) ?? ''}
          onChange={(e) => onChange(e.target.value)}
        >
          <option value="">{label}</option>
          {options.map((o) => (
            <option key={o.code} value={o.code}>
              {pick(o.label, lang)}
            </option>
          ))}
        </select>
      )
    case 'MULTI_SELECT': {
      const chosen = (value as string[] | undefined) ?? []
      return (
        <div className={clsx('hf col-span-full', bad && 'inv')} role="group" aria-label={name}>
          <span className="hl">{label}</span>
          <div className="row" style={{ gap: '4px 16px' }}>
            {options.map((o) => (
              <label key={o.code} className="check">
                <input type="checkbox" checked={chosen.includes(o.code)} onChange={(e) => onChange(e.target.checked ? [...chosen, o.code] : chosen.filter((c) => c !== o.code))} />
                {pick(o.label, lang)}
              </label>
            ))}
          </div>
        </div>
      )
    }
    case 'DATE':
      return (
        <DateInput
          className={clsx(bad && 'inv')}
          value={(value as string | undefined) ?? ''}
          onChange={(d) => onChange(d)}
          required={f.required}
          placeholder={label}
          aria-label={name}
        />
      )
    default:
      return (
        <input
          type={f.type === 'NUMBER' ? 'number' : 'text'}
          step="any"
          className={clsx('inp', bad && 'inv')}
          aria-label={name}
          title={name}
          placeholder={label}
          required={f.required}
          value={(value as string | number | undefined) ?? ''}
          onChange={(e) => onChange(f.type === 'NUMBER' ? (e.target.value === '' ? '' : Number(e.target.value)) : e.target.value)}
        />
      )
  }
}

/** Inputs for the installation's own task fields, two to a row (`.f2`). */
export function CustomFieldInputs({
  defs,
  value,
  onChange,
  invalid,
}: {
  defs: CustomFieldDef[]
  value: Record<string, unknown>
  onChange: (v: Record<string, unknown>) => void
  invalid?: boolean
}) {
  if (defs.length === 0) return null
  return (
    <div className="f2">
      {defs.map((f) => (
        <CustomFieldInput key={f.code} def={f} value={value[f.code]} invalid={invalid} onChange={(v) => onChange({ ...value, [f.code]: v })} />
      ))}
    </div>
  )
}

/** A stored value as text, with option codes replaced by their names. */
export function customValueText(def: CustomFieldDef | undefined, value: unknown, lang: string, yesNo: [string, string]): string {
  const name = (code: unknown) => {
    const o = def?.options.find((x) => x.code === code)
    return o ? pick(o.label, lang) : String(code)
  }
  if (value === undefined || value === null) return ''
  if (Array.isArray(value)) return value.map(name).join(', ')
  if (typeof value === 'boolean') return value ? yesNo[0] : yesNo[1]
  if (def?.type === 'DATE') return formatDate(String(value))
  if (def?.type === 'SELECT') return name(value)
  return String(value)
}
