// The API is same-origin (/api, proxied by nginx or Vite). To point a static deployment at a separate API,
// build with VITE_API_BASE=https://api.example.com (the API must then allow that origin with credentials).
const BASE = (import.meta.env?.VITE_API_BASE || '').replace(/\/+$/, '')
export const apiURL = path => `${BASE}${path}`
const OFFLINE = 'The Trust-it API is not reachable from this deployment. Run the full stack with Docker Compose, or build the site with VITE_API_BASE set to your API address.'
export async function api(path, options = {}) {
  let response
  try {
    response = await fetch(apiURL(path), { credentials: BASE ? 'include' : 'same-origin', ...options, headers: { ...(options.body ? { 'Content-Type': 'application/json' } : {}), ...options.headers } })
  } catch (error) {
    // Only a genuine network failure (fetch rejects with a TypeError) means there is no API to talk to.
    if (!(error instanceof TypeError)) throw error
    throw Object.assign(new Error(OFFLINE), { status: 0, offline: true })
  }
  if (response.status === 204) return null
  let body
  try { body = await response.json() } catch {
    // A static host answers /api/... with an HTML page, not JSON.
    throw Object.assign(new Error(response.ok ? 'The server sent an unexpected reply. Please try again.' : OFFLINE), { status: response.status, offline: !response.ok })
  }
  if (!response.ok) throw Object.assign(new Error(body.message || 'Request failed. Please try again.'), { status: response.status })
  return body
}
export function jsonObject(text) {
  let value
  try { value = JSON.parse(text) } catch { throw new Error('Please enter valid JSON.') }
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error('JSON must be an object, for example {"color": "blue"}.')
  return value
}
// Persist an operation before sending it. Retrying an identical operation after a
// lost response (including a page reload) uses the original key and timestamp.
export function operation(slot, input, makeBody = x => x) {
  const fingerprint = JSON.stringify(input)
  let previous
  try { previous = JSON.parse(sessionStorage.getItem(slot)) } catch { /* no saved operation */ }
  if (previous?.fingerprint === fingerprint) return previous
  const next = { fingerprint, key: crypto.randomUUID(), body: makeBody(input) }
  sessionStorage.setItem(slot, JSON.stringify(next))
  return next
}
