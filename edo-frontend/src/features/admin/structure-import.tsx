import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { api, uploadFile } from '@/api/client'
import { Button, ErrorNote, Pill } from '@/components/ui'

type Problem = { sheet: string; row: number; column: string; message: string }
type Result = {
  applied: boolean
  counts: { types: number; typesExisting: number; positions: number; positionsExisting: number; organizations: number; units: number }
  problems: Problem[]
  preview: { organization: string; name: string; type: string; depth: number; staff: number | null }[]
}

/** One-time load of the starting structure from Excel (FR-045). Shown only while the
 *  installation has no organisation yet; afterwards the structure is edited below. */
export function StructureImportCard() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const status = useQuery({ queryKey: ['admin', 'structure-import'], queryFn: () => api.get<{ allowed: boolean }>('/structure-import') })
  const [file, setFile] = useState<File | null>(null)
  const [checked, setChecked] = useState<Result | null>(null)
  const [done, setDone] = useState<Result | null>(null)

  const check = useMutation({
    mutationFn: (f: File) => uploadFile<Result>('/structure-import?dryRun=true', f),
    onSuccess: setChecked,
  })
  const load = useMutation({
    mutationFn: (f: File) => uploadFile<Result>('/structure-import', f),
    onSuccess: (r) => {
      if (!r.applied) return setChecked(r) // the file changed between check and load
      setDone(r)
      setChecked(null)
      void qc.invalidateQueries({ queryKey: ['admin'] })
    },
  })

  if (done) {
    return (
      <div className="mb-4 rounded-card border border-line bg-white p-4">
        <p className="font-medium text-ok">✓ {t('admin.imp.done', { orgs: done.counts.organizations, units: done.counts.units })}</p>
      </div>
    )
  }
  if (!status.data?.allowed) return null

  const ok = checked && checked.problems.length === 0
  return (
    <section className="mb-4 flex flex-col gap-3 rounded-card border border-primary/30 bg-chip p-4" aria-labelledby="imp-title">
      <div>
        <h3 id="imp-title" className="font-semibold">
          {t('admin.imp.title')}
        </h3>
        <p className="text-sm text-nav">{t('admin.imp.intro')}</p>
      </div>
      <ol className="flex flex-col gap-2 text-sm">
        <li className="flex flex-wrap items-center gap-2">
          <span className="w-5 shrink-0 text-muted">1.</span>
          <a className="text-accent hover:underline" href={`/api/v1/structure-import/template.xlsx?lang=${i18n.language}`}>
            {t('admin.imp.template')}
          </a>{' '}
          <span className="text-muted">{t('admin.imp.templateNote')}</span>
        </li>
        <li className="flex flex-wrap items-center gap-2">
          <span className="w-5 shrink-0 text-muted">2.</span>
          <input
            type="file"
            accept=".xlsx,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
            aria-label={t('admin.imp.file')}
            className="text-sm"
            onChange={(e) => {
              setFile(e.target.files?.[0] ?? null)
              setChecked(null)
              check.reset()
              load.reset()
            }}
          />
          <Button disabled={!file || check.isPending} onClick={() => file && check.mutate(file)}>
            {check.isPending ? t('app.loading') : t('admin.imp.check')}
          </Button>
        </li>
        <li className="flex flex-wrap items-center gap-2">
          <span className="w-5 shrink-0 text-muted">3.</span>
          <Button variant="primary" disabled={!ok || load.isPending} onClick={() => file && window.confirm(t('admin.imp.confirm')) && load.mutate(file)}>
            {t('admin.imp.load')}
          </Button>
          <span className="text-muted">{t('admin.imp.loadNote')}</span>
        </li>
      </ol>
      <ErrorNote error={check.error ?? load.error} />

      {checked && (
        <div className="flex flex-col gap-3 rounded-control bg-white p-3">
          <p className="flex flex-wrap gap-2 text-sm">
            <Pill tone="info">{t('admin.imp.c.orgs', { count: checked.counts.organizations })}</Pill>
            <Pill tone="info">{t('admin.imp.c.units', { count: checked.counts.units })}</Pill>
            <Pill tone="neutral">{t('admin.imp.c.types', { count: checked.counts.types, existing: checked.counts.typesExisting })}</Pill>
            <Pill tone="neutral">{t('admin.imp.c.positions', { count: checked.counts.positions, existing: checked.counts.positionsExisting })}</Pill>
          </p>
          {checked.problems.length > 0 ? (
            <>
              <p className="font-medium text-bad">{t('admin.imp.problems', { count: checked.problems.length })}</p>
              <div className="max-h-80 overflow-auto">
                <table className="grid-table">
                  <thead>
                    <tr>
                      <th>{t('admin.imp.sheet')}</th>
                      <th>{t('admin.imp.row')}</th>
                      <th>{t('admin.imp.column')}</th>
                      <th>{t('admin.imp.message')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {checked.problems.map((p, i) => (
                      <tr key={i}>
                        <td>{p.sheet}</td>
                        <td className="text-right tabular-nums">{p.row || '—'}</td>
                        <td>{p.column}</td>
                        <td>{p.message}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </>
          ) : (
            <p className="font-medium text-ok">✓ {t('admin.imp.noProblems')}</p>
          )}
          {checked.preview.length > 0 && (
            <details open={checked.problems.length === 0}>
              <summary className="cursor-pointer text-sm text-accent">{t('admin.imp.preview')}</summary>
              <ul className="mt-2 max-h-96 overflow-auto text-sm">
                {checked.preview.map((u, i) => (
                  <li key={i} style={{ paddingLeft: `${u.depth * 1.25}rem` }} className="py-0.5">
                    {(i === 0 || checked.preview[i - 1]!.organization !== u.organization) && <span className="mt-2 block font-semibold">{u.organization}</span>}
                    {u.name} <span className="text-xs text-muted">· {u.type}{u.staff != null ? ` · ${u.staff}` : ''}</span>
                  </li>
                ))}
              </ul>
            </details>
          )}
        </div>
      )}
    </section>
  )
}
