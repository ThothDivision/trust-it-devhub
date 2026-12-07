import React, { useEffect, useRef, useState } from 'react'
import { ArrowRight, Box, Check, ChevronRight, Copy, Fingerprint, Layers, LogOut, Plus, Printer, RefreshCw, ShieldCheck, Truck, Users, X, Search, QrCode } from 'lucide-react'
import { api, apiURL, jsonObject, operation } from './api'
import { attributesFromRows } from './attributes'
import { walletSignIn } from './wallet'
import { PublicationWorkspace } from './PublicationWorkspace'
import { ProductImport } from './ProductImport.jsx'

const itemPath = id => `/api/v1/items/${encodeURIComponent(id)}`
const date = value => new Date(value).toLocaleString('en-US', { dateStyle: 'medium', timeStyle: 'short' })
function Notice({ children, error = false }) { return children && <div role={error ? 'alert' : 'status'} className={`notice ${error ? 'error' : ''}`}>{children}</div> }
function Field({ label, hint, children }) { return <label className="field"><span>{label}</span>{children}{hint && <small>{hint}</small>}</label> }
function Brand() { return <a href="/" className="brand"><span className="brand-icon"><Layers size={23}/></span>trust<span className="brand-light">-it</span><span className="brand-dot">®</span></a> }
function Login({ onAuthenticated }) {
  const [role, setRole] = useState('producer'), [busy, setBusy] = useState(false), [error, setError] = useState('')
  const lock = useRef(false)
  async function connect() {
    if (lock.current) return
    lock.current = true; setBusy(true); setError('')
    try { onAuthenticated(await walletSignIn(role)) }
    catch (e) { setError(e.code === 4001 ? 'Signature cancelled. You can try again.' : e.message) }
    finally { lock.current = false; setBusy(false) }
  }
  return <div className="login"><section className="login-story"><Brand/><div className="story-main"><div className="eyebrow light">PRODUCT PROVENANCE, SIMPLIFIED</div><h1>Every product.<br/> A story you<br/> <em>can trust.</em></h1><p>Connect your supply chain to verifiable product records.</p></div></section><section className="login-form"><div className="auth-card"><h2>Sign in with MetaMask</h2><p>Sign a free message to prove ownership of your wallet. Your private key stays in MetaMask.</p><div className="role-options">{['producer', 'merchant'].map(r => <button disabled={busy} key={r} className={role === r ? 'selected' : ''} onClick={() => setRole(r)}>{r === 'producer' ? 'Producer' : 'Merchant'}</button>)}</div><p className="muted">The role is chosen for a new wallet. Existing accounts keep their role.</p><Notice error>{error}</Notice><button className="primary auth-submit" disabled={busy} onClick={connect}>{busy ? 'Confirm in MetaMask…' : 'Connect MetaMask'}<ArrowRight size={17}/></button><p className="muted">Publishing a product requires a separate transaction and enough native tokens for the network fee.</p></div></section></div>
}
function WalletPublication({ id }) {
  const [allowed, setAllowed] = useState(false)
  useEffect(() => { let active = true; Promise.all([api('/api/auth/me'), api(itemPath(id))]).then(([u, data]) => { if (active) setAllowed(u.role === 'producer' && !!u.wallet_address && data.item.producer_id === u.id) }).catch(() => {}); return () => { active = false } }, [id])
  return allowed && <div><p className="muted">Save products first, then publish up to 1000 together with one network fee.</p><a className="text-button" href="/publications">Open publication workspace<ArrowRight size={15}/></a></div>
}

function Verification({ id }) {
  const [proof, setProof] = useState(null), [error, setError] = useState(''), [retry, setRetry] = useState(0)
  useEffect(() => { let disposed = false, timer; async function load() { try { const v = await api(`${itemPath(id)}/verification`); if (disposed) return; setProof(v); setError(''); if (v.result !== 'confirmed') timer = setTimeout(load, 5000) } catch (e) { if (!disposed) { setError(e.message); timer = setTimeout(load, 10000) } } } load(); return () => { disposed = true; clearTimeout(timer) } }, [id, retry])
  return <div className="chain-status"><div className="section-label"><ShieldCheck size={18}/>Blockchain verification</div><Notice error>{error}</Notice><div className={`status-pill ${proof?.result === 'confirmed' ? 'success' : ''}`}>{proof?.result === 'confirmed' ? <Check size={14}/> : <RefreshCw size={14}/>} {proof?.result === 'confirmed' ? 'Confirmed on blockchain' : 'Awaiting blockchain confirmation'}</div><p className="muted">{proof?.reason?.replaceAll('_', ' ') || 'Checking verification status…'}</p><dl><dt>Transaction</dt><dd className="mono">{proof?.transaction_hash && proof.transaction_hash !== '0x' ? proof.transaction_hash : 'Pending — producer must publish using MetaMask.'}</dd></dl><button className="text-button" onClick={() => setRetry(x => x + 1)}><RefreshCw size={14}/>Refresh status</button>{proof?.result !== 'confirmed' && <WalletPublication id={id}/>}</div>
}
function ProductCard({ id }) {
  const [data, setData] = useState(null), [error, setError] = useState(''), [retry, setRetry] = useState(0)
  useEffect(() => { let active = true; setData(null); api(itemPath(id)).then(v => { if (active) setData(v) }).catch(e => { if (active) setError(e.message) }); return () => { active = false } }, [id, retry])
  if (!data) return <section className="panel"><Notice error>{error}</Notice>{error ? <button className="secondary" onClick={() => { setError(''); setRetry(x => x + 1) }}>Try again</button> : <p>Loading product record…</p>}</section>
  const { item, history } = data
  return <><div className="page-heading"><div><div className="eyebrow">PUBLIC PRODUCT RECORD</div><h1>{item.name}</h1><p>Traceable information, from the source.</p></div><span className="status-pill"><Box size={15}/>Product passport</span></div><div className="workspace-grid"><section className="panel"><h3>Product information</h3><p>{item.description || 'No description provided.'}</p><dl>{[['Item ID', item.item_id], ['SKU', item.sku || '—'], ['Producer ID', item.producer_id], ['Registered', date(item.created_at)]].map(([k, v]) => <React.Fragment key={k}><dt>{k}</dt><dd>{v}</dd></React.Fragment>)}</dl><h4>Attributes</h4><pre>{JSON.stringify(item.attributes, null, 2)}</pre><h3 className="spaced">Product journey</h3>{!history.length && <p className="muted">No supply chain events have been recorded yet.</p>}<div className="timeline">{history.map(event => <article key={event.event_id}><span className="timeline-dot"/><h4>{event.event_type}</h4><small>{date(event.occurred_at)}</small><p className="mono">{event.actor_id || 'No actor provided'}</p><pre>{JSON.stringify(event.payload, null, 2)}</pre><small className="mono">Event: {event.event_id}</small></article>)}</div></section><section className="panel"><Verification id={id}/></section></div></>
}
function ProductResult({ product, existing = false }) {
  const [blob, setBlob] = useState(null), [url, setURL] = useState(''), [error, setError] = useState(''), [message, setMessage] = useState(''), [retry, setRetry] = useState(0)
  useEffect(() => { let active = true, objectURL; setURL(''); setBlob(null); setError(''); fetch(apiURL(`${itemPath(product.item_id)}/qr`), { credentials: 'include' }).then(async response => { if (!response.ok) throw new Error('Could not load QR code. Your product is saved.'); return response.blob() }).then(b => { if (active) { objectURL = URL.createObjectURL(b); setURL(objectURL); setBlob(b) } }).catch(e => { if (active) setError(e.message) }); return () => { active = false; if (objectURL) URL.revokeObjectURL(objectURL) } }, [product.item_id, retry])
  async function copy() { try { if (!navigator.clipboard?.write || !window.ClipboardItem) throw new Error('Image copying is unavailable in this browser. Download the QR image instead.'); await navigator.clipboard.write([new ClipboardItem({ 'image/png': blob })]); setMessage('QR image copied to clipboard.') } catch (e) { setError(e.message) } }
  return <section className="panel result-panel"><div className="section-label"><span className="check-icon"><Check size={16}/></span>{existing ? product.name : 'Product registered'}</div><p className="muted">{existing ? (product.sku || 'Product QR code') : 'Your product is saved. Add more products, then publish them together.'}</p><dl><dt>Database record</dt><dd className="mono">{product.item_id}</dd></dl><div className="qr-area">{url ? <a href={`/i/${product.item_id}`} aria-label="Open public product record"><img src={url} width="216" height="216" alt={`QR code for ${product.name}`}/></a> : <p>{error ? 'QR code unavailable' : 'Generating QR code…'}</p>}<small>Scan or click to view the product passport</small></div><Notice error>{error}</Notice><Notice>{message}</Notice><div className="button-row"><button className="secondary" disabled={!blob} onClick={() => window.print()}><Printer size={16}/>Print</button><button className="secondary" disabled={!blob} onClick={copy}><Copy size={16}/>Copy QR</button></div>{url && <a className="text-button" href={url} download={`${product.sku || product.item_id}-qr.png`}>Download QR image</a>}{!url && <button className="text-button" onClick={() => setRetry(v => v + 1)}>Retry QR generation</button>}<div className="divider"/><Verification id={product.item_id}/></section>
}
function newAttributeRow() { return { id: crypto.randomUUID(), key: '', value: '' } }
function Producer({ user }) {
  const [form, setForm] = useState({ sku: '', name: '', description: '' })
  const [attributes, setAttributes] = useState(() => [newAttributeRow()])
  const [product, setProduct] = useState(null), [error, setError] = useState(''), [busy, setBusy] = useState(false)
  const lock = useRef(false), slot = `trustit:product:${user.id}`
  const change = e => setForm({ ...form, [e.target.name]: e.target.value })
  function changeAttribute(id, field, value) {
    setAttributes(rows => rows.map(row => row.id === id ? { ...row, [field]: value } : row))
  }
  function addAttribute(index) {
    setAttributes(rows => [...rows.slice(0, index + 1), { ...newAttributeRow(), focus: true }, ...rows.slice(index + 1)])
  }
  async function submit(e) {
    e.preventDefault()
    if (lock.current) return
    lock.current = true; setError(''); setBusy(true)
    try {
      const input = { ...form, sku: form.sku.trim() || null, producer_id: user.id, attributes: attributesFromRows(attributes) }
      const op = operation(slot, input)
      const saved = await api('/api/v1/items', { method: 'POST', body: JSON.stringify(op.body), headers: { 'Idempotency-Key': op.key } })
      setProduct(saved)
      sessionStorage.removeItem(slot)
      setForm({ sku: '', name: '', description: '' })
      setAttributes([newAttributeRow()])
    } catch (e) { setError(e.message) } finally { setBusy(false); lock.current = false }
  }
  return <>
    <Heading eyebrow="PRODUCER WORKSPACE" title="Give your product a trusted origin." description="Register a product, generate its QR code, and make its story verifiable."/>
    <div className="workspace-grid">
      <section className="panel">
        <div className="panel-heading"><span className="square-icon"><Box size={20}/></span><div><h3>Register a product</h3><p>Start a new product passport</p></div><span className="step">01 / 02</span></div>
        <form onSubmit={submit}><fieldset disabled={busy}>
          <div className="form-grid">
            <Field label="SKU" hint="Your internal product reference"><input name="sku" value={form.sku} onChange={change} placeholder="e.g. ORG-COF-001" maxLength={200}/></Field>
            <Field label="Product name *"><input name="name" value={form.name} onChange={change} placeholder="e.g. Single Origin Coffee" required maxLength={500}/></Field>
          </div>
          <Field label="Description"><textarea name="description" value={form.description} onChange={change} placeholder="Tell the story of your product…" rows={3} maxLength={10000}/></Field>
          <div className="attributes-editor" role="group" aria-labelledby="attributes-heading">
            <div className="attributes-heading" id="attributes-heading">Attributes</div>
            <div className="attribute-rows">
              {attributes.map((row, index) => <div className="attribute-row" key={row.id}>
                <Field label="Parameter"><input aria-label={`Parameter ${index + 1}`} autoFocus={row.focus} type="text" value={row.key} onChange={e => changeAttribute(row.id, 'key', e.target.value)} placeholder="e.g. Color"/></Field>
                <Field label="Value"><input aria-label={`Value ${index + 1}`} type="text" value={row.value} onChange={e => changeAttribute(row.id, 'value', e.target.value)} placeholder="e.g. Blue"/></Field>
                <div className="attribute-actions">
                  <button type="button" className="attribute-add" aria-label={`Add parameter after row ${index + 1}`} title="Add parameter" onClick={() => addAttribute(index)}><Plus size={17}/></button>
                  {attributes.length > 1 && <button type="button" className="attribute-remove" aria-label={`Remove parameter ${index + 1}`} title="Remove parameter" onClick={() => setAttributes(rows => rows.filter(item => item.id !== row.id))}><X size={15}/></button>}
                </div>
              </div>)}
            </div>
          </div>
          <Notice error>{error}</Notice>
          <div className="form-footer"><span><ShieldCheck size={15}/>Recorded with integrity</span><button className="primary" type="submit">{busy ? 'Registering…' : 'Register product'}{busy ? <RefreshCw size={17}/> : <Plus size={17}/>}</button></div>
        </fieldset></form>
      </section>
      {product ? <ProductResult product={product}/> : <section className="panel empty-panel"><div className="empty-illustration"><Fingerprint size={64} strokeWidth={1}/><span><Check size={16}/></span></div><span className="eyebrow">YOUR NEXT PRODUCT PASSPORT</span><h3>A small code.<br/>A complete story.</h3><p>Register your product to receive a unique QR code and track its blockchain verification here.</p><div className="empty-steps"><span><Check size={14}/>Database record</span><span><Check size={14}/>Shareable QR code</span><span><Check size={14}/>Blockchain verification</span></div></section>}
    </div>
    <ProductImport user={user}/>
  </>
}
function Merchant({ user }) {
  const [form, setForm] = useState({ item_id: '', event_type: '', actor_id: user.id, payload: '{}' }), [error, setError] = useState(''), [busy, setBusy] = useState(false), [result, setResult] = useState(null)
  const lock = useRef(false), slot = `trustit:event:${user.id}`
  const change = e => setForm({ ...form, [e.target.name]: e.target.value })
  async function submit(e) { e.preventDefault(); if (lock.current) return; lock.current = true; setBusy(true); setError(''); try { const input = { ...form, item_id: form.item_id.trim(), payload: jsonObject(form.payload) }; const op = operation(slot, input, ({ item_id, ...body }) => ({ ...body, event_id: crypto.randomUUID(), occurred_at: new Date().toISOString() })); const data = await api(`${itemPath(input.item_id)}/history`, { method: 'POST', body: JSON.stringify(op.body), headers: { 'Idempotency-Key': op.key } }); setResult({ ...data, item_id: input.item_id, occurred_at: op.body.occurred_at }); sessionStorage.removeItem(slot); setForm({ item_id: '', event_type: '', actor_id: user.id, payload: '{}' }) } catch (e) { setError(e.message) } finally { setBusy(false); lock.current = false } }
  return <><Heading eyebrow="MERCHANT WORKSPACE" title="Keep the journey connected." description="Add a traceable supply chain event to an existing product."/><div className="workspace-grid"><section className="panel"><h3>Record a product event</h3><p className="muted">Every handoff is part of the story.</p><form onSubmit={submit}><fieldset disabled={busy}><Field label="Item ID *"><input name="item_id" value={form.item_id} onChange={change} placeholder="Product UUID" required pattern="[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-4[0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}"/></Field><div className="form-grid"><Field label="Event type *"><input name="event_type" value={form.event_type} onChange={change} required maxLength={100} placeholder="e.g. received, shipped, sold" list="event-types"/><datalist id="event-types"><option value="received"/><option value="shipped"/><option value="sold"/></datalist></Field><Field label="Actor ID *"><input name="actor_id" value={form.actor_id} onChange={change} required maxLength={200}/></Field></div><Field label="Payload" hint="Additional event information as a JSON object"><textarea className="code-input" name="payload" value={form.payload} onChange={change} rows={5} required/></Field><div className="auto-fields"><span>Event ID <small>Generated automatically</small></span><span>Occurred at <small>Recorded at submission</small></span></div><Notice error>{error}</Notice><div className="form-footer"><span>Append-only event record</span><button className="primary">{busy ? 'Saving…' : 'Save event'}<ArrowRight size={17}/></button></div></fieldset></form></section><section className="panel"><span className="square-icon"><Truck/></span><h3 className="spaced">{result ? 'Event saved' : 'A transparent chain of custody'}</h3>{result ? <><Notice>Successfully added to the product history.</Notice><dl><dt>Event ID</dt><dd className="mono">{result.event_id}</dd><dt>Occurred at</dt><dd>{date(result.occurred_at)}</dd><dt>Recorded at</dt><dd>{date(result.recorded_at)}</dd></dl><a className="text-button" href={`/i/${result.item_id}`}>View product journey<ArrowRight size={15}/></a></> : <p className="muted">Record receipts, shipments, and sales. Event IDs and timestamps are generated automatically, and every event becomes part of the public product record.</p>}</section></div></>
}
function ProductCatalog() {
  const [search, setSearch] = useState(''), [request, setRequest] = useState({ query: '', cursor: '' })
  const [result, setResult] = useState({ query: '', items: [], next_cursor: '' })
  const [selected, setSelected] = useState(null), [busy, setBusy] = useState(true), [error, setError] = useState(''), [retry, setRetry] = useState(0)
  const controller = useRef(null), list = useRef(null)
  useEffect(() => {
    const timer = setTimeout(() => setRequest({ query: search.trim(), cursor: '' }), 250)
    return () => clearTimeout(timer)
  }, [search])
  useEffect(() => {
    const abort = new AbortController()
    controller.current = abort
    setBusy(true); setError('')
    const params = new URLSearchParams({ q: request.query, limit: '50' })
    if (request.cursor) params.set('cursor', request.cursor)
    api(`/api/v1/items?${params}`, { signal: abort.signal }).then(data => {
      if (abort.signal.aborted) return
      setResult(previous => ({ query: request.query, items: request.cursor && previous.query === request.query ? [...previous.items, ...data.items] : data.items, next_cursor: data.next_cursor }))
      if (!request.cursor) list.current?.scrollTo({ top: 0 })
    }).catch(e => { if (!abort.signal.aborted) setError(e.message) }).finally(() => { if (!abort.signal.aborted) setBusy(false) })
    return () => abort.abort()
  }, [request, retry])
  const items = result.query === search.trim() ? result.items : []
  function changeSearch(e) {
    controller.current?.abort()
    setSearch(e.target.value); setSelected(null); setBusy(true); setError('')
  }
  return <>
    <Heading eyebrow="PRODUCT DIRECTORY" title="Every product, one place." description="Search registered products and open their QR codes."/>
    <div className={`catalog-grid ${selected ? 'has-selection' : ''}`}>
      <section className="panel catalog-list-panel" aria-label="Product directory">
        <div className="catalog-toolbar"><h3>All products</h3><label className="catalog-search"><Search size={17}/><input type="search" aria-label="Search by name or SKU" placeholder="Search by name or SKU…" value={search} onChange={changeSearch} maxLength={500}/></label></div>
        {error && <div className="catalog-message"><Notice error>{error}</Notice><button className="text-button" disabled={busy} onClick={() => setRetry(v => v + 1)}>Try again</button></div>}
        <div ref={list} className="catalog-scroll" aria-label="Products" aria-busy={busy} tabIndex={0}>
          {items.map(item => <button key={item.item_id} type="button" className={`catalog-item ${selected?.item_id === item.item_id ? 'selected' : ''}`} aria-pressed={selected?.item_id === item.item_id} onClick={() => setSelected(item)}><span className="square-icon"><Box size={18}/></span><span className="catalog-item-text"><strong>{item.name}</strong><small>{item.sku || 'No SKU'} · {date(item.created_at)}</small></span><QrCode size={18}/><ChevronRight size={15}/></button>)}
          {!items.length && <div className="catalog-empty" role="status">{busy ? 'Loading products…' : error ? 'Products could not be loaded.' : search.trim() ? 'No products match your search.' : 'No products have been registered yet.'}</div>}
        </div>
        <div className="catalog-list-footer"><span role="status">{busy ? 'Loading…' : `${items.length} products loaded`}</span>{result.next_cursor && items.length > 0 && <button className="secondary" disabled={busy} onClick={() => setRequest({ query: result.query, cursor: result.next_cursor })}>Load more</button>}</div>
      </section>
      <div className="catalog-detail" aria-label="Selected product QR code">
        {selected ? <ProductResult key={selected.item_id} product={selected} existing/> : <section className="panel catalog-placeholder"><span className="square-icon"><QrCode size={30}/></span><h3>Select a product</h3><p className="muted">Choose a product to view, copy, or print its QR code.</p></section>}
      </div>
    </div>
  </>
}
function Heading({ eyebrow, title, description }) { return <div className="page-heading"><div><div className="eyebrow">{eyebrow}</div><h1>{title}</h1><p>{description}</p></div></div> }
function Admin() {
  const [stats, setStats] = useState(null), [error, setError] = useState(''), [retry, setRetry] = useState(0)
  useEffect(() => { api('/api/v1/admin/stats').then(v => { setStats(v); setError('') }).catch(e => setError(e.message)) }, [retry])
  return <><Heading eyebrow="ADMINISTRATOR WORKSPACE" title="Your network at a glance." description="An overview of the producers and products on Trust-it."/><Notice error>{error}</Notice><div className="stat-grid">{[['Registered producers', stats?.producers, Users], ['Registered products', stats?.items, Box]].map(([label, value, Icon]) => <section className="panel stat" key={label}><span className="square-icon"><Icon/></span><p>{label}</p><strong>{value === undefined ? '—' : value.toLocaleString('en-US')}</strong><small>Across your network</small></section>)}</div><button className="text-button spaced" onClick={() => setRetry(x => x + 1)}><RefreshCw size={15}/>Refresh overview</button></>
}
export default function App() {
  const [user, setUser] = useState(null), [loading, setLoading] = useState(true), [error, setError] = useState('')
  const publishing = location.pathname.replace(/\/$/, '') === '/publications'
  const catalog = location.pathname.replace(/\/$/, '') === '/products'
  const match = location.pathname.match(/^\/i\/([0-9a-f-]+)\/?$/i), id = match?.[1]
  useEffect(() => { if (id) { setLoading(false); return } api('/api/auth/me').then(setUser).catch(e => { if (e.status !== 401) setError(e.message) }).finally(() => setLoading(false)) }, [id])
  async function logout() { try { await api('/api/auth/logout', { method: 'POST' }); setUser(null) } catch (e) { setError(e.message) } }
  if (loading) return <div className="loading"><Brand/><p>Opening your workspace…</p></div>
  if (!user && !id) return error ? <div className="loading"><Brand/><Notice error>{error}</Notice><button className="secondary" onClick={() => location.reload()}>Try again</button></div> : <Login onAuthenticated={setUser}/>
  return <div className={`app-shell ${catalog ? 'catalog-shell' : ''}`}><aside className="sidebar"><Brand/><span className="nav-caption">WORKSPACE</span><a className={`nav-link ${!catalog && !publishing ? 'active' : ''}`} href="/">{user?.role === 'merchant' ? <Truck size={18}/> : <Box size={18}/>} {id ? 'Product passport' : user?.role === 'admin' ? 'Overview' : user?.role === 'merchant' ? 'Product events' : 'Register product'}<ChevronRight size={15}/></a>{user?.role === 'producer' && <a className={`nav-link ${publishing ? 'active' : ''}`} href="/publications"><Layers size={18}/>Publish products<ChevronRight size={15}/></a>}{user && <a className={`nav-link ${catalog ? 'active' : ''}`} href="/products" aria-label="All products"><QrCode size={18}/>All products<ChevronRight size={15}/></a>}<div className="sidebar-bottom"><ShieldCheck size={25}/><h4>Trust, at every step.</h4><p>Verifiable origins.<br/>Transparent journeys.</p><small>TRUST-IT · PRODUCT PROVENANCE</small></div></aside><div className="main-shell"><header className="topbar"><div className="breadcrumbs">Workspace <ChevronRight size={14}/><b>{id ? 'Public record' : publishing ? 'Publish products' : catalog ? 'All products' : `${user.role[0].toUpperCase()}${user.role.slice(1)}`}</b></div>{user ? <div className="account"><span className="avatar">{user.name?.[0] || user.email[0]}</span><div><strong>{user.name || user.email}</strong><small>{user.role}</small></div><button className="icon-button" aria-label="Sign out" onClick={logout}><LogOut size={18}/></button></div> : <a className="text-button" href="/">Sign in<ArrowRight size={15}/></a>}</header>{user && <nav className="mobile-workspace-nav" aria-label="Workspace"><a href="/">{user.role === 'producer' ? 'Register product' : 'Workspace'}</a><a href="/products" aria-current={catalog ? 'page' : undefined}>All products</a>{user.role === 'producer' && <a href="/publications" aria-current={publishing ? 'page' : undefined}>Publish products</a>}</nav>}<main className={catalog ? 'catalog-main' : undefined}><Notice error>{error}</Notice>{id ? <ProductCard id={id}/> : publishing ? <PublicationWorkspace user={user}/> : catalog ? <ProductCatalog/> : user.role === 'admin' ? <Admin/> : user.role === 'producer' ? <Producer user={user}/> : <Merchant user={user}/>}</main><footer className="workspace-footer">© {new Date().getFullYear()} Trust-it<span><ShieldCheck size={14}/>Built for transparency</span></footer></div></div>
}
