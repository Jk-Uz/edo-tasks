import { useTranslation } from 'react-i18next'

import { DateInput } from '@/components/date-input'
import { Field, formatDate, inputClass, textareaClass } from '@/components/ui'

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

/** Inputs for the installation's own task fields, one per definition. */
export function CustomFieldInputs({ defs, value, onChange }: { defs: CustomFieldDef[]; value: Record<string, unknown>; onChange: (v: Record<string, unknown>) => void }) {
  const { t, i18n } = useTranslation()
  const lang = i18n.language
  if (defs.length === 0) return null
  const set = (code: string, v: unknown) => onChange({ ...value, [code]: v })
  return (
    <div className="grid gap-3 md:grid-cols-3">
      {defs.map((f) => {
        const v = value[f.code]
        const label = pick(f.label, lang) + (f.required ? ' *' : '')
        const options = f.options.filter((o) => o.active)
        switch (f.type) {
          case 'LONG_TEXT':
            return (
              <Field key={f.code} label={label} className="md:col-span-3">
                <textarea className={textareaClass} required={f.required} value={(v as string) ?? ''} onChange={(e) => set(f.code, e.target.value)} />
              </Field>
            )
          case 'BOOLEAN':
            return (
              <label key={f.code} className="flex items-center gap-2 self-end pb-1.5">
                <input type="checkbox" checked={v === true} onChange={(e) => set(f.code, e.target.checked)} />
                {label}
              </label>
            )
          case 'SELECT':
            return (
              <Field key={f.code} label={label}>
                <select className={inputClass} required={f.required} value={(v as string) ?? ''} onChange={(e) => set(f.code, e.target.value)}>
                  <option value="">{t('new.choose')}</option>
                  {options.map((o) => (
                    <option key={o.code} value={o.code}>
                      {pick(o.label, lang)}
                    </option>
                  ))}
                </select>
              </Field>
            )
          case 'MULTI_SELECT': {
            const chosen = (v as string[] | undefined) ?? []
            return (
              <Field key={f.code} label={label}>
                <div className="flex flex-wrap gap-x-4 gap-y-1">
                  {options.map((o) => (
                    <label key={o.code} className="flex items-center gap-1.5 text-ink">
                      <input type="checkbox" checked={chosen.includes(o.code)} onChange={(e) => set(f.code, e.target.checked ? [...chosen, o.code] : chosen.filter((c) => c !== o.code))} />
                      {pick(o.label, lang)}
                    </label>
                  ))}
                </div>
              </Field>
            )
          }
          case 'DATE':
            return (
              <Field key={f.code} label={label}>
                <DateInput value={(v as string | undefined) ?? ''} onChange={(d) => set(f.code, d)} required={f.required} />
              </Field>
            )
          default:
            return (
              <Field key={f.code} label={label}>
                <input
                  type={f.type === 'NUMBER' ? 'number' : 'text'}
                  step="any"
                  className={inputClass}
                  required={f.required}
                  value={(v as string | number | undefined) ?? ''}
                  onChange={(e) => set(f.code, f.type === 'NUMBER' ? (e.target.value === '' ? '' : Number(e.target.value)) : e.target.value)}
                />
              </Field>
            )
        }
      })}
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
