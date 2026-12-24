<script setup lang="ts">
import { ref, onMounted, onUnmounted } from 'vue'
import { get, post, put, del } from '../../shared/api'
import type { ScanStatus, MediaRoot } from '../../shared/types'

const emit = defineEmits<{ (e: 'notify', msg: string): void; (e: 'go-songs'): void }>()
const status = ref<ScanStatus>({
  running: false, scanned: 0, added: 0, updated: 0, unchanged: 0, errors: 0,
  current_path: '', started_at: '', finished_at: ''
})
const meta = ref<any>({})
const roots = ref<MediaRoot[]>([])
const newPath = ref('')
const adding = ref(false)
let timer: number | null = null

async function refresh() {
  try {
    status.value = await get<ScanStatus>('/api/admin/scan/status')
    meta.value = await get('/api/meta')
  } catch (e: any) { emit('notify', e.message) }
}

async function loadRoots() {
  try { roots.value = await get<MediaRoot[]>('/api/admin/media-roots') || [] }
  catch (e: any) { emit('notify', e.message) }
}

async function addRoot() {
  const path = newPath.value.trim()
  if (!path) { emit('notify', '请输入目录绝对路径'); return }
  adding.value = true
  try {
    await post('/api/admin/media-roots', { path })
    newPath.value = ''
    emit('notify', '已添加扫描目录，点击「开始扫描曲库」导入歌曲')
    loadRoots()
  } catch (e: any) { emit('notify', e.message) } finally { adding.value = false }
}

async function toggleRoot(r: MediaRoot) {
  try { await put('/api/admin/media-roots/' + r.id, { enabled: !r.enabled }); loadRoots() }
  catch (e: any) { emit('notify', e.message) }
}

async function moveRoot(r: MediaRoot, delta: number) {
  const idx = roots.value.findIndex(x => x.id === r.id)
  const target = idx + delta
  if (target < 0 || target >= roots.value.length) return
  const other = roots.value[target]
  try {
    await put('/api/admin/media-roots/' + r.id, { sort_order: other.sort_order })
    await put('/api/admin/media-roots/' + other.id, { sort_order: r.sort_order })
    loadRoots()
  } catch (e: any) { emit('notify', e.message) }
}

async function removeRoot(r: MediaRoot) {
  if (!confirm('确认移除扫描目录「' + r.path + '」？已导入的歌曲元数据会保留。')) return
  try { await del('/api/admin/media-roots/' + r.id); emit('notify', '已移除目录'); loadRoots() }
  catch (e: any) { emit('notify', e.message) }
}

async function start(rootId?: number, rootPath?: string) {
  try {
    const res = await post<{ started: boolean; message?: string; status: ScanStatus }>(
      '/api/admin/scan/start', rootId ? { root_id: rootId } : {}
    )
    status.value = res.status
    emit('notify', res.started
      ? (rootPath ? '已开始仅扫描：' + rootPath : '已开始扫描全部启用目录')
      : (res.message || '扫描中'))
  } catch (e: any) { emit('notify', e.message) }
}

onMounted(() => { refresh(); loadRoots(); timer = window.setInterval(refresh, 1200) })
onUnmounted(() => { if (timer) clearInterval(timer) })
</script>

<template>
  <div>
    <div class="page-head">
      <h1>目录扫描</h1>
      <button class="gold-btn" :disabled="status.running" @click="start()">
        {{ status.running ? '扫描中...' : '开始扫描曲库' }}
      </button>
    </div>

    <div class="card" style="margin-bottom:16px">
      <h3 style="margin-top:0">扫描目录（支持多个）</h3>
      <div class="hint" style="margin-bottom:12px">
        可添加多个只读曲库目录，点击顶部「开始扫描曲库」会遍历所有启用的目录；也可以点某个目录右侧的「仅扫描此目录」只扫描这一个目录（即使该目录当前为禁用状态）。同名文件在不同目录下按各自路径区分，歌曲仍以 MD5 唯一关联。<br />
        Docker 部署时需在 <code>docker-compose.yml</code> 中把额外目录只读挂载进容器，再在此填写容器内的绝对路径。
      </div>
      <div style="display:flex;gap:10px;margin-bottom:12px;flex-wrap:wrap">
        <input v-model="newPath" placeholder="输入要添加的目录绝对路径，例如 /media2 或 /Users/xxx/MV"
          style="flex:1;min-width:280px" @keyup.enter="addRoot" />
        <button class="gold-btn" :disabled="adding" @click="addRoot">{{ adding ? '添加中...' : '＋ 添加目录' }}</button>
      </div>
      <table class="data">
        <thead><tr><th>顺序</th><th>目录路径</th><th>状态</th><th>操作</th></tr></thead>
        <tbody>
          <tr v-for="(r, i) in roots" :key="r.id" :style="{ opacity: r.enabled ? 1 : 0.55 }">
            <td style="white-space:nowrap">
              <button class="ghost-btn" style="padding:3px 8px" :disabled="i === 0" @click="moveRoot(r, -1)">↑</button>
              <button class="ghost-btn" style="padding:3px 8px" :disabled="i === roots.length - 1" @click="moveRoot(r, 1)">↓</button>
            </td>
            <td style="font-family:monospace;font-size:13px;word-break:break-all;color:#ffe0a0">{{ r.path }}</td>
            <td>
              <button class="check-chip" :class="{ on: r.enabled }" @click="toggleRoot(r)">
                {{ r.enabled ? '● 已启用' : '○ 已禁用' }}
              </button>
            </td>
            <td>
              <div class="row-actions">
                <button class="ghost-btn" style="padding:4px 10px;font-size:12px;color:var(--gold)"
                  :disabled="status.running" @click="start(r.id, r.path)">仅扫描此目录</button>
                <button class="del" :disabled="roots.length <= 1" @click="removeRoot(r)">移除</button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <div class="card">
      <div class="hint">
        默认自动匹配与歌曲同名的 <b>.lrc</b> 歌词文件；纯音频文件会自动识别同前缀的「原唱 / 伴奏」文件。<br />
        当前默认目录：<b style="color:var(--gold);font-family:monospace">{{ meta.media_root || '/media' }}</b>
      </div>

      <div class="stat-grid">
        <div class="stat"><div class="num">{{ status.scanned }}</div><div class="lbl">已扫描媒体</div></div>
        <div class="stat"><div class="num" style="color:var(--cyan)">{{ status.added }}</div><div class="lbl">新增歌曲</div></div>
        <div class="stat"><div class="num" style="color:var(--gold)">{{ status.updated }}</div><div class="lbl">路径更新</div></div>
        <div class="stat"><div class="num">{{ status.unchanged }}</div><div class="lbl">未变化</div></div>
        <div class="stat"><div class="num" style="color:var(--danger)">{{ status.errors }}</div><div class="lbl">失败</div></div>
        <div class="stat"><div class="num">{{ meta.song_count || 0 }}</div><div class="lbl">曲库总数</div></div>
      </div>

      <div v-if="status.running" style="margin-top:10px">
        <div class="hint" v-if="status.root_path">仅扫描目录：<b style="color:var(--gold)">{{ status.root_path }}</b></div>
        <div class="hint">正在处理：{{ status.current_path }}</div>
        <div class="progress" style="margin-top:8px"><div style="width:100%;animation:pulse 1.2s infinite"></div></div>
      </div>
      <div class="hint" v-else-if="status.finished_at">
        上次扫描完成于 {{ status.finished_at }}<span v-if="status.root_path"> · 仅扫描 {{ status.root_path }}</span>
      </div>

      <div style="margin-top:18px">
        <button class="ghost-btn" @click="emit('go-songs')">前往曲库管理 →</button>
      </div>
    </div>
  </div>
</template>
