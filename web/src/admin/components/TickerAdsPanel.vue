<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { get, post, put, del } from '../../shared/api'

interface TickerAd {
  id: number
  text: string
  sort_order: number
  enabled: boolean
  created_at: string
  updated_at: string
}
interface TickerSettings {
  min_interval: number
  max_interval: number
  duration: number
}

const emit = defineEmits<{ (e: 'notify', msg: string): void }>()
const items = ref<TickerAd[]>([])
const settings = ref<TickerSettings>({ min_interval: 45, max_interval: 120, duration: 30 })
const newText = ref('')
const tempText = ref('')
const pushing = ref(false)
const saving = ref(false)

async function load() {
  try {
    const res = await get<{ items: TickerAd[]; settings: TickerSettings }>('/api/admin/ticker-ads')
    items.value = res.items || []
    settings.value = res.settings || settings.value
  } catch (e: any) { emit('notify', e.message) }
}

async function add() {
  const text = newText.value.trim()
  if (!text) { emit('notify', '请输入广告文字'); return }
  try {
    await post('/api/admin/ticker-ads', { text })
    newText.value = ''
    emit('notify', '已添加滚动广告')
    load()
  } catch (e: any) { emit('notify', e.message) }
}

async function toggle(a: TickerAd) {
  try { await put('/api/admin/ticker-ads/' + a.id, { enabled: !a.enabled }); load() }
  catch (e: any) { emit('notify', e.message) }
}

async function move(a: TickerAd, delta: number) {
  const idx = items.value.findIndex(x => x.id === a.id)
  const target = idx + delta
  if (target < 0 || target >= items.value.length) return
  const other = items.value[target]
  try {
    await put('/api/admin/ticker-ads/' + a.id, { sort_order: other.sort_order })
    await put('/api/admin/ticker-ads/' + other.id, { sort_order: a.sort_order })
    load()
  } catch (e: any) { emit('notify', e.message) }
}

async function edit(a: TickerAd) {
  const text = prompt('修改滚动广告文字', a.text)
  if (text === null || !text.trim()) return
  try { await put('/api/admin/ticker-ads/' + a.id, { text: text.trim() }); load() }
  catch (e: any) { emit('notify', e.message) }
}

async function remove(a: TickerAd) {
  if (!confirm('确认删除这条滚动广告？')) return
  try { await del('/api/admin/ticker-ads/' + a.id); emit('notify', '已删除'); load() }
  catch (e: any) { emit('notify', e.message) }
}

async function pushTemp() {
  const text = tempText.value.trim()
  if (!text) { emit('notify', '请输入要临时推送的内容'); return }
  pushing.value = true
  try {
    await post('/api/admin/ticker-ads/push', { text })
    tempText.value = ''
    emit('notify', '已推送临时内容')
  } catch (e: any) { emit('notify', e.message) } finally { pushing.value = false }
}

async function pushItem(a: TickerAd) {
  try {
    await post('/api/admin/ticker-ads/push', { id: a.id })
    emit('notify', '已推送：' + a.text)
  } catch (e: any) { emit('notify', e.message) }
}

async function saveSettings() {
  saving.value = true
  try {
    settings.value = await put<TickerSettings>('/api/admin/ticker-ads/settings', {
      min_interval: Number(settings.value.min_interval),
      max_interval: Number(settings.value.max_interval),
      duration: Number(settings.value.duration)
    })
    emit('notify', '轮播间隔已保存')
  } catch (e: any) { emit('notify', e.message) } finally { saving.value = false }
}

onMounted(load)
</script>

<template>
  <div>
    <div class="page-head">
      <h1>滚动广告</h1>
    </div>

    <div class="card" style="margin-bottom:16px">
      <div class="hint" style="margin-bottom:12px">
        启用的文字广告会在大屏顶部以 KTV 跑马灯形式从右向左滚动；每隔一段随机时间自动按下方顺序选取下一条推送，播放 MV 与开屏广告期间同样生效。<br />
        每条广告后可点击「立即推送」单独推送；上方输入框可推送一条临时内容（不保存到列表，也不影响轮播顺序）。
      </div>
      <div style="display:flex;gap:10px;align-items:center;flex-wrap:wrap;margin-bottom:12px">
        <input v-model="tempText" placeholder="临时推送内容，例如：生日快乐 · 祝王先生今晚玩得开心" @keyup.enter="pushTemp"
          style="flex:1;min-width:240px;background:#0e1223;border:1px solid var(--line);border-radius:8px;color:var(--text);padding:9px 12px;font-size:14px" />
        <button class="gold-btn" :disabled="pushing" @click="pushTemp">{{ pushing ? '推送中...' : '⚡ 推送临时内容' }}</button>
      </div>
      <div style="display:flex;gap:10px;align-items:center;flex-wrap:wrap">
        <input v-model="newText" placeholder="添加常驻广告文字，例如：欢迎光临阿熊KTV · 祝大家欢唱愉快" @keyup.enter="add"
          style="flex:1;min-width:240px;background:#0e1223;border:1px solid var(--line);border-radius:8px;color:var(--text);padding:9px 12px;font-size:14px" />
        <button class="ghost-btn" @click="add">＋ 添加到列表</button>
      </div>
    </div>

    <div class="card" style="margin-bottom:16px">
      <div class="section-title" style="margin-top:0">轮播设置</div>
      <div style="display:flex;gap:16px;align-items:flex-end;flex-wrap:wrap">
        <label class="field-inline">最小间隔（秒）<input type="number" min="3" v-model.number="settings.min_interval" /></label>
        <label class="field-inline">最大间隔（秒）<input type="number" min="3" v-model.number="settings.max_interval" /></label>
        <label class="field-inline">滚动时长（秒）<input type="number" min="10" v-model.number="settings.duration" /></label>
        <button class="ghost-btn" :disabled="saving" @click="saveSettings">{{ saving ? '保存中...' : '保存设置' }}</button>
      </div>
    </div>

    <div class="card" style="padding:0;overflow:auto">
      <table class="data">
        <thead>
          <tr><th>顺序</th><th>滚动文字</th><th>状态</th><th>操作</th></tr>
        </thead>
        <tbody>
          <tr v-for="(a, i) in items" :key="a.id" :style="{ opacity: a.enabled ? 1 : 0.55 }">
            <td style="white-space:nowrap">
              <button class="ghost-btn" style="padding:3px 8px" :disabled="i === 0" @click="move(a, -1)">↑</button>
              <button class="ghost-btn" style="padding:3px 8px" :disabled="i === items.length - 1" @click="move(a, 1)">↓</button>
              <span style="margin-left:6px;color:var(--gold);font-weight:700">{{ a.sort_order }}</span>
            </td>
            <td style="font-weight:600">
              {{ a.text }}
              <button class="ghost-btn" style="padding:3px 8px;margin-left:8px;font-size:12px;color:var(--gold)" @click="pushItem(a)">立即推送</button>
            </td>
            <td>
              <button class="check-chip" :class="{ on: a.enabled }" @click="toggle(a)">
                {{ a.enabled ? '● 已启用' : '○ 已禁用' }}
              </button>
            </td>
            <td>
              <div class="row-actions">
                <button @click="edit(a)">编辑</button>
                <button class="del" @click="remove(a)">删除</button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
      <div class="empty" v-if="!items.length">暂无滚动广告，添加文字后即可在大屏顶部轮播</div>
    </div>
  </div>
</template>
