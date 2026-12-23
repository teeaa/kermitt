import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';

// https://vitejs.dev/config/
export default defineConfig({
  plugins: [react(), tailwindcss()],
  // Wails proxies to the dev server over IPv4 only, but "localhost" can bind to ::1.
  server: { host: '127.0.0.1' },
});
