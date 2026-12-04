import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { api, uploadFile } from '@/api/client'
import { Button, ErrorNote, Pill } from '@/components/ui'

import { Ask } from './common'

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
  const [asking, setAsking] = useState(false)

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
      <section className="imp">
        <p className="t-ok font-medium">✓ {t('admin.imp.done', { orgs: done.counts.organizations, units: done.counts.units })}</p>
      </section>
    )
  }
  if (!status.data?.allowed) return null

  const ok = checked && checked.problems.length === 0
  return (
    <section className="imp" aria-labelledby="imp-title">
      <div>
        <h3 id="imp-title">{t('admin.imp.title')}</h3>
        <p className="sm text-nav">{t('admin.imp.intro')}</p>
      </div>
      <ol>
        <li className="row">
          <span className="muted w-5">1.</span>
          <a className="btn" href={`/api/v1/structure-import/template.xlsx?lang=${i18n.language}`}>
            {t('admin.imp.template')}
          </a>
          <span className="muted">{t('admin.imp.templateNote')}</span>
        </li>
        <li className="row">
          <span className="muted w-5">2.</span>
          <input
            type="file"
            accept=".xlsx,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
            aria-label={t('admin.imp.file')}
            className="sm"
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
        <li className="row">
          <span className="muted w-5">3.</span>
          <Button variant="primary" disabled={!ok || load.isPending} onClick={() => setAsking(true)}>
            {t('admin.imp.load')}
          </Button>
          <span className="muted">{t('admin.imp.loadNote')}</span>
        </li>
      </ol>
      <ErrorNote error={check.error ?? load.error} />

      {checked && (
        <>
          <div className="row">
            <Pill tone="info">{t('admin.imp.c.orgs', { count: checked.counts.organizations })}</Pill>
            <Pill tone="info">{t('admin.imp.c.units', { count: checked.counts.units })}</Pill>
            <Pill tone="neutral">{t('admin.imp.c.types', { count: checked.counts.types, existing: checked.counts.typesExisting })}</Pill>
            <Pill tone="neutral">{t('admin.imp.c.positions', { count: checked.counts.positions, existing: checked.counts.positionsExisting })}</Pill>
          </div>
          {checked.problems.length > 0 ? (
            <>
              <p className="t-bad font-medium">{t('admin.imp.problems', { count: checked.problems.length })}</p>
              <div className="ox max-h-80 overflow-y-auto">
                <table className="gt">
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
                        <td className="num">{p.row || '—'}</td>
                        <td>{p.column}</td>
                        <td>{p.message}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </>
          ) : (
            <p className="t-ok font-medium">✓ {t('admin.imp.noProblems')}</p>
          )}
          {checked.preview.length > 0 && (
            <details open={checked.problems.length === 0}>
              <summary className="sm cursor-pointer text-accent">{t('admin.imp.preview')}</summary>
              <ul className="sm mt-2 max-h-96 overflow-auto">
                {checked.preview.map((u, i) => (
                  <li key={i} style={{ paddingLeft: `${u.depth * 1.25}rem` }} className="py-0.5">
                    {(i === 0 || checked.preview[i - 1]!.organization !== u.organization) && <span className="mt-2 block font-semibold">{u.organization}</span>}
                    {u.name} <span className="small muted">· {u.type}{u.staff != null ? ` · ${u.staff}` : ''}</span>
                  </li>
                ))}
              </ul>
            </details>
          )}
        </>
      )}

      {asking && (
        <Ask
          title={t('admin.imp.confirmTitle')}
          text={t('admin.imp.confirmText')}
          okText={t('admin.imp.load')}
          onClose={() => setAsking(false)}
          onOk={() => file && load.mutate(file)}
        />
      )}
    </section>
  )
}
