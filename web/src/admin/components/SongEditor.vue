<script setup lang="ts">
import { ref, watch, computed, nextTick, onMounted, onBeforeUnmount } from 'vue'
import { get, put, post } from '../../shared/api'
import type { Song, Artist, AudioSource, MediaFile, BgVideo } from '../../shared/types'

const props = defineProps<{ song: Song | null }>()
const emit = defineEmits<{ (e: 'close'): void; (e: 'saved', song: Song): void; (e: 'notify', msg: string): void }>()

const form = ref<Song | null>(null)
const artists = ref<Artist[]>([])
const bgVideos = ref<BgVideo[]>([])
const languages = ['国语', '粤语', '英语', '日语', '韩语', '闽南语', '其他']
const fileBrowser = ref<{ open: boolean; dir: string; files: MediaFile[]; purpose: 'audio' | 'lrc' }>({
  open: false, dir: '', files: [], purpose: 'audio'
})
const saving = ref(false)

// 歌手搜索选择器
const pickerRef = ref<HTMLElement | null>(null)
const artistInputRef = ref<HTMLInputElement | null>(null)
const artistQuery = ref('')
const artistOpen = ref(false)
const artistActive = ref(0)
const artistLimit = 200
const creatingArtist = ref(false)

const selectedArtists = computed<Artist[]>(() => {
  if (!form.value) return []
  const map = new Map(artists.value.map(a => [a.id, a]))
  return form.value.artist_ids.map(id => map.get(id)).filter((a): a is Artist => !!a)
})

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

async function init() {
  if (!props.song) { form.value = null; return }
  const copy = JSON.parse(JSON.stringify(props.song)) as Song
  if (!copy.artist_ids) copy.artist_ids = []
  if (!copy.languages) copy.languages = []
  if (!copy.audio_tracks) copy.audio_tracks = []
  if (!copy.audio_sources) copy.audio_sources = []
  form.value = copy
  try { artists.value = await get<Artist[]>('/api/artists') } catch (e: any) { emit('notify', e.message) }
  try { bgVideos.value = (await get<BgVideo[]>('/api/admin/bg-videos') || []).filter(v => v.enabled) }
  catch (e: any) { emit('notify', e.message) }
}

watch(() => props.song, init, { immediate: true })

function toggleArtist(id: number) {
  if (!form.value) return
  const idx = form.value.artist_ids.indexOf(id)
  if (idx >= 0) form.value.artist_ids.splice(idx, 1)
  else form.value.artist_ids.push(id)
}

function clearArtists() {
  if (form.value) form.value.artist_ids = []
}

function onArtistKeydown(e: KeyboardEvent) {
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
    if (list[artistActive.value]) toggleArtist(list[artistActive.value].id)
    else if (canCreateArtist.value) createArtist()
  } else if (e.key === 'Escape') {
    artistOpen.value = false
    artistInputRef.value?.blur()
  }
}

async function createArtist() {
  const name = artistQuery.value.trim()
  if (!name || !form.value || creatingArtist.value) return
  creatingArtist.value = true
  try {
    const created = await post<Artist>('/api/admin/artists', { name })
    artists.value.push(created)
    artists.value.sort((a, b) => (a.initial || '').localeCompare(b.initial || '') || a.name.localeCompare(b.name, 'zh-CN'))
    if (form.value.artist_ids.indexOf(created.id) < 0) form.value.artist_ids.push(created.id)
    artistQuery.value = ''
    artistOpen.value = true
    emit('notify', '已新建并选中歌手「' + created.name + '」')
  } catch (e: any) { emit('notify', e.message) } finally { creatingArtist.value = false }
}

function toggleLanguage(l: string) {
  if (!form.value) return
  const idx = form.value.languages.indexOf(l)
  if (idx >= 0) form.value.languages.splice(idx, 1)
  else form.value.languages.push(l)
}

function setTrackRole(i: number, role: 'original' | 'accompaniment' | 'none') {
  if (!form.value) return
  form.value.audio_tracks[i].role = role
  if (role === 'original') form.value.original_track = i
  if (role === 'accompaniment') form.value.accompaniment_track = i
}

function setSourceRole(i: number, role: 'original' | 'accompaniment' | 'none') {
  if (!form.value) return
  form.value.audio_sources[i].role = role
  if (role === 'original') form.value.original_track = i
  if (role === 'accompaniment') form.value.accompaniment_track = i
}

async function openBrowser(purpose: 'audio' | 'lrc') {
  fileBrowser.value = { open: true, dir: form.value ? form.value.file_path.replace(/\/[^/]+$/, '') : '', files: [], purpose }
  await loadFiles()
}

async function loadFiles() {
  try {
    const res = await get<MediaFile[]>('/api/admin/files?dir=' + encodeURIComponent(fileBrowser.value.dir))
    fileBrowser.value.files = res || []
  } catch (e: any) { emit('notify', e.message) }
}

async function pickFile(f: MediaFile) {
  if (!form.value) return
  if (f.dir) {
    fileBrowser.value.dir = f.path
    loadFiles()
    return
  }
  if (fileBrowser.value.purpose === 'lrc') {
    if (!f.name.toLowerCase().endsWith('.lrc')) { emit('notify', '请选择 .lrc 文件'); return }
    try {
      const res = await get<{ path: string; text: string }>('/api/admin/lrc?path=' + encodeURIComponent(f.path))
      form.value.lrc_path = res.path
      form.value.lrc_text = res.text
      fileBrowser.value.open = false
      emit('notify', '歌词已载入')
    } catch (e: any) { emit('notify', e.message) }
    return
  }
  if (f.type !== 'audio') { emit('notify', '请选择音频文件'); return }
  if (form.value.audio_sources.some(s => s.path === f.path)) { emit('notify', '该文件已添加'); return }
  const src: AudioSource = { md5: '', path: f.path, label: f.name.replace(/\.[^.]+$/, ''), role: 'accompaniment' }
  form.value.audio_sources.push(src)
  if (form.value.accompaniment_track === null) form.value.accompaniment_track = form.value.audio_sources.length - 1
  fileBrowser.value.open = false
  emit('notify', '已添加音频文件，保存时自动计算 MD5')
}

async function save() {
  if (!form.value) return
  if (!form.value.title.trim()) { emit('notify', '请填写歌曲名字'); return }
  saving.value = true
  try {
    const body = {
      title: form.value.title.trim(),
      artist_ids: form.value.artist_ids,
      languages: form.value.languages,
      audio_tracks: form.value.audio_tracks,
      audio_sources: form.value.audio_sources,
      original_track: form.value.original_track,
      accompaniment_track: form.value.accompaniment_track,
      lrc_path: form.value.lrc_path,
      lrc_text: form.value.lrc_text,
      bg_video_id: form.value.bg_video_id || 0
    }
    const saved = await put<Song>('/api/admin/songs/' + form.value.id, body)
    emit('saved', saved)
    emit('notify', '歌曲信息已保存')
  } catch (e: any) { emit('notify', e.message) } finally { saving.value = false }
}
</script>

<template>
  <div class="modal-mask" v-if="form" @click.self="emit('close')">
    <div class="modal">
      <div class="modal-head">
        <h2>编辑歌曲 · {{ form.file_name }}</h2>
        <button @click="emit('close')">✕</button>
      </div>
      <div class="modal-body" v-if="form">
        <div class="form-grid">
          <div class="field">
            <label>歌曲名字 *</label>
            <input v-model="form.title" />
          </div>
          <div class="field">
            <label>源文件 MD5（改名/移动仍按此关联）</label>
            <input :value="form.md5" readonly style="font-family:monospace;color:var(--muted)" />
          </div>
        </div>

        <div class="field">
          <label>歌手（可多选 · 支持中文 / 英文 / 拼音首字母检索）</label>
          <div class="artist-picker" ref="pickerRef">
            <div class="ap-selected" v-if="selectedArtists.length">
              <span class="ap-tag" v-for="a in selectedArtists" :key="a.id">
                {{ a.name }}
                <button type="button" title="移除" @click="toggleArtist(a.id)">✕</button>
              </span>
            </div>
            <div class="ap-input-row">
              <input ref="artistInputRef" v-model="artistQuery" type="text"
                placeholder="输入歌手名或拼音首字母检索，如 zjl / 周杰伦"
                @focus="artistOpen = true" @keydown="onArtistKeydown" />
              <button type="button" class="ap-clear" v-if="form.artist_ids.length" @click="clearArtists">清空已选</button>
            </div>
            <div class="ap-dropdown" v-if="artistOpen">
              <div class="ap-list" v-if="visibleArtists.length">
                <button type="button" class="ap-option" v-for="(a, i) in visibleArtists" :key="a.id"
                  :class="{ on: form.artist_ids.indexOf(a.id) >= 0, active: i === artistActive }"
                  @mousemove="artistActive = i" @mousedown.prevent="toggleArtist(a.id)">
                  <span class="ap-check">{{ form.artist_ids.indexOf(a.id) >= 0 ? '✓' : '' }}</span>
                  <span class="ap-name">{{ a.name }}</span>
                  <span class="ap-count" v-if="a.song_count">{{ a.song_count }} 首</span>
                </button>
              </div>
              <div class="ap-empty" v-else>没有匹配的歌手</div>
              <div class="ap-foot">
                <button type="button" class="ap-create" v-if="canCreateArtist" :disabled="creatingArtist"
                  @mousedown.prevent="createArtist">+ 新建歌手「{{ artistQuery.trim() }}」并选中</button>
                <span class="hint" v-else>共 {{ artists.length }} 位歌手 · 点击列表可勾选/取消</span>
                <span class="hint" v-if="hiddenArtistCount > 0">还有 {{ hiddenArtistCount }} 位未显示，请继续输入缩小范围</span>
              </div>
            </div>
          </div>
          <span class="hint" v-if="!artists.length">暂无歌手，可直接输入名字新建，或到「歌手管理」创建</span>
        </div>

        <div class="field">
          <label>歌曲语言（可多选）</label>
          <div class="check-grid">
            <button v-for="l in languages" :key="l" class="check-chip"
              :class="{ on: form.languages.indexOf(l) >= 0 }" @click="toggleLanguage(l)">{{ l }}</button>
          </div>
        </div>

        <div class="field" v-if="form.media_type === 'video'">
          <label>原唱 / 伴奏音轨（ffprobe 读取视频内所有音轨）</label>
          <div class="track-box" v-for="(t, i) in form.audio_tracks" :key="i">
            <div class="tname">{{ t.title }} <span class="tmeta">{{ t.codec }} · {{ t.channels }}ch · {{ t.sample_rate }}Hz · 流 #{{ t.stream_index }}</span></div>
            <select :value="t.role" @change="setTrackRole(i, ($event.target as HTMLSelectElement).value as any)">
              <option value="none">未指定</option>
              <option value="original">原唱</option>
              <option value="accompaniment">伴奏</option>
            </select>
          </div>
          <span class="hint" v-if="!form.audio_tracks.length">该视频未检测到音频流</span>
        </div>

        <div class="field" v-else>
          <label>原唱 / 伴奏音频文件（可多选，按 MD5 关联，源文件改名后不丢失）</label>
          <div class="track-box" v-for="(s, i) in form.audio_sources" :key="i">
            <div class="tname">{{ s.label }} <span class="tmeta">{{ s.path }} · {{ s.md5 ? s.md5.slice(0, 10) : '待计算' }}</span></div>
            <select :value="s.role" @change="setSourceRole(i, ($event.target as HTMLSelectElement).value as any)">
              <option value="none">未指定</option>
              <option value="original">原唱</option>
              <option value="accompaniment">伴奏</option>
            </select>
          </div>
          <div><button class="ghost-btn" @click="openBrowser('audio')">+ 从曲库添加音频文件</button></div>
        </div>

        <div class="field" v-if="form.media_type === 'audio'">
          <label>循环背景视频（仅纯音频歌曲生效）</label>
          <select v-model.number="form.bg_video_id"
            style="background:#0e1223;border:1px solid var(--line);border-radius:9px;padding:9px 11px;min-width:260px">
            <option :value="0">自动分配（按素材顺序轮转）</option>
            <option v-for="v in bgVideos" :key="v.id" :value="v.id">{{ v.name }} · {{ v.width }}×{{ v.height }}</option>
          </select>
          <span class="hint">未上传背景素材时仍显示深色静态底；可在「背景视频」页管理素材</span>
        </div>

        <div class="field">
          <label>歌词 LRC（可选，扫描时默认匹配同名 .lrc）</label>
          <div style="display:flex;gap:8px;align-items:center;margin-bottom:6px">
            <span class="hint" style="flex:1">{{ form.lrc_path || '未关联歌词文件' }}</span>
            <button class="ghost-btn" @click="openBrowser('lrc')">选择 .lrc 文件</button>
          </div>
          <textarea v-model="form.lrc_text" rows="6" placeholder="[00:00.00]歌词内容..."></textarea>
        </div>
      </div>
      <div class="modal-foot">
        <button class="ghost-btn" @click="emit('close')">取消</button>
        <button class="gold-btn" :disabled="saving" @click="save">{{ saving ? '保存中...' : '保存' }}</button>
      </div>

      <div class="modal-mask" v-if="fileBrowser.open" @click.self="fileBrowser.open = false">
        <div class="modal" style="max-width:560px">
          <div class="modal-head">
            <h2>{{ fileBrowser.purpose === 'audio' ? '选择音频文件' : '选择 LRC 歌词' }} · {{ fileBrowser.dir ? '/' + fileBrowser.dir : '扫描目录' }}</h2>
            <button @click="fileBrowser.open = false">✕</button>
          </div>
          <div class="modal-body">
            <div class="toolbar" style="margin:0">
              <button class="ghost-btn" @click="fileBrowser.dir = fileBrowser.dir.replace(/\/[^/]*$/, ''); loadFiles()">↑ 上级目录</button>
              <span class="hint">只读曲库目录</span>
            </div>
            <div class="file-browser">
              <div class="fb-row" v-for="f in fileBrowser.files" :key="f.path">
                <span>{{ f.dir ? '[目录] ' : '♪ ' }}{{ f.name }}</span>
                <button @click="pickFile(f)">{{ f.dir ? '进入' : '选择' }}</button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
