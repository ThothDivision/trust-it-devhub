import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
export default defineConfig({ base: './', plugins: [react()], server: { proxy: { '/api': process.env.API_PROXY_TARGET || 'http://localhost:8080' } } })
