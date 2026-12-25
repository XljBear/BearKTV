const TOKEN_KEY = 'homektv_admin_token'

export function getToken(): string {
  return localStorage.getItem(TOKEN_KEY) || ''
}

export function setToken(token: string): void {
  if (token) localStorage.setItem(TOKEN_KEY, token)
  else localStorage.removeItem(TOKEN_KEY)
}

function serializeBody(body: any): BodyInit | undefined {
  if (body === undefined || body === null) return undefined
  // FormData 必须原样传递，由浏览器自动设置 multipart/form-data 及 boundary
  if (typeof FormData !== 'undefined' && body instanceof FormData) return body
  if (typeof body === 'string') return body
  return JSON.stringify(body)
}

export async function request<T = any>(path: string, options: RequestInit = {}): Promise<T> {
  const headers: Record<string, string> = Object.assign({}, (options.headers || {}) as Record<string, string>)
  if (getToken()) headers['Authorization'] = 'Bearer ' + getToken()
  const isForm = typeof FormData !== 'undefined' && options.body instanceof FormData
  if (options.body && !isForm && !headers['Content-Type']) {
    headers['Content-Type'] = 'application/json'
  }
  const res = await fetch(path, Object.assign({}, options, { headers }))
  if (res.status === 401 && path.indexOf('/api/admin') === 0) {
    setToken('')
    throw new Error('登录已过期，请重新登录')
  }
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    const err: any = new Error(data.error || '请求失败: ' + res.status)
    if (data.retry_after !== undefined) err.retry_after = data.retry_after
    throw err
  }
  return data as T
}

export function post<T = any>(path: string, body?: any): Promise<T> {
  return request<T>(path, { method: 'POST', body: serializeBody(body) })
}

export function put<T = any>(path: string, body?: any): Promise<T> {
  return request<T>(path, { method: 'PUT', body: serializeBody(body) })
}

export function del<T = any>(path: string, body?: any): Promise<T> {
  return request<T>(path, { method: 'DELETE', body: serializeBody(body) })
}

export function get<T = any>(path: string): Promise<T> {
  return request<T>(path)
}

export function wsUrl(role: 'tv' | 'mobile'): string {
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
  return proto + '//' + location.host + '/api/ws?role=' + role
}

export function formatDuration(sec: number): string {
  if (!sec || sec < 0) return '00:00'
  const m = Math.floor(sec / 60)
  const s = Math.floor(sec % 60)
  return (m < 10 ? '0' : '') + m + ':' + (s < 10 ? '0' : '') + s
}
