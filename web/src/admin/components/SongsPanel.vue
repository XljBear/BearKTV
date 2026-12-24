<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { get, post, del } from '../../shared/api'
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

const activeArtists = computed(() => artists.value.filter(a => a.song_count > 0))
const otherArtists = computed(() => artists.value.filter(a => a.song_count === 0))
const showTable = computed(() => view.value !== 'artists')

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
  } catch (e: any) { emit('notify', e.message) }
}

async function refresh() {
  await loadArtists()
  await load()
}

function backToArtists() {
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

    <!-- 一级菜单：按歌手浏览 -->
    <template v-if="view === 'artists'">
      <div class="section-title" style="margin-bottom:12px">
        <b>按歌手查看曲库</b><span>已关联歌手的曲目分类展示</span>
      </div>
      <div class="artist-grid" v-if="activeArtists.length">
        <div class="artist-tile clickable" v-for="a in activeArtists" :key="a.id" @click="selectArtist(a)">
          <img v-if="a.photo" :src="a.photo" :alt="a.name" />
          <div class="fallback" v-else>{{ a.name ? a.name.slice(0, 1) : '?' }}</div>
          <div class="name">{{ a.name }}</div>
          <div class="meta">{{ a.song_count }} 首曲目 →</div>
        </div>
      </div>
      <div class="card empty" v-else>暂无已关联歌手的曲目，可在下方查看未指定歌手的曲目或编辑歌曲指定歌手</div>

      <div class="section-title" style="margin:22px 0 10px">
        <b>未指定歌手的曲目</b><span>{{ unassignedCount }} 首</span>
      </div>
      <div class="card" style="display:flex;align-items:center;justify-content:space-between;cursor:pointer"
        @click="selectUnassigned">
        <div>
          <div style="font-weight:700">查看未指定歌手的曲目</div>
          <div class="hint">尚未设置有效歌手的歌曲集中在此处，可进入后逐首编辑指定歌手</div>
        </div>
        <span style="color:var(--gold);font-size:22px">→</span>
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
        <table class="data">
          <thead>
            <tr>
              <th>歌曲</th><th>歌手</th><th>语种</th><th>类型</th><th>时长</th>
              <th>原唱 / 伴奏</th><th>点播</th><th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="s in songs" :key="s.id">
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
          <h2>选择媒体文件 · {{ manualPicker.dir ? '/' + manualPicker.dir : '扫描目录' }}</h2>
          <button @click="manualPicker.open = false">✕</button>
        </div>
        <div class="modal-body">
          <div class="toolbar" style="margin:0">
            <button class="ghost-btn" @click="manualPicker.dir = manualPicker.dir.replace(/\/[^/]*$/, ''); loadFiles()">↑ 上级目录</button>
            <span class="hint">只读曲库目录，选中后按 MD5 入库</span>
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
  </div>
</template>
