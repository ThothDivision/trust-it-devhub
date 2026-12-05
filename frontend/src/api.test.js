import { test } from 'node:test'
import assert from 'node:assert/strict'
import { api, apiURL, jsonObject, operation } from './api.js'

test('JSON fields accept objects and reject invalid shapes', () => {
 assert.deepEqual(jsonObject('{"weight_g":250}'), { weight_g: 250 })
 for (const input of ['null', '[]', '42', '"text"', '{']) assert.throws(() => jsonObject(input))
})
test('an uncertain operation keeps its key and event metadata across retries', () => {
 const memory = new Map()
 globalThis.sessionStorage = { getItem: k => memory.get(k) || null, setItem: (k,v) => memory.set(k,v), removeItem: k => memory.delete(k) }
 const input = { event_type: 'received' }
 const first = operation('event', input, body => ({ ...body, event_id: crypto.randomUUID(), occurred_at: new Date().toISOString() }))
 const retry = operation('event', input, () => { throw new Error('must not regenerate metadata') })
 assert.deepEqual(retry, first)
 const changed = operation('event', { event_type: 'shipped' })
 assert.notEqual(changed.key, first.key)
 sessionStorage.removeItem('event')
 assert.notEqual(operation('event', input).key, first.key)
 assert.notEqual(operation('another-user', input).key, first.key)
})

test('a static host that answers /api with HTML is reported as an unreachable API, not a parse error', async () => {
 globalThis.fetch = async () => ({ ok: false, status: 404, json: async () => { throw new SyntaxError('Unexpected token <') } })
 await assert.rejects(() => api('/api/auth/me'), e => e.offline === true && e.status === 404 && /not reachable/.test(e.message))
 globalThis.fetch = async () => { throw new TypeError('Failed to fetch') }
 await assert.rejects(() => api('/api/auth/me'), e => e.offline === true && e.status === 0)
 globalThis.fetch = async () => ({ ok: false, status: 401, json: async () => ({ message: 'Sign in first' }) })
 await assert.rejects(() => api('/api/auth/me'), e => e.status === 401 && !e.offline && e.message === 'Sign in first')
 globalThis.fetch = async () => ({ ok: true, status: 200, json: async () => ({ role: 'producer' }) })
 assert.deepEqual(await api('/api/auth/me'), { role: 'producer' })
 assert.equal(apiURL('/api/x'), '/api/x')
})
