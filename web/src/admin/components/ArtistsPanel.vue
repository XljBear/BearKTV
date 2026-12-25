<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { get, post, put, del } from '../../shared/api'
import type { Artist } from '../../shared/types'

interface PhotoCandidate { id: number; name: string; pic_url: string; alias?: string[] }

const emit = defineEmits<{ (e: 'notify', msg: string): void }>()
const artists = ref<Artist[]>([])
const keyword = ref('')
const editing = ref<Artist | null>(null)
const uploading = ref(false)
const syncing = ref(false)
const photoSearchOpen = ref(false)
const photoQuery = ref('')
const photoSearching = ref(false)
const photoCandidates = ref<PhotoCandidate[]>([])
const photoSearched = ref(false)
const pickingUrl = ref('')

const empty = (): Artist => ({ id: 0, name: '', photo: '', gender: 'unknown', nationality: '', initial: '', song_count: 0 })
const genders = [
  { v: 'male', t: '男歌手' }, { v: 'female', t: '女歌手' },
  { v: 'band', t: '乐队' }, { v: 'group', t: '多人组合' }, { v: 'unknown', t: '未知' }
]

async function load() {
  try { artists.value = await get<Artist[]>('/api/artists?keyword=' + encodeURIComponent(keyword.value)) }
  catch (e: any) { emit('notify', e.message) }
}

function openNew() { editing.value = empty(); closePhotoSearch() }
function openEdit(a: Artist) { editing.value = Object.assign({}, a); closePhotoSearch() }

function closePhotoSearch() {
  photoSearchOpen.value = false
  photoQuery.value = ''
  photoCandidates.value = []
  photoSearched.value = false
  pickingUrl.value = ''
}

function closeEditor() {
  closePhotoSearch()
  editing.value = null
}

function togglePhotoSearch() {
  if (photoSearchOpen.value) { closePhotoSearch(); return }
  photoSearchOpen.value = true
  photoQuery.value = editing.value ? editing.value.name.trim() : ''
  if (photoQuery.value) searchPhotos()
}

function hideImg(e: Event) { (e.target as HTMLImageElement).style.display = 'none' }

async function searchPhotos() {
  const q = photoQuery.value.trim()
  if (!q) { emit('notify', '请输入搜索关键字'); return }
  photoSearching.value = true
  photoSearched.value = false
  try {
    const res = await get<{ items: PhotoCandidate[] }>('/api/admin/artists/search-photos?q=' + encodeURIComponent(q))
    photoCandidates.value = res.items || []
    photoSearched.value = true
  } catch (e: any) { emit('notify', e.message) } finally { photoSearching.value = false }
}

async function pickPhoto(item: PhotoCandidate) {
  if (!item.pic_url || pickingUrl.value) return
  pickingUrl.value = item.pic_url
  try {
    const res = await post<{ url: string }>('/api/admin/artists/fetch-photo', { url: item.pic_url })
    if (editing.value) editing.value.photo = res.url
    closePhotoSearch()
    emit('notify', '照片已下载到本地，点击「保存」生效')
  } catch (e: any) { emit('notify', e.message) } finally { pickingUrl.value = '' }
}

async function syncPhotos() {
  if (syncing.value) return
  syncing.value = true
  try {
    const res = await post<{ total: number; matched: number; no_match: number; failed: number }>('/api/admin/artists/sync-photos', {})
    emit('notify', '同步完成：成功 ' + res.matched + ' 位，未匹配 ' + res.no_match + ' 位' + (res.failed ? '，失败 ' + res.failed + ' 位' : ''))
    load()
  } catch (e: any) { emit('notify', e.message) } finally { syncing.value = false }
}

async function save() {
  if (!editing.value || !editing.value.name.trim()) { emit('notify', '请填写艺人姓名'); return }
  try {
    if (editing.value.id) await put('/api/admin/artists/' + editing.value.id, editing.value)
    else await post('/api/admin/artists', editing.value)
    closeEditor()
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
    fd.append('category', 'artists')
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
      <div style="display:flex;gap:8px">
        <button class="ghost-btn" @click="syncPhotos" :disabled="syncing">{{ syncing ? '同步中...' : '自动同步头像' }}</button>
        <button class="gold-btn" @click="openNew">+ 新建歌手</button>
      </div>
    </div>
    <div class="toolbar">
      <input v-model="keyword" placeholder="搜索艺人姓名" @input="load" style="width:260px" />
      <span class="hint">共 {{ artists.length }} 位艺人 · 自动同步仅匹配姓名完全一致的未设头像艺人</span>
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

    <div class="modal-mask" v-if="editing" @click.self="closeEditor">
      <div class="modal" style="max-width:560px">
        <div class="modal-head"><h2>{{ editing.id ? '编辑歌手' : '新建歌手' }}</h2><button @click="closeEditor">✕</button></div>
        <div class="modal-body">
          <div class="field">
            <label>艺人姓名 *</label>
            <input v-model="editing.name" placeholder="如：邓丽君 / 周杰伦 / Beyond" />
          </div>
          <div class="field">
            <label>照片（上传、搜索选择或填入外部网址）</label>
            <div style="display:flex;gap:8px">
              <input v-model="editing.photo" placeholder="https://... 或 /uploads/..." style="flex:1" />
              <label class="ghost-btn" style="white-space:nowrap;cursor:pointer">
                {{ uploading ? '上传中...' : '上传照片' }}
                <input type="file" accept="image/*" @change="uploadPhoto" style="display:none" />
              </label>
              <button type="button" class="ghost-btn" style="white-space:nowrap" @click="togglePhotoSearch">{{ photoSearchOpen ? '收起搜索' : '搜索照片' }}</button>
            </div>
            <div v-if="editing.photo" style="margin-top:8px">
              <img :src="editing.photo" style="width:84px;height:84px;object-fit:cover;border-radius:10px" />
            </div>
            <div v-if="photoSearchOpen" class="photo-search">
              <div style="display:flex;gap:8px">
                <input v-model="photoQuery" placeholder="按姓名搜索候选照片" style="flex:1" @keyup.enter="searchPhotos" />
                <button type="button" class="ghost-btn" style="white-space:nowrap" :disabled="photoSearching" @click="searchPhotos">{{ photoSearching ? '搜索中...' : '搜索' }}</button>
              </div>
              <div v-if="photoSearched && !photoCandidates.length" class="hint" style="padding:10px 0">没有找到相关候选</div>
              <div class="photo-candidates" v-if="photoCandidates.length">
                <div class="photo-candidate" v-for="c in photoCandidates" :key="c.id">
                  <img v-if="c.pic_url" :src="c.pic_url" :alt="c.name" @error="hideImg" />
                  <div v-else class="fallback">?</div>
                  <div class="pc-info">
                    <div class="pc-name">{{ c.name }}</div>
                    <div class="pc-alias" v-if="c.alias && c.alias.length">{{ c.alias.slice(0, 3).join(' / ') }}</div>
                  </div>
                  <button v-if="c.pic_url" type="button" :disabled="!!pickingUrl" @click="pickPhoto(c)">{{ pickingUrl === c.pic_url ? '下载中...' : '选此照片' }}</button>
                </div>
              </div>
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
          <button class="ghost-btn" @click="closeEditor">取消</button>
          <button class="gold-btn" @click="save">保存</button>
        </div>
      </div>
    </div>
  </div>
</template>
