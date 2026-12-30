import axios, { type AxiosInstance } from 'axios'

const TOKEN_KEY = 'sift_token'

export function getToken(): string {
  return localStorage.getItem(TOKEN_KEY) ?? ''
}

export function setToken(token: string) {
  if (token) localStorage.setItem(TOKEN_KEY, token)
  else localStorage.removeItem(TOKEN_KEY)
}

// Event fired on 401 so the UI can re-prompt for a token.
export const unauthorizedEvent = 'sift:unauthorized'

const http: AxiosInstance = axios.create({
  baseURL: '/api/v1',
  timeout: 300_000,
})

http.interceptors.request.use((config) => {
  const token = getToken()
  if (token) config.headers.Authorization = `Bearer ${token}`
  return config
})

interface Envelope<T> {
  success: boolean
  message: string
  data: T
}

http.interceptors.response.use(
  (resp) => resp,
  (err) => {
    if (err.response?.status === 401) {
      window.dispatchEvent(new Event(unauthorizedEvent))
    }
    return Promise.reject(err)
  },
)

// request unwraps the {success,message,data} envelope; errors carry the
// server message so callers can surface it directly.
export async function request<T>(fn: () => Promise<unknown>): Promise<T> {
  try {
    const resp = (await fn()) as { data: Envelope<T> }
    return resp.data.data
  } catch (err: unknown) {
    throw apiError(err)
  }
}

export function apiError(err: unknown): Error {
  if (axios.isAxiosError(err)) {
    const msg = (err.response?.data as { message?: string })?.message
    return new Error(msg || err.message)
  }
  return err instanceof Error ? err : new Error(String(err))
}

export default http