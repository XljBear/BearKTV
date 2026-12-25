<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { get, post, put, del } from '../../shared/api'
import type { AdRoot } from '../../shared/types'

interface Ad {
  id: number
  md5: string
  title: string
  file_path: string
  file_name: string
  duration: number
  sort_order: number
  enabled: boolean
  created_at: string
  updated_at: string
}

const emit = defineEmits<{ (e: 'notify', msg: string): void }>()
const ads = ref<Ad[]>([])
const roots = ref<AdRoot[]>([])
const newPath = ref('')
const adding = ref(false)
const scanning = ref(false)
const lastScan = ref<any>(null)

function fmtDur(s: number) {
  if (!s) return '--:--'
  const m = Math.floor(s / 60), sec = Math.floor(s % 60)
  return (m < 10 ? '0' : '') + m + ':' + (sec < 10 ? '0' : '') + sec
}

async function load() {
  try {
    ads.value = await get<Ad[]>('/api/admin/ads')
  } catch (e: any) { emit('notify', e.message) }
}

async function loadRoots() {
  try { roots.value = await get<AdRoot[]>('/api/admin/ad-roots') || [] }
  catch (e: any) { emit('notify', e.message) }
}

async function addRoot() {
  const path = newPath.value.trim()
  if (!path) { emit('notify', '请输入目录绝对路径'); return }
  adding.value = true
  try {
    await post('/api/admin/ad-roots', { path })
    newPath.value = ''
    emit('notify', '已添加广告目录，点击「扫描广告目录」导入视频')
    loadRoots()
  } catch (e: any) { emit('notify', e.message) } finally { adding.value = false }
}

async function toggleRoot(r: AdRoot) {
  try { await put('/api/admin/ad-roots/' + r.id, { enabled: !r.enabled }); loadRoots() }
  catch (e: any) { emit('notify', e.message) }
}

async function moveRoot(r: AdRoot, delta: number) {
  const idx = roots.value.findIndex(x => x.id === r.id)
  const target = idx + delta
  if (target < 0 || target >= roots.value.length) return
  const other = roots.value[target]
  try {
    await put('/api/admin/ad-roots/' + r.id, { sort_order: other.sort_order })
    await put('/api/admin/ad-roots/' + other.id, { sort_order: r.sort_order })
    loadRoots()
  } catch (e: any) { emit('notify', e.message) }
}

async function removeRoot(r: AdRoot) {
  if (!confirm('确认移除广告目录「' + r.path + '」？已导入的广告记录会保留，但无法再读取该目录下的视频。')) return
  try { await del('/api/admin/ad-roots/' + r.id); emit('notify', '已移除目录'); loadRoots() }
  catch (e: any) { emit('notify', e.message) }
}

async function scan(rootId?: number, rootPath?: string) {
  scanning.value = true
  try {
    lastScan.value = await post('/api/admin/ads/scan', rootId ? { root_id: rootId } : {})
    emit('notify', (rootPath ? '已扫描：' + rootPath : '广告目录扫描完成') + '：新增 ' + lastScan.value.added + ' 条')
    load()
  } catch (e: any) { emit('notify', e.message) } finally { scanning.value = false }
}

async function toggle(a: Ad) {
  try { await put('/api/admin/ads/' + a.id, { enabled: !a.enabled }); load() }
  catch (e: any) { emit('notify', e.message) }
}

async function move(a: Ad, delta: number) {
  const idx = ads.value.findIndex(x => x.id === a.id)
  const target = idx + delta
  if (target < 0 || target >= ads.value.length) return
  const other = ads.value[target]
  const aOrder = a.sort_order, bOrder = other.sort_order
  try {
    await put('/api/admin/ads/' + a.id, { sort_order: bOrder })
    await put('/api/admin/ads/' + other.id, { sort_order: aOrder })
    load()
  } catch (e: any) { emit('notify', e.message) }
}

async function rename(a: Ad) {
  const title = prompt('修改广告名称', a.title)
  if (title === null) return
  try { await put('/api/admin/ads/' + a.id, { title: title.trim() }); load() }
  catch (e: any) { emit('notify', e.message) }
}

async function remove(a: Ad) {
  if (!confirm('确认从广告列表移除「' + a.title + '」？源文件不会被删除。')) return
  try { await del('/api/admin/ads/' + a.id); emit('notify', '已移除'); load() }
  catch (e: any) { emit('notify', e.message) }
}

onMounted(() => { load(); loadRoots() })
</script>

<template>
  <div>
    <div class="page-head">
      <h1>开屏广告</h1>
      <button class="gold-btn" :disabled="scanning" @click="scan()">{{ scanning ? '扫描中...' : '⤓ 扫描广告目录' }}</button>
    </div>

    <div class="card" style="margin-bottom:16px">
      <h3 style="margin-top:0">广告目录（支持多个）</h3>
      <div class="hint" style="margin-bottom:12px">
        自行添加存放开屏广告视频的目录后，点击「扫描广告目录」会遍历所有启用的目录；也可以点某个目录右侧的「扫描此目录」只扫描这一个目录（即使该目录当前为禁用状态）。目录按上下顺序优先，多个目录中的同一视频按 MD5 只保留一条。
      </div>
      <div style="display:flex;gap:10px;margin-bottom:12px;flex-wrap:wrap">
        <input v-model="newPath" placeholder="输入要添加的目录绝对路径，例如 /Users/xxx/广告"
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
                  :disabled="scanning" @click="scan(r.id, r.path)">扫描此目录</button>
                <button class="del" @click="removeRoot(r)">移除</button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
      <div class="empty" v-if="!roots.length">尚未添加广告目录，请先输入绝对路径添加</div>
    </div>

    <div class="card" style="margin-bottom:16px">
      <div class="hint">
        大屏刚启动或点歌队列为空时，自动按下方顺序循环播放「已启用」的广告；有歌曲点播时立即切入 MV 播放，队列清空后自动恢复广告轮播。<br />
        按 MD5 关联文件，广告文件改名或移动到已添加的目录后重新扫描仍保留排序与启停设置。
      </div>
      <div class="stat-grid" v-if="lastScan">
        <div class="stat"><div class="num">{{ lastScan.scanned }}</div><div class="lbl">扫描视频</div></div>
        <div class="stat"><div class="num" style="color:var(--cyan)">{{ lastScan.added }}</div><div class="lbl">新增</div></div>
        <div class="stat"><div class="num">{{ lastScan.updated }}</div><div class="lbl">路径更新</div></div>
        <div class="stat"><div class="num" style="color:var(--danger)">{{ lastScan.errors }}</div><div class="lbl">失败</div></div>
      </div>
    </div>

    <div class="card" style="padding:0;overflow:auto">
      <table class="data">
        <thead>
          <tr><th>顺序</th><th>广告名称</th><th>文件 / MD5</th><th>时长</th><th>状态</th><th>操作</th></tr>
        </thead>
        <tbody>
          <tr v-for="(a, i) in ads" :key="a.id" :style="{ opacity: a.enabled ? 1 : 0.55 }">
            <td style="white-space:nowrap">
              <button class="ghost-btn" style="padding:3px 8px" :disabled="i === 0" @click="move(a, -1)">↑</button>
              <button class="ghost-btn" style="padding:3px 8px" :disabled="i === ads.length - 1" @click="move(a, 1)">↓</button>
              <span style="margin-left:6px;color:var(--gold);font-weight:700">{{ a.sort_order }}</span>
            </td>
            <td style="font-weight:700">{{ a.title }}</td>
            <td><div class="hint">{{ a.file_name }}</div><div class="hint">{{ a.md5.slice(0, 10) }}</div></td>
            <td>{{ fmtDur(a.duration) }}</td>
            <td>
              <button class="check-chip" :class="{ on: a.enabled }" @click="toggle(a)">
                {{ a.enabled ? '● 已启用' : '○ 已禁用' }}
              </button>
            </td>
            <td>
              <div class="row-actions">
                <button @click="rename(a)">改名</button>
                <button class="del" @click="remove(a)">移除</button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
      <div class="empty" v-if="!ads.length">暂无广告，添加广告目录并点击「扫描广告目录」导入广告视频</div>
    </div>
  </div>
</template>
