<script setup lang="ts">
import { ref, onMounted, onUnmounted } from 'vue'
import { get, post } from '../../shared/api'
import type { ScanStatus } from '../../shared/types'

const emit = defineEmits<{ (e: 'notify', msg: string): void; (e: 'go-songs'): void }>()
const status = ref<ScanStatus>({
  running: false, scanned: 0, added: 0, updated: 0, unchanged: 0, errors: 0,
  current_path: '', started_at: '', finished_at: ''
})
const meta = ref<any>({})
let timer: number | null = null

async function refresh() {
  try {
    status.value = await get<ScanStatus>('/api/admin/scan/status')
    meta.value = await get('/api/meta')
  } catch (e: any) { emit('notify', e.message) }
}

async function start() {
  try {
    const res = await post<{ started: boolean; message?: string; status: ScanStatus }>('/api/admin/scan/start')
    status.value = res.status
    emit('notify', res.started ? '已开始扫描曲库' : (res.message || '扫描中'))
  } catch (e: any) { emit('notify', e.message) }
}

onMounted(() => { refresh(); timer = window.setInterval(refresh, 1200) })
onUnmounted(() => { if (timer) clearInterval(timer) })
</script>

<template>
  <div>
    <div class="page-head">
      <h1>目录扫描</h1>
      <button class="gold-btn" :disabled="status.running" @click="start">
        {{ status.running ? '扫描中...' : '开始扫描曲库' }}
      </button>
    </div>

    <div class="card">
      <div class="hint">
        曲库目录以只读方式挂载：<b style="color:var(--gold);font-family:monospace">{{ meta.media_root || '/media' }}</b><br />
        扫描时逐个计算文件 MD5 作为歌曲唯一关联键；源文件改名或移动位置后再次扫描，会自动更新路径而保留已编辑的歌曲名、歌手、语种、原唱/伴奏等扩展信息。<br />
        默认自动匹配与歌曲同名的 <b>.lrc</b> 歌词文件；纯音频文件会自动识别同前缀的「原唱 / 伴奏」文件。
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
        <div class="hint">正在处理：{{ status.current_path }}</div>
        <div class="progress" style="margin-top:8px"><div style="width:100%;animation:pulse 1.2s infinite"></div></div>
      </div>
      <div class="hint" v-else-if="status.finished_at">上次扫描完成于 {{ status.finished_at }}</div>

      <div style="margin-top:18px">
        <button class="ghost-btn" @click="emit('go-songs')">前往曲库管理 →</button>
      </div>
    </div>
  </div>
</template>
