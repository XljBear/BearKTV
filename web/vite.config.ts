import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import legacy from '@vitejs/plugin-legacy'

const entry = (name: string) => new URL('./' + name, import.meta.url).pathname

// 三端独立入口：移动端点歌(index.html)、后台曲库(admin.html)、电视播放(tv.html)
// legacy 插件为老安卓电视浏览器生成 ES5 + core-js polyfill 的 nomodule 包
export default defineConfig({
  plugins: [
    vue(),
    legacy({
      targets: ['android >= 4.4', 'chrome >= 37', 'safari >= 9'],
      renderLegacyChunks: true,
      modernPolyfills: false,
      additionalLegacyPolyfills: ['regenerator-runtime/runtime'],
    }),
  ],
  build: {
    target: 'es2015',
    outDir: 'dist',
    emptyOutDir: true,
    rollupOptions: {
      input: {
        index: entry('index.html'),
        admin: entry('admin.html'),
        tv: entry('tv.html'),
      },
    },
  },
  server: {
    host: '0.0.0.0',
    port: 5173,
    proxy: {
      '/api': { target: 'http://127.0.0.1:8080', ws: true, changeOrigin: true },
      '/prepared': { target: 'http://127.0.0.1:8080', changeOrigin: true },
      '/uploads': { target: 'http://127.0.0.1:8080', changeOrigin: true },
    },
  },
})
