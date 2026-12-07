// Run after `vite build --outDir ../site`: makes the output work on static hosts without rewrites.
// The app routes in the browser (/i/<id>, /publications, /products), so any unknown path must load the app.
// Shadw serves 404.html for unknown paths, so 404.html is a copy of index.html. Vercel uses the rewrites in vercel.json.
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
const site = path.join(path.dirname(fileURLToPath(import.meta.url)), '..', '..', 'site')
const index = path.join(site, 'index.html')
if (!fs.existsSync(index)) { console.error('site/index.html is missing: run vite build first'); process.exit(1) }
fs.copyFileSync(index, path.join(site, '404.html'))
for (const f of ['favicon.svg', 'vercel.json']) if (!fs.existsSync(path.join(site, f))) { console.error(`site/${f} is missing`); process.exit(1) }
console.log('site/ is ready: index.html, 404.html (app fallback), favicon.svg, vercel.json')
