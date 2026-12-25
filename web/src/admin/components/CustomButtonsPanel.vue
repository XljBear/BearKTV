<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { get, post, put, del } from '../../shared/api'

interface CustomButton {
  id: number
  name: string
  url: string
  method: string
  body_template: string
  cooldown: number
  sort_order: number
  enabled: boolean
  created_at: string
  updated_at: string
}

const VARS: { key: string; label: string }[] = [
  { key: 'operator_name', label: '点按钮昵称' },
  { key: 'operator_avatar', label: '点按钮形象' },
  { key: 'song_title', label: '当前歌曲名' },
  { key: 'song_artist', label: '当前歌手' },
  { key: 'song_artists', label: '歌手列表' },
  { key: 'song_id', label: '歌曲 ID' },
  { key: 'song_md5', label: '歌曲 MD5' },
  { key: 'song_duration', label: '歌曲时长' },
  { key: 'song_language', label: '歌曲语种' },
  { key: 'song_added_by', label: '当前歌曲点歌人' },
  { key: 'song_added_by_avatar', label: '当前歌曲点歌人形象' },
  { key: 'progress', label: '当前播放秒数' },
  { key: 'duration', label: '播放总时长' },
  { key: 'volume', label: '音量 0~1' },
  { key: 'volume_percent', label: '音量百分比' },
  { key: 'role', label: '原唱/伴奏' },
  { key: 'playing', label: '是否播放中' },
  { key: 'paused', label: '是否暂停' },
  { key: 'queue_length', label: '待唱数量' },
  { key: 'next_song_title', label: '下一首歌名' },
  { key: 'button_id', label: '按钮 ID' },
  { key: 'button_name', label: '按钮名称' },
  { key: 'timestamp', label: 'ISO 时间' },
  { key: 'date', label: '日期' },
  { key: 'time', label: '时间' },
  { key: 'song_json', label: '完整歌曲 JSON' },
  { key: 'operator_json', label: '操作人 JSON' },
  { key: 'state_json', label: '播放状态 JSON' }
]

const LB = '{' + '{'
const RB = '}' + '}'
function varToken(key: string) { return LB + key + RB }

const emit = defineEmits<{ (e: 'notify', msg: string): void }>()
const items = ref<CustomButton[]>([])
const showForm = ref(false)
const editing = ref<number | null>(null)
const saving = ref(false)
const activeField = ref<'url' | 'body'>('body')
const form = ref({ name: '', url: '', method: 'POST', body_template: '', cooldown: 0, sort_order: 0, enabled: true })

const hasTemplate = computed(() => (b: CustomButton) =>
  /\{\{[a-zA-Z0-9_]+\}\}/.test(b.url) || !!b.body_template
)

async function load() {
  try {
    items.value = await get<CustomButton[]>('/api/admin/custom-buttons') || []
  } catch (e: any) { emit('notify', e.message) }
}

function openCreate() {
  editing.value = null
  activeField.value = 'body'
  form.value = { name: '', url: '', method: 'POST', body_template: '', cooldown: 0, sort_order: items.value.length, enabled: true }
  showForm.value = true
}

function openEdit(b: CustomButton) {
  editing.value = b.id
  activeField.value = b.method === 'GET' ? 'url' : 'body'
  form.value = {
    name: b.name, url: b.url, method: b.method,
    body_template: b.body_template || '', cooldown: b.cooldown || 0,
    sort_order: b.sort_order, enabled: b.enabled
  }
  showForm.value = true
}

function insertVar(key: string) {
  const token = '{{' + key + '}}'
  if (form.value.method === 'GET' || activeField.value === 'url') {
    form.value.url += token
  } else {
    form.value.body_template += token
  }
}

async function save() {
  const name = form.value.name.trim()
  const url = form.value.url.trim()
  if (!name || !url) { emit('notify', '请填写按钮名称和 API 地址'); return }
  saving.value = true
  try {
    const body = {
      name, url, method: form.value.method,
      body_template: form.value.method === 'POST' ? form.value.body_template.trim() : '',
      cooldown: Math.max(0, Math.min(3600, Number(form.value.cooldown) || 0)),
      sort_order: Number(form.value.sort_order) || 0, enabled: form.value.enabled
    }
    if (editing.value) await put('/api/admin/custom-buttons/' + editing.value, body)
    else await post('/api/admin/custom-buttons', body)
    showForm.value = false
    emit('notify', editing.value ? '已保存现场控制' : '已创建现场控制')
    load()
  } catch (e: any) { emit('notify', e.message) } finally { saving.value = false }
}

async function toggle(b: CustomButton) {
  try { await put('/api/admin/custom-buttons/' + b.id, { enabled: !b.enabled }); load() }
  catch (e: any) { emit('notify', e.message) }
}

async function move(b: CustomButton, delta: number) {
  const idx = items.value.findIndex(x => x.id === b.id)
  const target = idx + delta
  if (target < 0 || target >= items.value.length) return
  const other = items.value[target]
  try {
    await put('/api/admin/custom-buttons/' + b.id, { sort_order: other.sort_order })
    await put('/api/admin/custom-buttons/' + other.id, { sort_order: b.sort_order })
    load()
  } catch (e: any) { emit('notify', e.message) }
}

async function testItem(b: CustomButton) {
  try {
    await post('/api/admin/custom-buttons/' + b.id + '/test')
    emit('notify', b.name)
  } catch (e: any) { emit('notify', e.message) }
}

async function remove(b: CustomButton) {
  if (!confirm('确认删除现场控制「' + b.name + '」？')) return
  try { await del('/api/admin/custom-buttons/' + b.id); emit('notify', '已删除'); load() }
  catch (e: any) { emit('notify', e.message) }
}

onMounted(load)
</script>

<template>
  <div>
    <div class="page-head">
      <h1>现场控制</h1>
      <button class="gold-btn" @click="openCreate">＋ 新建现场控制</button>
    </div>

    <div class="card" style="margin-bottom:16px">
      <div class="hint" v-pre>
        启用的按钮会显示在手机「包厢控制 → 现场控制」列表中。点击后由服务端代为请求配置的 API 地址（避免浏览器跨域）；可设置冷却秒数，0 表示不限制。<br />
        支持在 <b>API 地址</b> 与 <b>POST 请求体模板</b> 中使用 <code>{{变量名}}</code> 引用系统实时数据，例如
        <code>http://192.168.1.50:8080/hit?song={{song_title}}&amp;user={{operator_name}}</code>；
        POST 留空时仍会附带默认 JSON（含 <code>event</code>、<code>button_id</code>、<code>name</code>、<code>operator</code>、<code>song</code>、<code>context</code> 全量变量）。<br />
        常用变量：<code>{{song_title}}</code> 当前歌名、<code>{{song_artist}}</code> 当前歌手、<code>{{song_added_by}}</code> 点歌人、
        <code>{{operator_name}}</code> 点按钮昵称、<code>{{operator_avatar}}</code> 点按钮形象、<code>{{progress}}</code> 当前播放秒数、<code>{{timestamp}}</code> ISO 时间。
      </div>
    </div>

    <div class="card" style="padding:0;overflow:auto">
      <table class="data">
        <thead>
          <tr><th>顺序</th><th>按钮名称</th><th>API 地址 / 模板</th><th>方式</th><th>冷却</th><th>状态</th><th>操作</th></tr>
        </thead>
        <tbody>
          <tr v-for="(b, i) in items" :key="b.id" :style="{ opacity: b.enabled ? 1 : 0.55 }">
            <td style="white-space:nowrap">
              <button class="ghost-btn" style="padding:3px 8px" :disabled="i === 0" @click="move(b, -1)">↑</button>
              <button class="ghost-btn" style="padding:3px 8px" :disabled="i === items.length - 1" @click="move(b, 1)">↓</button>
              <span style="margin-left:6px;color:var(--gold);font-weight:700">{{ b.sort_order }}</span>
            </td>
            <td style="font-weight:700;color:#ffe0a0;white-space:nowrap">{{ b.name }}</td>
            <td style="max-width:420px;word-break:break-all;font-size:12px">
              <div>{{ b.url }}</div>
              <div v-if="b.body_template" style="color:var(--muted);margin-top:4px">Body: {{ b.body_template }}</div>
              <span v-if="hasTemplate(b)" class="tag" style="margin-top:5px">含变量</span>
            </td>
            <td><span class="tag" :class="{ gold: b.method === 'POST' }">{{ b.method }}</span></td>
            <td style="white-space:nowrap">{{ b.cooldown ? b.cooldown + ' 秒' : '无' }}</td>
            <td>
              <button class="check-chip" :class="{ on: b.enabled }" @click="toggle(b)">
                {{ b.enabled ? '● 已启用' : '○ 已禁用' }}
              </button>
            </td>
            <td>
              <div class="row-actions">
                <button style="color:var(--gold)" @click="testItem(b)">测试</button>
                <button @click="openEdit(b)">编辑</button>
                <button class="del" @click="remove(b)">删除</button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
      <div class="empty" v-if="!items.length">暂无现场控制，点击右上角新建</div>
    </div>

    <div class="modal-mask" v-if="showForm" @click.self="showForm = false">
      <div class="modal" style="max-width:640px">
        <div class="modal-head">
          <h2>{{ editing ? '编辑现场控制' : '新建现场控制' }}</h2>
          <button class="ghost-btn" @click="showForm = false">✕</button>
        </div>
        <div class="modal-body">
          <label class="field">
            <label>按钮名称</label>
            <input v-model="form.name" maxlength="12" placeholder="例如：开香槟 / 灯光秀 / 生日快乐" />
          </label>
          <label class="field">
            <label v-pre>API 地址（支持 {{变量}}）</label>
            <input v-model="form.url" @focus="activeField = 'url'"
              :placeholder="'例如：http://192.168.1.50:8080/api/trigger?user=' + varToken('operator_name')" />
          </label>
          <div class="form-grid" style="grid-template-columns:1fr 1fr 1fr">
            <label class="field">
              <label>请求方式</label>
              <select v-model="form.method">
                <option value="POST">POST（JSON）</option>
                <option value="GET">GET（Query）</option>
              </select>
            </label>
            <label class="field-inline">排序<input type="number" v-model.number="form.sort_order" /></label>
            <label class="field-inline">冷却时间（秒，0为不限）<input type="number" min="0" max="3600" v-model.number="form.cooldown" /></label>
          </div>
          <label class="field" v-if="form.method === 'POST'">
            <label v-pre>POST 请求体模板（可选，JSON，支持 {{变量}}；留空使用默认负载）</label>
            <textarea v-model="form.body_template" @focus="activeField = 'body'" rows="5"
              style="font-family:monospace;font-size:12px"
              :placeholder='`{"song":"${varToken("song_title")}","user":"${varToken("operator_name")}","progress":${varToken("progress")}}`'></textarea>
          </label>
          <div v-else class="hint" style="padding:6px 0" v-pre>
            GET 方式下可在上方 API 地址中直接写 <code>?song={{song_title}}&amp;user={{operator_name}}</code>，系统也会默认附带常用变量参数。
          </div>
          <div class="var-box">
            <div class="var-title">可用变量（点击插入）</div>
            <div class="var-list">
              <button v-for="v in VARS" :key="v.key" type="button" class="var-chip" @click="insertVar(v.key)"
                :title="varToken(v.key)">
                <code>{{ varToken(v.key) }}</code><span>{{ v.label }}</span>
              </button>
            </div>
          </div>
          <div>
            <button class="check-chip" :class="{ on: form.enabled }" @click="form.enabled = !form.enabled">
              {{ form.enabled ? '● 已启用' : '○ 已禁用' }}
            </button>
          </div>
        </div>
        <div class="modal-foot">
          <button class="ghost-btn" @click="showForm = false">取消</button>
          <button class="gold-btn" :disabled="saving" @click="save">{{ saving ? '保存中...' : '保存' }}</button>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.var-box { background:#0c1020; border:1px solid var(--line); border-radius:10px; padding:10px 12px; }
.var-title { font-size:12px; color:var(--gold); font-weight:700; margin-bottom:8px; }
.var-list { display:flex; flex-wrap:wrap; gap:6px; max-height:170px; overflow:auto; }
.var-chip { display:inline-flex; align-items:center; gap:6px; padding:4px 8px; border-radius:6px;
  border:1px solid var(--line); background:#141a30; cursor:pointer; font-size:11px; color:#cbd5f5; }
.var-chip:hover { border-color:var(--gold); color:#ffe0a0; }
.var-chip code { color:var(--gold); font-family:monospace; }
.var-chip span { color:#9aa6c8; }
</style>
