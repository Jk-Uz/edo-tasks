// One place that talks to the backend. Every answer comes in the same envelope:
//   { success, data, paging, reason, code, totalCount }
// On failure `reason` is already in the user's language and `code` is stable (MSG-01 ...).

export class ApiError extends Error {
  status: number
  code: string
  constructor(status: number, code: string, reason: string) {
    super(reason || code)
    this.status = status
    this.code = code
  }
}

let language = 'uz'
/** The interface language; sent with every request so messages and labels match it. */
export function setApiLanguage(lang: string) {
  language = lang
}

type Envelope<T> = {
  success: boolean
  data?: T
  reason?: string
  code?: string
  paging?: { page: number; size: number; total: number }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<Envelope<T>> {
  const res = await fetch('/api/v1' + path, {
    method,
    credentials: 'same-origin',
    headers: { 'Accept-Language': language, ...(body === undefined ? {} : { 'Content-Type': 'application/json' }) },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  let env: Envelope<T>
  try {
    env = (await res.json()) as Envelope<T>
  } catch {
    throw new ApiError(res.status, 'ERR-INTERNAL', '')
  }
  if (!res.ok || !env.success) throw new ApiError(res.status, env.code ?? 'ERR-INTERNAL', env.reason ?? '')
  return env
}

export const api = {
  get: async <T>(path: string) => (await request<T>('GET', path)).data as T,
  post: async <T>(path: string, body?: unknown) => (await request<T>('POST', path, body ?? {})).data as T,
  patch: async <T>(path: string, body: unknown) => (await request<T>('PATCH', path, body)).data as T,
  put: async <T>(path: string, body: unknown) => (await request<T>('PUT', path, body)).data as T,
  del: async <T>(path: string) => (await request<T>('DELETE', path)).data as T,
  /** A paged list: the rows and how many there are in all. */
  page: async <T>(path: string) => {
    const env = await request<T[]>('GET', path)
    return { items: env.data ?? [], total: env.paging?.total ?? 0 }
  },
}

/** Builds a query string, leaving out empty values. */
export function query(params: Record<string, string | number | boolean | undefined | null>) {
  const q = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== '' && v !== false) q.set(k, String(v))
  }
  const s = q.toString()
  return s ? '?' + s : ''
}

/** Uploads one file as multipart/form-data; answers with the stored file's description. */
export async function uploadFile<T = import('./types').FileRef>(path: string, file: File): Promise<T> {
  const body = new FormData()
  body.append('file', file)
  const res = await fetch('/api/v1' + path, { method: 'POST', credentials: 'same-origin', headers: { 'Accept-Language': language }, body })
  let env: { success: boolean; data?: T; reason?: string; code?: string }
  try {
    env = await res.json()
  } catch {
    throw new ApiError(res.status, 'ERR-INTERNAL', '')
  }
  if (!res.ok || !env.success) throw new ApiError(res.status, env.code ?? 'ERR-INTERNAL', env.reason ?? '')
  return env.data as T
}
