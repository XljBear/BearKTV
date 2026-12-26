<script setup lang="ts">
import { ref, computed, watch, onMounted, onBeforeUnmount, nextTick } from 'vue'
import { get, post, put, del } from '../../shared/api'
import type { Song, Artist, MediaFile } from '../../shared/types'
import SongEditor from './SongEditor.vue'

const emit = defineEmits<{ (e: 'notify', msg: string): void; (e: 'go-scan'): void }>()
const songs = ref<Song[]>([])
const artists = ref<Artist[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = 25
const keyword = ref('')
const initial = ref('')
const language = ref('')
const mediaType = ref('')
const view = ref<'artists' | 'songs' | 'unassigned'>('artists')
const selectedArtist = ref<Artist | null>(null)
const unassignedCount = ref(0)
const editing = ref<Song | null>(null)
const manualPicker = ref<{ open: boolean; dir: string; files: MediaFile[] }>({ open: false, dir: '', files: [] })
const languages = ['国语', '粤语', '英语', '日语', '韩语', '闽南语', '其他']
const initials = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ#'.split('')

// 批量选择与编辑
const selectedIds = ref<number[]>([])
const batchDeleting = ref(false)
const batchEdit = ref<{
  open: boolean; applyArtists: boolean; applyLanguages: boolean
  artistIDs: number[]; languages: string[]; saving: boolean
}>({ open: false, applyArtists: false, applyLanguages: false, artistIDs: [], languages: [], saving: false })
const pickerRef = ref<HTMLElement | null>(null)
const artistInputRef = ref<HTMLInputElement | null>(null)
const artistQuery = ref('')
const artistOpen = ref(false)
const artistActive = ref(0)
const artistLimit = 200
const creatingArtist = ref(false)

// 一级菜单歌手列表：搜索 + 分页
const artistKeyword = ref('')
const artistPage = ref(1)
const artistPageSize = 24
const activeArtists = computed(() => artists.value.filter(a => a.song_count > 0))
const otherArtists = computed(() => artists.value.filter(a => a.song_count === 0))
const filteredActiveArtists = computed(() => {
  const q = artistKeyword.value.trim().toLowerCase()
  if (!q) return activeArtists.value
  return activeArtists.value.filter(a =>
    a.name.toLowerCase().includes(q) || (a.initial || '').toLowerCase().includes(q))
})
const artistPageCount = computed(() => Math.max(1, Math.ceil(filteredActiveArtists.value.length / artistPageSize)))
const pagedActiveArtists = computed(() => {
  const start = (artistPage.value - 1) * artistPageSize
  return filteredActiveArtists.value.slice(start, start + artistPageSize)
})
watch(artistKeyword, () => { artistPage.value = 1 })
const showTable = computed(() => view.value !== 'artists')
const allPageSelected = computed(() => songs.value.length > 0 && songs.value.every(s => selectedIds.value.indexOf(s.id) >= 0))
const somePageSelected = computed(() => songs.value.some(s => selectedIds.value.indexOf(s.id) >= 0))
const matchedArtists = computed<Artist[]>(() => {
  const terms = artistQuery.value.trim().toLowerCase().split(/[\s,，、]+/).filter(Boolean)
  if (!terms.length) return artists.value
  return artists.value.filter(a => {
    const name = a.name.toLowerCase()
    const initial = (a.initial || '').toLowerCase()
    return terms.every(t => name.indexOf(t) >= 0 || initial.indexOf(t) >= 0)
  })
})
const visibleArtists = computed(() => matchedArtists.value.slice(0, artistLimit))
const hiddenArtistCount = computed(() => Math.max(0, matchedArtists.value.length - artistLimit))
const canCreateArtist = computed(() => {
  const name = artistQuery.value.trim()
  return !!name && !artists.value.some(a => a.name.toLowerCase() === name.toLowerCase())
})

watch(artistQuery, () => { artistActive.value = 0; artistOpen.value = true })
watch(artistActive, async () => {
  await nextTick()
  pickerRef.value?.querySelector('.ap-option.active')?.scrollIntoView({ block: 'nearest' })
})
function onDocMouseDown(e: MouseEvent) {
  if (pickerRef.value && !pickerRef.value.contains(e.target as Node)) artistOpen.value = false
}
onMounted(() => document.addEventListener('mousedown', onDocMouseDown))
onBeforeUnmount(() => document.removeEventListener('mousedown', onDocMouseDown))

function fmtDur(s: number) {
  if (!s) return '--:--'
  const m = Math.floor(s / 60), sec = Math.floor(s % 60)
  return (m < 10 ? '0' : '') + m + ':' + (sec < 10 ? '0' : '') + sec
}

async function load() {
  if (!showTable.value) return
  const params = ['page=' + page.value, 'page_size=' + pageSize]
  if (keyword.value.trim()) params.push('keyword=' + encodeURIComponent(keyword.value.trim()))
  if (initial.value) params.push('initial=' + encodeURIComponent(initial.value))
  if (view.value === 'songs' && selectedArtist.value) params.push('artist_id=' + selectedArtist.value.id)
  if (view.value === 'unassigned') params.push('unassigned=1')
  if (language.value) params.push('language=' + encodeURIComponent(language.value))
  if (mediaType.value) params.push('media_type=' + mediaType.value)
  try {
    const res = await get<{ items: Song[]; total: number }>('/api/songs?' + params.join('&'))
    songs.value = res.items || []
    total.value = res.total || 0
  } catch (e: any) { emit('notify', e.message) }
}

async function loadArtists() {
  try {
    artists.value = await get<Artist[]>('/api/artists')
    const meta = await get<{ unassigned_song_count: number }>('/api/meta')
    unassignedCount.value = meta.unassigned_song_count || 0
    if (artistPage.value > artistPageCount.value) artistPage.value = artistPageCount.value
  } catch (e: any) { emit('notify', e.message) }
}

async function refresh() {
  await loadArtists()
  await load()
}

function backToArtists() {
  clearSelection()
  view.value = 'artists'
  selectedArtist.value = null
  keyword.value = ''
  initial.value = ''
  language.value = ''
  mediaType.value = ''
  page.value = 1
  songs.value = []
}

function selectArtist(a: Artist) {
  clearSelection()
  view.value = 'songs'
  selectedArtist.value = a
  keyword.value = ''
  initial.value = ''
  language.value = ''
  mediaType.value = ''
  page.value = 1
  load()
}

function selectUnassigned() {
  clearSelection()
  view.value = 'unassigned'
  selectedArtist.value = null
  keyword.value = ''
  initial.value = ''
  language.value = ''
  mediaType.value = ''
  page.value = 1
  load()
}

async function remove(s: Song) {
  if (!confirm('确认从曲库移除「' + s.title + '」？源文件不会被删除。')) return
  try { await del('/api/admin/songs/' + s.id); emit('notify', '已移除'); refresh() }
  catch (e: any) { emit('notify', e.message) }
}

function clearSelection() { selectedIds.value = [] }

function toggleSelect(id: number) {
  const i = selectedIds.value.indexOf(id)
  if (i >= 0) selectedIds.value.splice(i, 1)
  else selectedIds.value.push(id)
}

function toggleSelectAllPage() {
  if (allPageSelected.value) {
    const pageIDs = new Set(songs.value.map(s => s.id))
    selectedIds.value = selectedIds.value.filter(id => !pageIDs.has(id))
  } else {
    const set = new Set(selectedIds.value)
    for (const s of songs.value) set.add(s.id)
    selectedIds.value = Array.from(set)
  }
}

function openBatchEdit(mode: 'artists' | 'languages') {
  batchEdit.value = {
    open: true,
    applyArtists: mode === 'artists',
    applyLanguages: mode === 'languages',
    artistIDs: [], languages: [], saving: false,
  }
  artistQuery.value = ''
  artistOpen.value = false
  artistActive.value = 0
}

function toggleBatchArtist(id: number) {
  const idx = batchEdit.value.artistIDs.indexOf(id)
  if (idx >= 0) batchEdit.value.artistIDs.splice(idx, 1)
  else batchEdit.value.artistIDs.push(id)
}

function onBatchArtistKeydown(e: KeyboardEvent) {
  if (!artistOpen.value) {
    if (e.key === 'ArrowDown' || e.key === 'Enter') { artistOpen.value = true; e.preventDefault() }
    return
  }
  const list = visibleArtists.value
  if (e.key === 'ArrowDown') {
    e.preventDefault()
    artistActive.value = Math.min(artistActive.value + 1, Math.max(0, list.length - 1))
  } else if (e.key === 'ArrowUp') {
    e.preventDefault()
    artistActive.value = Math.max(artistActive.value - 1, 0)
  } else if (e.key === 'Enter') {
    e.preventDefault()
    if (list[artistActive.value]) toggleBatchArtist(list[artistActive.value].id)
    else if (canCreateArtist.value) createBatchArtist()
  } else if (e.key === 'Escape') {
    artistOpen.value = false
    artistInputRef.value?.blur()
  }
}

async function createBatchArtist() {
  const name = artistQuery.value.trim()
  if (!name || creatingArtist.value) return
  creatingArtist.value = true
  try {
    const created = await post<Artist>('/api/admin/artists', { name })
    artists.value.push(created)
    artists.value.sort((a, b) => (a.initial || '').localeCompare(b.initial || '') || a.name.localeCompare(b.name, 'zh-CN'))
    if (batchEdit.value.artistIDs.indexOf(created.id) < 0) batchEdit.value.artistIDs.push(created.id)
    artistQuery.value = ''
    artistOpen.value = true
    emit('notify', '已新建并选中歌手「' + created.name + '」')
  } catch (e: any) { emit('notify', e.message) } finally { creatingArtist.value = false }
}

function toggleBatchLanguage(l: string) {
  const idx = batchEdit.value.languages.indexOf(l)
  if (idx >= 0) batchEdit.value.languages.splice(idx, 1)
  else batchEdit.value.languages.push(l)
}

async function saveBatchEdit() {
  const ids = [...selectedIds.value]
  if (!ids.length) { emit('notify', '请先选择歌曲'); return }
  const body: any = { ids }
  if (batchEdit.value.applyArtists) body.artist_ids = [...batchEdit.value.artistIDs]
  if (batchEdit.value.applyLanguages) body.languages = [...batchEdit.value.languages]
  if (!batchEdit.value.applyArtists && !batchEdit.value.applyLanguages) {
    emit('notify', '请至少勾选一项要修改的内容')
    return
  }
  batchEdit.value.saving = true
  try {
    const res = await put<{ updated: number }>('/api/admin/songs/batch', body)
    batchEdit.value.open = false
    artistOpen.value = false
    clearSelection()
    emit('notify', '已批量更新 ' + (res.updated || 0) + ' 首歌曲')
    await refresh()
  } catch (e: any) { emit('notify', e.message) } finally { batchEdit.value.saving = false }
}

async function batchDelete() {
  const ids = [...selectedIds.value]
  if (!ids.length || !confirm('确认从曲库移除选中的 ' + ids.length + ' 首歌曲？源文件不会被删除。')) return
  batchDeleting.value = true
  try {
    const res = await del<{ deleted: number }>('/api/admin/songs/batch', { ids })
    clearSelection()
    emit('notify', '已移除 ' + (res.deleted || 0) + ' 首歌曲')
    await refresh()
  } catch (e: any) { emit('notify', e.message) } finally { batchDeleting.value = false }
}

async function openManual() {
  manualPicker.value = { open: true, dir: '', files: [] }
  await loadFiles()
}

async function loadFiles() {
  try {
    const res = await get<MediaFile[]>('/api/admin/files?dir=' + encodeURIComponent(manualPicker.value.dir))
    manualPicker.value.files = res || []
  } catch (e: any) { emit('notify', e.message) }
}

async function pickManual(f: MediaFile) {
  if (f.dir) {
    manualPicker.value.dir = f.path
    loadFiles()
    return
  }
  if (!f.type) { emit('notify', '请选择视频或音频文件'); return }
  try {
    const created = await post<Song>('/api/admin/songs', { path: f.path })
    manualPicker.value.open = false
    editing.value = created
    emit('notify', '已导入文件，可补充歌曲信息')
    refresh()
  } catch (e: any) { emit('notify', e.message) }
}

function artistNames(s: Song) { return s.artists && s.artists.length ? s.artists.map(a => a.name).join(' / ') : '-' }
function roles(s: Song) {
  if (s.media_type === 'video') {
    const o = s.original_track !== null && s.audio_tracks[s.original_track] ? s.audio_tracks[s.original_track].title : '-'
    const a = s.accompaniment_track !== null && s.audio_tracks[s.accompaniment_track] ? s.audio_tracks[s.accompaniment_track].title : '-'
    return '原:' + o + ' / 伴:' + a
  }
  const o = s.original_track !== null && s.audio_sources[s.original_track] ? s.audio_sources[s.original_track].label : '-'
  const a = s.accompaniment_track !== null && s.audio_sources[s.accompaniment_track] ? s.audio_sources[s.accompaniment_track].label : '-'
  return '原:' + o + ' / 伴:' + a
}

onMounted(refresh)
</script>

<template>
  <div>
    <div class="page-head">
      <h1>曲库管理</h1>
      <div style="display:flex;gap:8px">
        <button v-if="showTable" class="ghost-btn" @click="backToArtists">← 返回歌手列表</button>
        <button class="ghost-btn" @click="emit('go-scan')">⤓ 扫描目录</button>
        <button class="gold-btn" @click="openManual">+ 手动添加</button>
      </div>
    </div>

    <!-- 一级菜单：未绑定歌手入口置顶 + 按歌手浏览（可搜索、分页） -->
    <template v-if="view === 'artists'">
      <div class="section-title" style="margin-bottom:12px">
        <b>未指定歌手的曲目</b><span>{{ unassignedCount }} 首</span>
      </div>
      <div class="card" style="display:flex;align-items:center;justify-content:space-between;cursor:pointer;border-color:rgba(245,196,107,.35)"
        @click="selectUnassigned">
        <div>
          <div style="font-weight:700">查看未指定歌手的曲目</div>
          <div class="hint">尚未设置有效歌手的歌曲集中在此处，可进入后逐首编辑指定歌手</div>
        </div>
        <span style="color:var(--gold);font-size:22px">→</span>
      </div>

      <div class="section-title" style="margin:22px 0 10px">
        <b>按歌手查看曲库</b><span>已关联歌手的曲目分类展示</span>
      </div>
      <div class="toolbar" style="margin-bottom:12px">
        <input v-model="artistKeyword" placeholder="搜索歌手名或拼音首字母，如 zjl / 周杰伦" style="width:280px" />
        <span class="hint">共 {{ filteredActiveArtists.length }} 位歌手</span>
      </div>
      <div class="artist-grid" v-if="pagedActiveArtists.length">
        <div class="artist-tile clickable" v-for="a in pagedActiveArtists" :key="a.id" @click="selectArtist(a)">
          <img v-if="a.photo" :src="a.photo" :alt="a.name" />
          <div class="fallback" v-else>{{ a.name ? a.name.slice(0, 1) : '?' }}</div>
          <div class="name">{{ a.name }}</div>
          <div class="meta">{{ a.song_count }} 首曲目 →</div>
        </div>
      </div>
      <div class="card empty" v-else>{{ artistKeyword.trim() ? '没有匹配的歌手' : '暂无已关联歌手的曲目，可在上方查看未指定歌手的曲目或编辑歌曲指定歌手' }}</div>
      <div class="pager" v-if="filteredActiveArtists.length > artistPageSize">
        <button :disabled="artistPage <= 1" @click="artistPage--">上一页</button>
        <span>第 {{ artistPage }} / {{ artistPageCount }} 页</span>
        <button :disabled="artistPage >= artistPageCount" @click="artistPage++">下一页</button>
      </div>

      <div class="hint" v-if="otherArtists.length" style="margin-top:16px">
        另有 {{ otherArtists.length }} 位歌手暂无关联曲目，可在「歌手管理」中查看：
        {{ otherArtists.map(a => a.name).join('、') }}
      </div>
    </template>

    <!-- 二级菜单：具体歌曲列表 -->
    <template v-else>
      <div class="page-head" style="margin-bottom:14px">
        <h2 style="margin:0;color:var(--gold)">
          {{ view === 'unassigned' ? '未指定歌手的曲目' : (selectedArtist ? selectedArtist.name + ' 的曲目' : '曲库') }}
        </h2>
        <span class="hint">{{ total }} 首</span>
      </div>

      <div class="toolbar">
        <input v-model="keyword" placeholder="搜索歌名 / 文件名" @input="page = 1; load()" style="width:230px" />
        <select v-model="initial" @change="page = 1; load()">
          <option value="">全部首字母</option>
          <option v-for="l in initials" :key="l" :value="l">{{ l }}</option>
        </select>
        <select v-model="language" @change="page = 1; load()">
          <option value="">全部语种</option>
          <option v-for="l in languages" :key="l" :value="l">{{ l }}</option>
        </select>
        <select v-model="mediaType" @change="page = 1; load()">
          <option value="">全部类型</option>
          <option value="video">视频 MV</option>
          <option value="audio">纯音频</option>
        </select>
        <span class="hint">共 {{ total }} 首</span>
      </div>

      <div class="card" style="padding:0;overflow:auto">
        <div class="batch-bar" v-if="selectedIds.length">
          <span>已选 <b>{{ selectedIds.length }}</b> 首</span>
          <button @click="openBatchEdit('artists')">批量编辑艺人</button>
          <button @click="openBatchEdit('languages')">批量编辑语种</button>
          <button class="danger" :disabled="batchDeleting" @click="batchDelete">{{ batchDeleting ? '删除中...' : '批量删除' }}</button>
          <button class="clear" @click="clearSelection">清空选择</button>
        </div>
        <table class="data song-table">
          <thead>
            <tr>
              <th><input type="checkbox" :checked="allPageSelected" @change="toggleSelectAllPage"
                :title="somePageSelected && !allPageSelected ? '部分选中，点击全选本页' : '全选/取消本页'" /></th>
              <th>歌曲</th><th>歌手</th><th>语种</th><th>类型</th><th>时长</th>
              <th>原唱 / 伴奏</th><th>点播</th><th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="s in songs" :key="s.id" :class="{ 'row-selected': selectedIds.indexOf(s.id) >= 0 }">
              <td><input type="checkbox" :checked="selectedIds.indexOf(s.id) >= 0" @change="toggleSelect(s.id)" /></td>
              <td>
                <div style="font-weight:700">{{ s.title }}</div>
                <div class="hint">{{ s.file_path }} · {{ s.md5.slice(0, 8) }}</div>
              </td>
              <td>{{ artistNames(s) }}</td>
              <td><span class="tag" v-for="l in s.languages" :key="l" style="margin-right:4px">{{ l }}</span><span v-if="!s.languages.length">-</span></td>
              <td><span class="tag gold" v-if="s.media_type === 'video'">MV</span><span class="tag pink" v-else>音频</span></td>
              <td>{{ fmtDur(s.duration) }}</td>
              <td class="hint" style="max-width:240px">{{ roles(s) }}</td>
              <td>{{ s.play_count }}</td>
              <td>
                <div class="row-actions">
                  <button @click="editing = s">编辑</button>
                  <button class="del" @click="remove(s)">删除</button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
        <div class="empty" v-if="!songs.length">该分类下暂无歌曲</div>
      </div>

      <div class="pager">
        <button :disabled="page <= 1" @click="page--; load()">上一页</button>
        <span>第 {{ page }} / {{ Math.max(1, Math.ceil(total / pageSize)) }} 页</span>
        <button :disabled="page >= Math.ceil(total / pageSize)" @click="page++; load()">下一页</button>
      </div>
    </template>

    <SongEditor :song="editing" @close="editing = null" @saved="refresh()" @notify="emit('notify', $event)" />

    <div class="modal-mask" v-if="manualPicker.open" @click.self="manualPicker.open = false">
      <div class="modal" style="max-width:600px">
        <div class="modal-head">
          <h2>选择媒体文件 · {{ manualPicker.dir ? '/' + manualPicker.dir : '曲库目录' }}</h2>
          <button @click="manualPicker.open = false">✕</button>
        </div>
        <div class="modal-body">
          <div class="toolbar" style="margin:0">
            <button class="ghost-btn" @click="manualPicker.dir = manualPicker.dir.replace(/\/[^/]*$/, ''); loadFiles()">↑ 上级目录</button>
            <span class="hint">选中后按 MD5 入库，源文件不会被修改</span>
          </div>
          <div class="file-browser">
            <div class="fb-row" v-for="f in manualPicker.files" :key="f.path">
              <span>{{ f.dir ? '[目录] ' : (f.type === 'video' ? '[MV] ' : f.type === 'audio' ? '[音频] ' : '[LRC] ') }}{{ f.name }}</span>
              <button @click="pickManual(f)">{{ f.dir ? '进入' : '选择' }}</button>
            </div>
          </div>
        </div>
      </div>
    </div>

    <div class="modal-mask" v-if="batchEdit.open" @click.self="batchEdit.open = false">
      <div class="modal" style="max-width:620px">
        <div class="modal-head">
          <h2>批量编辑 · 已选 {{ selectedIds.length }} 首</h2>
          <button @click="batchEdit.open = false">✕</button>
        </div>
        <div class="modal-body">
          <div class="field">
            <label class="batch-check-label"><input type="checkbox" v-model="batchEdit.applyArtists" /> 修改歌手（覆盖所选歌曲的歌手）</label>
            <div class="artist-picker" v-if="batchEdit.applyArtists" ref="pickerRef">
              <div class="ap-selected" v-if="batchEdit.artistIDs.length">
                <span class="ap-tag" v-for="id in batchEdit.artistIDs" :key="id">
                  {{ (artists.find(a => a.id === id) || {}).name || id }}
                  <button type="button" title="移除" @click="toggleBatchArtist(id)">✕</button>
                </span>
              </div>
              <div class="ap-input-row">
                <input ref="artistInputRef" v-model="artistQuery" type="text"
                  placeholder="输入歌手名或拼音首字母检索，如 zjl / 周杰伦"
                  @focus="artistOpen = true" @keydown="onBatchArtistKeydown" />
                <button type="button" class="ap-clear" v-if="batchEdit.artistIDs.length" @click="batchEdit.artistIDs = []">清空已选</button>
              </div>
              <div class="ap-dropdown" v-if="artistOpen">
                <div class="ap-list" v-if="visibleArtists.length">
                  <button type="button" class="ap-option" v-for="(a, i) in visibleArtists" :key="a.id"
                    :class="{ on: batchEdit.artistIDs.indexOf(a.id) >= 0, active: i === artistActive }"
                    @mousemove="artistActive = i" @mousedown.prevent="toggleBatchArtist(a.id)">
                    <span class="ap-check">{{ batchEdit.artistIDs.indexOf(a.id) >= 0 ? '✓' : '' }}</span>
                    <span class="ap-name">{{ a.name }}</span>
                    <span class="ap-count" v-if="a.song_count">{{ a.song_count }} 首</span>
                  </button>
                </div>
                <div class="ap-empty" v-else>没有匹配的歌手</div>
                <div class="ap-foot">
                  <button type="button" class="ap-create" v-if="canCreateArtist" :disabled="creatingArtist"
                    @mousedown.prevent="createBatchArtist">+ 新建歌手「{{ artistQuery.trim() }}」并选中</button>
                  <span class="hint" v-else>共 {{ artists.length }} 位歌手 · 点击列表可勾选/取消</span>
                  <span class="hint" v-if="hiddenArtistCount > 0">还有 {{ hiddenArtistCount }} 位未显示，请继续输入缩小范围</span>
                </div>
              </div>
            </div>
            <span class="hint">不选择任何歌手并保存，可将所选歌曲的歌手清空</span>
          </div>

          <div class="field">
            <label class="batch-check-label"><input type="checkbox" v-model="batchEdit.applyLanguages" /> 修改语种（覆盖所选歌曲的语种）</label>
            <div class="check-grid" v-if="batchEdit.applyLanguages">
              <button v-for="l in languages" :key="l" class="check-chip"
                :class="{ on: batchEdit.languages.indexOf(l) >= 0 }" @click="toggleBatchLanguage(l)">{{ l }}</button>
              <button class="check-chip" v-if="batchEdit.languages.length" @click="batchEdit.languages = []">清空语种</button>
            </div>
            <span class="hint">不选择任何语种并保存，可将所选歌曲的语种清空</span>
          </div>
        </div>
        <div class="modal-foot">
          <button class="ghost-btn" @click="batchEdit.open = false">取消</button>
          <button class="gold-btn" :disabled="batchEdit.saving" @click="saveBatchEdit">
            {{ batchEdit.saving ? '保存中...' : '应用到 ' + selectedIds.length + ' 首歌曲' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
