<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { get, post, put, del } from '../../shared/api'
import type { BgVideo } from '../../shared/types'

const emit = defineEmits<{ (e: 'notify', msg: string): void }>()
const items = ref<BgVideo[]>([])
const file = ref<File | null>(null)
const uploadName = ref('')
const uploading = ref(false)
const preview = ref<BgVideo | null>(null)

function fmtDur(sec: number): string {
  const s = Math.max(0, Math.round(sec || 0))
  const m = Math.floor(s / 60), ss = s % 60
  return (m < 10 ? '0' : '') + m + ':' + (ss < 10 ? '0' : '') + ss
}
function fmtSize(n: number): string {
  if (!n) return '0 B'
  if (n < 1024 * 1024) return (n / 1024).toFixed(0) + ' KB'
  return (n / (1024 * 1024)).toFixed(1) + ' MB'
}

async function load() {
  try { items.value = await get<BgVideo[]>('/api/admin/bg-videos') || [] }
  catch (e: any) { emit('notify', e.message) }
}

function onFile(e: Event) {
  const input = e.target as HTMLInputElement
  file.value = input.files && input.files[0] ? input.files[0] : null
  if (file.value && !uploadName.value) {
    uploadName.value = file.value.name.replace(/\.[^.]+$/, '')
  }
}

async function upload() {
  if (!file.value) { emit('notify', '请选择视频文件'); return }
  const fd = new FormData()
  fd.append('file', file.value)
  if (uploadName.value.trim()) fd.append('name', uploadName.value.trim())
  uploading.value = true
  try {
    const b = await post<BgVideo>('/api/admin/bg-videos', fd)
    emit('notify', '已上传背景视频：' + b.name)
    file.value = null
    uploadName.value = ''
    ;(document.getElementById('bg-video-file') as HTMLInputElement | null)!.value = ''
    load()
  } catch (e: any) { emit('notify', e.message) } finally { uploading.value = false }
}

async function toggle(b: BgVideo) {
  try { await put('/api/admin/bg-videos/' + b.id, { enabled: !b.enabled }); load() }
  catch (e: any) { emit('notify', e.message) }
}

async function move(b: BgVideo, delta: number) {
  const idx = items.value.findIndex(x => x.id === b.id)
  const target = idx + delta
  if (target < 0 || target >= items.value.length) return
  const other = items.value[target]
  try {
    await put('/api/admin/bg-videos/' + b.id, { sort_order: other.sort_order })
    await put('/api/admin/bg-videos/' + other.id, { sort_order: b.sort_order })
    load()
  } catch (e: any) { emit('notify', e.message) }
}

async function rename(b: BgVideo) {
  const name = prompt('修改素材名称', b.name)
  if (!name || !name.trim()) return
  try { await put('/api/admin/bg-videos/' + b.id, { name: name.trim() }); load() }
  catch (e: any) { emit('notify', e.message) }
}

async function remove(b: BgVideo) {
  if (!confirm('确认删除背景视频「' + b.name + '」？引用它的歌曲会恢复自动分配。')) return
  try { await del('/api/admin/bg-videos/' + b.id); emit('notify', '已删除'); load() }
  catch (e: any) { emit('notify', e.message) }
}

onMounted(load)
</script>

<template>
  <div>
    <div class="page-head">
      <h1>背景视频素材库</h1>
    </div>

    <div class="card" style="margin-bottom:16px">
      <div class="hint" style="margin-bottom:12px">
        纯音频歌曲播放时，大屏会独立循环播放这里的视频作为背景（静音，只取画面；不参与服务端转码，点歌准备更快）。<br />
        在「歌曲管理 → 编辑」中可为单首纯音频歌曲指定背景，未指定时按启用素材顺序自动稳定分配；没有素材时保持深色静态底。切换背景无需重新转码，即时生效。
      </div>
      <div style="display:flex;gap:10px;align-items:center;flex-wrap:wrap">
        <input id="bg-video-file" type="file" accept="video/mp4,video/quicktime,video/webm,video/x-matroska,.mp4,.mov,.mkv,.webm,.avi,.m4v,.ts"
          @change="onFile" style="max-width:340px" />
        <input v-model="uploadName" placeholder="素材名称（可选）" style="max-width:220px" />
        <button class="gold-btn" :disabled="uploading" @click="upload">{{ uploading ? '上传中...' : '＋ 上传背景视频' }}</button>
        <span class="hint">支持 mp4/mov/mkv/webm/avi/m4v/ts，≤300MB</span>
      </div>
    </div>

    <div class="card" style="padding:0;overflow:auto">
      <table class="data">
        <thead>
          <tr><th>顺序</th><th>素材名称</th><th>分辨率 / 时长 / 大小</th><th>状态</th><th>操作</th></tr>
        </thead>
        <tbody>
          <tr v-for="(b, i) in items" :key="b.id" :style="{ opacity: b.enabled ? 1 : 0.55 }">
            <td style="white-space:nowrap">
              <button class="ghost-btn" style="padding:3px 8px" :disabled="i === 0" @click="move(b, -1)">↑</button>
              <button class="ghost-btn" style="padding:3px 8px" :disabled="i === items.length - 1" @click="move(b, 1)">↓</button>
              <span style="margin-left:6px;color:var(--gold);font-weight:700">{{ b.sort_order }}</span>
            </td>
            <td style="font-weight:700;color:#ffe0a0">{{ b.name }}</td>
            <td style="font-size:12px;color:var(--muted)">
              {{ b.width }}×{{ b.height }} · {{ fmtDur(b.duration) }} · {{ fmtSize(b.file_size) }}
            </td>
            <td>
              <button class="check-chip" :class="{ on: b.enabled }" @click="toggle(b)">
                {{ b.enabled ? '● 已启用' : '○ 已禁用' }}
              </button>
            </td>
            <td>
              <div class="row-actions">
                <button style="color:var(--gold)" @click="preview = b">预览</button>
                <button @click="rename(b)">改名</button>
                <button class="del" @click="remove(b)">删除</button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
      <div class="empty" v-if="!items.length">暂无背景素材，上传视频后纯音频歌曲会自动循环播放</div>
    </div>

    <div class="modal-mask" v-if="preview" @click.self="preview = null">
      <div class="modal" style="max-width:780px">
        <div class="modal-head">
          <h2>预览 · {{ preview.name }}</h2>
          <button class="ghost-btn" @click="preview = null">✕</button>
        </div>
        <div class="modal-body">
          <video :src="'/' + preview.file_path" controls autoplay
            style="width:100%;max-height:60vh;background:#000;border-radius:10px"></video>
        </div>
      </div>
    </div>
  </div>
</template>
