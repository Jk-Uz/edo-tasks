import { type ComponentType, Suspense, lazy } from 'react'
import { useTranslation } from 'react-i18next'

const RELOADED = 'edo.chunk-reload'

/** A page loaded on first use. The named export becomes the lazy component; while it
 *  loads, the layout stays and a short note shows in the page's place.
 *
 *  After a new version is deployed, an open tab may ask for a chunk that no longer
 *  exists; the page is then reloaded once to pick up the new version. */
export function page<M extends Record<string, unknown>, K extends keyof M & string>(load: () => Promise<M>, name: K) {
  const Lazy = lazy(async () => {
    try {
      const m = await load()
      sessionStorage.removeItem(RELOADED)
      return { default: m[name] as ComponentType }
    } catch (e) {
      if (!sessionStorage.getItem(RELOADED)) {
        sessionStorage.setItem(RELOADED, '1')
        window.location.reload()
        return { default: () => null }
      }
      throw e
    }
  })
  return function Page() {
    return (
      <Suspense fallback={<Loading />}>
        <Lazy />
      </Suspense>
    )
  }
}

function Loading() {
  const { t } = useTranslation()
  return <p className="p-4 text-muted">{t('app.loading')}</p>
}
