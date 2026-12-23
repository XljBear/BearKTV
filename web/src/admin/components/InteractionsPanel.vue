<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { get, post, put, del } from '../../shared/api'

interface Interaction {
  id: number
  name: string
  danmaku: string
  audio_path: string
  sort_order: number
  enabled: boolean
  created_at: string
  updated_at: string
}

const emit = defineEmits<{ (e: 'notify', msg: string): void }>()
const items = ref<Interaction[]>([])
const showForm = ref(false)
const editing = ref<number | null>(null)
const uploading = ref(false)
const saving = ref(false)
const form = ref({ name: '', danmaku: '', audio_path: '', sort_order: 0, enabled: true })

async function load() {
  try {
    items.value = await get<Interaction[]>('/api/admin/interactions') || []
  } catch (e: any) { emit('notify', e.message) }
}

function openCreate() {
  editing.value = null
  form.value = { name: '', danmaku: '', audio_path: '', sort_order: items.value.length, enabled: true }
  showForm.value = true
}

function openEdit(a: Interaction) {
  editing.value = a.id
  form.value = { name: a.name, danmaku: a.danmaku, audio_path: a.audio_path, sort_order: a.sort_order, enabled: a.enabled }
  showForm.value = true
}

async function uploadAudio(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files && input.files[0]
  if (!file) return
  const fd = new FormData()
  fd.append('file', file)
  uploading.value = true
  try {
    const res = await post<{ url: string }>('/api/admin/interactions/upload-audio', fd)
    form.value.audio_path = res.url
    emit('notify', '音效已上传')
  } catch (err: any) { emit('notify', err.message) } finally {
    uploading.value = false
    input.value = ''
  }
}

async function save() {
  const name = form.value.name.trim()
  const danmaku = form.value.danmaku.trim()
  if (!name || !danmaku) { emit('notify', '请填写按钮名称和弹幕内容'); return }
  saving.value = true
  try {
    const body = {
      name, danmaku, audio_path: form.value.audio_path,
      sort_order: Number(form.value.sort_order) || 0, enabled: form.value.enabled
    }
    if (editing.value) await put('/api/admin/interactions/' + editing.value, body)
    else await post('/api/admin/interactions', body)
    showForm.value = false
    emit('notify', editing.value ? '已保存互动按钮' : '已创建互动按钮')
    load()
  } catch (e: any) { emit('notify', e.message) } finally { saving.value = false }
}

async function toggle(a: Interaction) {
  try { await put('/api/admin/interactions/' + a.id, { enabled: !a.enabled }); load() }
  catch (e: any) { emit('notify', e.message) }
}

async function move(a: Interaction, delta: number) {
  const idx = items.value.findIndex(x => x.id === a.id)
  const target = idx + delta
  if (target < 0 || target >= items.value.length) return
  const other = items.value[target]
  try {
    await put('/api/admin/interactions/' + a.id, { sort_order: other.sort_order })
    await put('/api/admin/interactions/' + other.id, { sort_order: a.sort_order })
    load()
  } catch (e: any) { emit('notify', e.message) }
}

async function remove(a: Interaction) {
  if (!confirm('确认删除互动按钮「' + a.name + '」？')) return
  try { await del('/api/admin/interactions/' + a.id); emit('notify', '已删除'); load() }
  catch (e: any) { emit('notify', e.message) }
}

onMounted(load)
</script>

<template>
  <div>
    <div class="page-head">
      <h1>互动管理</h1>
      <button class="gold-btn" @click="openCreate">＋ 新建互动按钮</button>
    </div>

    <div class="card" style="margin-bottom:16px">
      <div class="hint">
        创建的按钮会出现在手机「包厢控制」页。用户点击后，MV 大屏幕会播放对应音效（可选）并飘过「用户昵称 + 弹幕」。<br />
        每个按钮全局冷却 5 秒，冷却期间按钮置灰，无法连续发送；修改后手机端与大屏会实时同步。
      </div>
    </div>

    <div class="card" style="padding:0;overflow:auto">
      <table class="data">
        <thead>
          <tr><th>顺序</th><th>按钮名称</th><th>弹幕内容</th><th>音效音频</th><th>状态</th><th>操作</th></tr>
        </thead>
        <tbody>
          <tr v-for="(a, i) in items" :key="a.id" :style="{ opacity: a.enabled ? 1 : 0.55 }">
            <td style="white-space:nowrap">
              <button class="ghost-btn" style="padding:3px 8px" :disabled="i === 0" @click="move(a, -1)">↑</button>
              <button class="ghost-btn" style="padding:3px 8px" :disabled="i === items.length - 1" @click="move(a, 1)">↓</button>
              <span style="margin-left:6px;color:var(--gold);font-weight:700">{{ a.sort_order }}</span>
            </td>
            <td style="font-weight:700;color:#ffe0a0;white-space:nowrap">{{ a.name }}</td>
            <td style="max-width:280px">{{ a.danmaku }}</td>
            <td>
              <audio v-if="a.audio_path" :src="a.audio_path" controls preload="none"
                style="height:32px;max-width:220px;vertical-align:middle"></audio>
              <span v-else style="color:var(--muted);font-size:12px">无音效</span>
            </td>
            <td>
              <button class="check-chip" :class="{ on: a.enabled }" @click="toggle(a)">
                {{ a.enabled ? '● 已启用' : '○ 已禁用' }}
              </button>
            </td>
            <td>
              <div class="row-actions">
                <button @click="openEdit(a)">编辑</button>
                <button class="del" @click="remove(a)">删除</button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
      <div class="empty" v-if="!items.length">暂无互动按钮，点击右上角「新建互动按钮」开始配置</div>
    </div>

    <div class="modal-mask" v-if="showForm" @click.self="showForm = false">
      <div class="modal" style="max-width:540px">
        <div class="modal-head">
          <h2>{{ editing ? '编辑互动按钮' : '新建互动按钮' }}</h2>
          <button class="ghost-btn" @click="showForm = false">✕</button>
        </div>
        <div class="modal-body">
          <label class="field">
            <label>按钮名称</label>
            <input v-model="form.name" maxlength="12" placeholder="例如：鼓掌 / 欢呼 / 献花 / 生日快乐" />
          </label>
          <label class="field">
            <label>弹幕内容</label>
            <input v-model="form.danmaku" maxlength="60" placeholder="例如：掌声送给今晚的主角！" />
            <span class="hint">发送时大屏会自动在弹幕前加上点歌人昵称</span>
          </label>
          <div class="field">
            <label>音效音频（可选，非必填）</label>
            <div class="track-box">
              <input type="file" accept="audio/*,.mp3,.wav,.m4a,.aac,.ogg,.flac,.webm" :disabled="uploading" @change="uploadAudio" />
              <span class="tmeta" v-if="uploading">上传中...</span>
            </div>
            <div v-if="form.audio_path" class="track-box" style="margin-top:8px">
              <div class="tname" style="flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">{{ form.audio_path }}</div>
              <audio :src="form.audio_path" controls preload="none" style="height:32px;max-width:200px"></audio>
              <button class="ghost-btn" style="color:var(--danger)" @click="form.audio_path = ''">移除</button>
            </div>
            <span class="hint">支持 mp3/wav/m4a/aac/ogg/flac/webm，最大 10MB；不上传则只飘弹幕</span>
          </div>
          <div class="form-grid">
            <label class="field-inline">排序<input type="number" v-model.number="form.sort_order" /></label>
            <div class="field" style="justify-content:flex-end">
              <button class="check-chip" :class="{ on: form.enabled }" @click="form.enabled = !form.enabled">
                {{ form.enabled ? '● 已启用' : '○ 已禁用' }}
              </button>
            </div>
          </div>
        </div>
        <div class="modal-foot">
          <button class="ghost-btn" @click="showForm = false">取消</button>
          <button class="gold-btn" :disabled="saving || uploading" @click="save">{{ saving ? '保存中...' : '保存' }}</button>
        </div>
      </div>
    </div>
  </div>
</template>
