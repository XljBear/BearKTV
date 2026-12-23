<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { get, post, put, del } from '../../shared/api'
import type { Artist } from '../../shared/types'

const emit = defineEmits<{ (e: 'notify', msg: string): void }>()
const artists = ref<Artist[]>([])
const keyword = ref('')
const editing = ref<Artist | null>(null)
const uploading = ref(false)

const empty = (): Artist => ({ id: 0, name: '', photo: '', gender: 'unknown', nationality: '', initial: '', song_count: 0 })
const genders = [
  { v: 'male', t: '男歌手' }, { v: 'female', t: '女歌手' },
  { v: 'band', t: '乐队' }, { v: 'group', t: '多人组合' }, { v: 'unknown', t: '未知' }
]

async function load() {
  try { artists.value = await get<Artist[]>('/api/artists?keyword=' + encodeURIComponent(keyword.value)) }
  catch (e: any) { emit('notify', e.message) }
}

function openNew() { editing.value = empty() }
function openEdit(a: Artist) { editing.value = Object.assign({}, a) }

async function save() {
  if (!editing.value || !editing.value.name.trim()) { emit('notify', '请填写艺人姓名'); return }
  try {
    if (editing.value.id) await put('/api/admin/artists/' + editing.value.id, editing.value)
    else await post('/api/admin/artists', editing.value)
    editing.value = null
    emit('notify', '已保存')
    load()
  } catch (e: any) { emit('notify', e.message) }
}

async function remove(a: Artist) {
  if (!confirm('确认删除歌手「' + a.name + '」？')) return
  try { await del('/api/admin/artists/' + a.id); emit('notify', '已删除'); load() }
  catch (e: any) { emit('notify', e.message) }
}

async function uploadPhoto(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files && input.files[0]
  if (!file || !editing.value) return
  uploading.value = true
  try {
    const fd = new FormData()
    fd.append('file', file)
    const res = await post<{ url: string }>('/api/admin/upload', fd)
    editing.value.photo = res.url
    emit('notify', '照片上传成功')
  } catch (err: any) { emit('notify', err.message) } finally {
    uploading.value = false
    input.value = ''
  }
}

function genderText(g: string) { return (genders.find(x => x.v === g) || {}).t || '艺人' }

onMounted(load)
</script>

<template>
  <div>
    <div class="page-head">
      <h1>歌手管理</h1>
      <button class="gold-btn" @click="openNew">+ 新建歌手</button>
    </div>
    <div class="toolbar">
      <input v-model="keyword" placeholder="搜索艺人姓名" @input="load" style="width:260px" />
      <span class="hint">共 {{ artists.length }} 位艺人</span>
    </div>

    <div class="artist-grid" v-if="artists.length">
      <div class="artist-tile" v-for="a in artists" :key="a.id">
        <img v-if="a.photo" :src="a.photo" :alt="a.name" />
        <div class="fallback" v-else>{{ a.name ? a.name.slice(0, 1) : '?' }}</div>
        <div class="name">{{ a.name }}</div>
        <div class="meta">{{ genderText(a.gender) }} · {{ a.nationality || '未填国籍' }} · {{ a.initial }}</div>
        <div class="row-actions" style="justify-content:center">
          <button @click="openEdit(a)">编辑</button>
          <button class="del" @click="remove(a)">删除</button>
        </div>
      </div>
    </div>
    <div class="card empty" v-else>暂无歌手，点击右上角新建</div>

    <div class="modal-mask" v-if="editing" @click.self="editing = null">
      <div class="modal" style="max-width:520px">
        <div class="modal-head"><h2>{{ editing.id ? '编辑歌手' : '新建歌手' }}</h2><button @click="editing = null">✕</button></div>
        <div class="modal-body">
          <div class="field">
            <label>艺人姓名 *</label>
            <input v-model="editing.name" placeholder="如：邓丽君 / 周杰伦 / Beyond" />
          </div>
          <div class="field">
            <label>照片（上传或填入外部网址）</label>
            <div style="display:flex;gap:8px">
              <input v-model="editing.photo" placeholder="https://... 或 /uploads/..." style="flex:1" />
              <label class="ghost-btn" style="white-space:nowrap;cursor:pointer">
                {{ uploading ? '上传中...' : '上传照片' }}
                <input type="file" accept="image/*" @change="uploadPhoto" style="display:none" />
              </label>
            </div>
            <div v-if="editing.photo" style="margin-top:8px">
              <img :src="editing.photo" style="width:84px;height:84px;object-fit:cover;border-radius:10px" />
            </div>
          </div>
          <div class="form-grid">
            <div class="field">
              <label>性别 / 类型</label>
              <select v-model="editing.gender">
                <option v-for="g in genders" :key="g.v" :value="g.v">{{ g.t }}</option>
              </select>
            </div>
            <div class="field">
              <label>国籍 / 地区</label>
              <input v-model="editing.nationality" placeholder="如：中国、中国香港、日本" />
            </div>
          </div>
        </div>
        <div class="modal-foot">
          <button class="ghost-btn" @click="editing = null">取消</button>
          <button class="gold-btn" @click="save">保存</button>
        </div>
      </div>
    </div>
  </div>
</template>
