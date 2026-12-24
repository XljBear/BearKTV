<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { get, post, put } from '../../shared/api'

interface HookConfig {
  enabled: boolean
  urls: Record<string, string[]>
}

const emit = defineEmits<{ (e: 'notify', msg: string): void }>()
const events = [
  { key: 'song_enqueue', label: '歌曲点播事件', desc: '用户点歌时触发，包含歌曲信息、点歌人昵称/形象与队列长度' },
  { key: 'song_play', label: '歌曲播放事件', desc: '歌曲播放期间每秒触发一次，包含歌曲信息、当前播放秒数 progress、时长、音量与原唱/伴奏' },
  { key: 'control', label: '包厢控制事件', desc: '播放/暂停/切歌/音量/静音/原唱伴奏/重唱时触发，包含操作人、动作与当前播放状态' }
]
const cfg = ref<HookConfig>({ enabled: false, urls: { song_enqueue: [], song_play: [], control: [] } })
const saving = ref(false)

async function load() {
  try {
    const res = await get<HookConfig>('/api/admin/webhooks')
    cfg.value = {
      enabled: !!res.enabled,
      urls: {
        song_enqueue: res.urls?.song_enqueue || [],
        song_play: res.urls?.song_play || [],
        control: res.urls?.control || []
      }
    }
  } catch (e: any) { emit('notify', e.message) }
}

function addUrl(key: string) {
  if (!cfg.value.urls[key]) cfg.value.urls[key] = []
  cfg.value.urls[key].push('')
}

function removeUrl(key: string, idx: number) {
  cfg.value.urls[key].splice(idx, 1)
}

async function save() {
  saving.value = true
  try {
    const payload: HookConfig = { enabled: cfg.value.enabled, urls: {} }
    for (const ev of events) {
      payload.urls[ev.key] = (cfg.value.urls[ev.key] || []).map(u => u.trim()).filter(Boolean)
    }
    cfg.value = await put<HookConfig>('/api/admin/webhooks', payload)
    emit('notify', '回调配置已保存并即时生效')
  } catch (e: any) { emit('notify', e.message) } finally { saving.value = false }
}

async function testEvent(key: string) {
  try {
    const res = await post<{ sent: number }>('/api/admin/webhooks/test', { event: key })
    emit('notify', '已发送测试回调（' + res.sent + ' 个地址）')
  } catch (e: any) { emit('notify', e.message) }
}

onMounted(load)
</script>

<template>
  <div>
    <div class="page-head">
      <h1>API 回调</h1>
      <button class="gold-btn" :disabled="saving" @click="save">{{ saving ? '保存中...' : '保存配置' }}</button>
    </div>

    <div class="card" style="margin-bottom:16px">
      <div style="display:flex;align-items:center;gap:14px;flex-wrap:wrap">
        <button class="check-chip" :class="{ on: cfg.enabled }" @click="cfg.enabled = !cfg.enabled">
          {{ cfg.enabled ? '● 回调已启用' : '○ 回调已关闭' }}
        </button>
        <span class="hint">开启后，服务端会以 POST application/json 向各事件配置的 URL 异步推送，单次请求超时 3 秒；回调失败不会影响点歌与播放。</span>
      </div>
      <div class="hint" style="margin-top:10px">
        统一请求体：<code>{"event":"事件名","timestamp":"UTC时间","data":{...}}</code>，请求头附带 <code>X-HomeKTV-Event</code>。每种事件最多可配置 10 个地址。
      </div>
    </div>

    <div class="card" v-for="ev in events" :key="ev.key" style="margin-bottom:16px">
      <div style="display:flex;justify-content:space-between;align-items:center;gap:12px;margin-bottom:6px">
        <div>
          <h3 style="margin:0;font-size:16px">{{ ev.label }} <span style="color:var(--gold);font-size:12px;font-weight:500">{{ ev.key }}</span></h3>
          <div class="hint" style="margin-top:4px">{{ ev.desc }}</div>
        </div>
        <div style="display:flex;gap:8px;flex-shrink:0">
          <button class="ghost-btn" style="color:var(--gold)" @click="testEvent(ev.key)">⚡ 发送测试</button>
          <button class="ghost-btn" @click="addUrl(ev.key)">＋ 添加地址</button>
        </div>
      </div>
      <div style="display:flex;flex-direction:column;gap:8px;margin-top:12px">
        <div v-for="(u, i) in (cfg.urls[ev.key] || [])" :key="i" style="display:flex;gap:8px">
          <input v-model="cfg.urls[ev.key][i]" :placeholder="'http://192.168.1.100:9000/' + ev.key"
            style="flex:1;background:#0e1223;border:1px solid var(--line);border-radius:8px;color:var(--text);padding:8px 12px;font-size:13px" />
          <button class="ghost-btn" style="color:var(--danger)" @click="removeUrl(ev.key, i)">删除</button>
        </div>
        <div class="hint" v-if="!(cfg.urls[ev.key] || []).length">未配置回调地址</div>
      </div>
    </div>
  </div>
</template>
