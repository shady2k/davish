import { svelte } from '@sveltejs/vite-plugin-svelte'
import { fileURLToPath } from 'node:url'
import { defineConfig } from 'vite'

const source = (path: string) => fileURLToPath(new URL(path, import.meta.url))

export default defineConfig({
  plugins: [svelte()],
  base: './',
  publicDir: false,
  define: { __APP_VERSION__: JSON.stringify('panel') },
  resolve: {
    alias: [
      { find: /^.*\/wailsjs\/runtime\/runtime$/, replacement: source('./src/panel/runtime.ts') },
      {
        find: /^.*\/lib\/stores\/snippets\.svelte$/,
        replacement: source('./src/panel/snippets.svelte.ts'),
      },
      { find: /^.*\/lib\/widgets\/actions$/, replacement: source('./src/panel/widgets.ts') },
      { find: /^.*\/lib\/api\/files$/, replacement: source('./src/panel/files.ts') },
      { find: /^.*\/lib\/api\/transfer$/, replacement: source('./src/panel/transfer.ts') },
      {
        find: /^.*\/api\/errors$/,
        replacement: source('./src/panel/errors.ts'),
      },
      { find: /^.*\/wm\/intents\.svelte$/, replacement: source('./src/panel/intents.ts') },
      { find: /^.*\/wm\/TitleBar\.svelte$/, replacement: source('./src/panel/TitleBar.svelte') },
      { find: /^.*\/viewer\/requests\.svelte$/, replacement: source('./src/panel/viewer.ts') },
      { find: /^\.\/MachineInfo\.svelte$/, replacement: source('./src/panel/MachineInfo.svelte') },
      {
        find: /^\.\/GpuProcesses\.svelte$/,
        replacement: source('./src/panel/GpuProcesses.svelte'),
      },
      { find: /^\.\/GpuView\.svelte$/, replacement: source('./src/panel/GpuView.svelte') },
      {
        find: /^\.\/ProcessesView\.svelte$/,
        replacement: source('./src/panel/ProcessesView.svelte'),
      },
    ],
  },
  build: {
    outDir: 'dist/panel',
    assetsInlineLimit: 0,
    emptyOutDir: true,
    rollupOptions: { input: source('./panel.html') },
  },
})
