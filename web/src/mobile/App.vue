<script setup lang="ts">
import { ref, computed, watch, nextTick, onMounted, onUnmounted } from 'vue'
import { get, post, del, wsUrl, formatDuration } from '../shared/api'
import { AVATARS, avatarUrl, loadProfile, saveProfile } from '../shared/profile'
import type { SingerProfile } from '../shared/profile'
import type { Song, Artist, Snapshot, QueueItem, Interaction, CustomButton, WsMessage } from '../shared/types'

const tab = ref<'order' | 'queue' | 'interaction' | 'special' | 'remote'>('order')
const mode = ref<'title' | 'initial' | 'artist' | 'language'>('title')
const keyword = ref('')
const activeInitial = ref('')
const activeArtist = ref<number | null>(null)
const activeLanguage = ref('')
const songs = ref<Song[]>([])
const artists = ref<Artist[]>([])
const snapshot = ref<Snapshot>({
  queue: [],
  state: {
    connected: false, playing: false, paused: false, ended: false, progress: 0,
    duration: 0, volume: 0.8, track_index: 0, role: 'original',
    current_song_id: 0, current_song_md5: '', updated_at: ''
  },
  prepared: {},
  ad_mode: false
})
const initials = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ#'.split('')
const languages = ['国语', '粤语', '英语', '日语', '韩语', '闽南语', '其他']
const toastMsg = ref('')
let toastTimer: number | null = null
let socket: WebSocket | null = null
let reconnectTimer: number | null = null

// 点歌人身份仅存本机浏览器，服务端不做认证
const profile = ref<SingerProfile | null>(loadProfile())
const showProfileDialog = ref(!profile.value)
const draftName = ref(profile.value ? profile.value.name : '')
const draftAvatar = ref(profile.value ? profile.value.avatar : AVATARS[0].id)

function openProfile() {
  draftName.value = profile.value ? profile.value.name : ''
  draftAvatar.value = profile.value ? profile.value.avatar : AVATARS[0].id
  showProfileDialog.value = true
}

function submitProfile() {
  const name = draftName.value.trim()
  if (!name) return
  profile.value = saveProfile({ name, avatar: draftAvatar.value })
  showProfileDialog.value = false
  notify('你好，' + profile.value.name + ' ♪')
}

function singerOf(it: QueueItem): string {
  return it.added_by || '手机点歌'
}

const state = computed(() => snapshot.value.state)
const queue = computed(() => snapshot.value.queue)
const currentSong = computed(() => queue.value[0] ? queue.value[0].song : null)
const queuedCount = computed(() => queue.value.length)
const headPrepared = computed(() => queue.value.length > 0 && queue.value[0].prepared)
const canSkip = computed(() => headPrepared.value || queue.value.length === 1)
const adMode = computed(() => !!snapshot.value.ad_mode)
const volumePercent = computed(() => Math.round((state.value.volume || 0) * 100))
const isMuted = computed(() => state.value.volume <= 0.001)
const lastVolume = ref(0.8)
const interactions = computed(() => snapshot.value.interactions || [])
const customButtons = computed(() => snapshot.value.custom_buttons || [])
const cooldownUntil = ref<Record<number, number>>({})
const customCooldownUntil = ref<Record<number, number>>({})
const nowTs = ref(Date.now())
let clockTimer: number | null = null

function leftSeconds(map: Record<number, number>, id: number): number {
  const until = map[id] || 0
  return Math.max(0, Math.ceil((until - nowTs.value) / 1000))
}
function cooldownLeft(id: number): number { return leftSeconds(cooldownUntil.value, id) }
function customCooldownLeft(id: number): number { return leftSeconds(customCooldownUntil.value, id) }

async function triggerInteraction(a: Interaction) {
  if (!profile.value || cooldownLeft(a.id) > 0) return
  try {
    await post('/api/interactions/' + a.id + '/trigger', {
      added_by: profile.value.name,
      added_by_avatar: profile.value.avatar
    })
    cooldownUntil.value[a.id] = Date.now() + 5000
    nowTs.value = Date.now()
    notify(a.name)
  } catch (e: any) {
    if (e.message && e.message.indexOf('冷却') >= 0) {
      cooldownUntil.value[a.id] = Date.now() + 5000
      nowTs.value = Date.now()
    }
    notify(e.message)
  }
}

function pad2(n: number): string { return (n < 10 ? '0' : '') + n }

// 每次切换分页（或点歌子模式）都滚回顶部，重复点当前页也回到顶部
function scrollTop(): void {
  nextTick(() => {
    window.scrollTo(0, 0)
    document.documentElement.scrollTop = 0
    document.body.scrollTop = 0
  })
}

function switchTab(t: typeof tab.value): void {
  tab.value = t
  scrollTop()
}

watch(tab, scrollTop)
watch(mode, scrollTop)
// 可用项被清空时，若正停留在对应子页则自动退回包厢控制
watch([interactions, customButtons], ([ints, btns]) => {
  if (tab.value === 'interaction' && ints.length === 0) switchTab('remote')
  else if (tab.value === 'special' && btns.length === 0) switchTab('remote')
})

function notify(msg: string) {
  toastMsg.value = msg
  if (toastTimer) clearTimeout(toastTimer)
  toastTimer = window.setTimeout(() => { toastMsg.value = '' }, 2200)
}

async function loadArtists() {
  try {
    const res = await get<Artist[]>('/api/artists')
    artists.value = res || []
  } catch (e: any) { notify(e.message) }
}

async function loadSongs() {
  const params: string[] = ['page_size=100']
  if (keyword.value.trim()) params.push('keyword=' + encodeURIComponent(keyword.value.trim()))
  if (mode.value === 'initial' && activeInitial.value) params.push('initial=' + encodeURIComponent(activeInitial.value))
  if (mode.value === 'artist' && activeArtist.value) params.push('artist_id=' + activeArtist.value)
  if (mode.value === 'language' && activeLanguage.value) params.push('language=' + encodeURIComponent(activeLanguage.value))
  try {
    const res = await get<{ items: Song[]; total: number }>('/api/songs?' + params.join('&'))
    songs.value = res.items || []
  } catch (e: any) { notify(e.message) }
}

async function loadState() {
  try {
    snapshot.value = await get<Snapshot>('/api/state')
  } catch (e: any) { /* ignore */ }
}

function connectWS() {
  socket = new WebSocket(wsUrl('mobile'))
  socket.onmessage = (evt) => {
    try {
      const msg = JSON.parse(evt.data) as WsMessage
      if (msg.type === 'sync') snapshot.value = msg.payload
    } catch (e) { /* ignore */ }
  }
  socket.onclose = () => {
    if (reconnectTimer) clearTimeout(reconnectTimer)
    reconnectTimer = window.setTimeout(connectWS, 3000)
  }
}

function setMode(m: typeof mode.value) {
  mode.value = m
  keyword.value = ''
  activeInitial.value = ''
  activeArtist.value = null
  activeLanguage.value = ''
  loadSongs()
}

function pickInitial(l: string) {
  activeInitial.value = activeInitial.value === l ? '' : l
  loadSongs()
}

function pickArtist(id: number) {
  activeArtist.value = activeArtist.value === id ? null : id
  loadSongs()
}

function pickLanguage(l: string) {
  activeLanguage.value = activeLanguage.value === l ? '' : l
  loadSongs()
}

function isQueued(songID: number): boolean {
  for (let i = 0; i < queue.value.length; i++) {
    if (queue.value[i].song_id === songID) return true
  }
  return false
}

async function orderSong(song: Song) {
  if (!profile.value || isQueued(song.id)) return
  try {
    snapshot.value = await post<Snapshot>('/api/queue', {
      song_id: song.id,
      added_by: profile.value ? profile.value.name : '手机点歌',
      added_by_avatar: profile.value ? profile.value.avatar : ''
    })
    notify('✓ 已点：' + song.title)
  } catch (e: any) { notify(e.message) }
}

async function control(action: string, value?: any) {
  if (adMode.value && ['pause', 'resume', 'toggle_play', 'role', 'seek'].indexOf(action) >= 0) return
  try {
    snapshot.value = await post<Snapshot>('/api/control', {
      action, value,
      added_by: profile.value ? profile.value.name : '',
      added_by_avatar: profile.value ? profile.value.avatar : ''
    })
  } catch (e: any) { notify(e.message) }
}

function toggleRole() {
  control('role', state.value.role === 'accompaniment' ? 'original' : 'accompaniment')
}

function changeVolume(delta: number) {
  if (isMuted.value && delta > 0) {
    control('volume', Math.min(1, (lastVolume.value || 0.8) + delta))
    return
  }
  const next = Math.max(0, Math.min(1, state.value.volume + delta))
  if (next > 0) lastVolume.value = next
  control('volume', next)
}

function toggleMute() {
  if (isMuted.value) {
    control('volume', lastVolume.value || 0.8)
  } else {
    if (state.value.volume > 0) lastVolume.value = state.value.volume
    control('volume', 0)
  }
}

async function playNextItem(id: number) {
  try { snapshot.value = await post<Snapshot>('/api/queue/' + id + '/play-next'); notify('已插到当前播放之后') }
  catch (e: any) { notify(e.message) }
}

async function removeItem(id: number) {
  try { snapshot.value = await del<Snapshot>('/api/queue/' + id); notify('已从列表移除') }
  catch (e: any) { notify(e.message) }
}

async function clearQueue() {
  try { snapshot.value = await del<Snapshot>('/api/queue'); notify('已清空点歌列表') }
  catch (e: any) { notify(e.message) }
}

async function triggerCustomButton(b: CustomButton) {
  if (customCooldownLeft(b.id) > 0) return
  try {
    await post('/api/custom-buttons/' + b.id + '/trigger', {
      added_by: profile.value ? profile.value.name : '',
      added_by_avatar: profile.value ? profile.value.avatar : ''
    })
    customCooldownUntil.value[b.id] = Date.now() + Math.max(0, b.cooldown || 0) * 1000
    nowTs.value = Date.now()
    notify(b.name)
  } catch (e: any) {
    if (e.message && e.message.indexOf('冷却') >= 0) {
      const retry = e.retry_after ? Number(e.retry_after) : (b.cooldown || 5)
      customCooldownUntil.value[b.id] = Date.now() + retry * 1000
      nowTs.value = Date.now()
    }
    notify(e.message)
  }
}

function artistNames(song: Song): string {
  return song.artists && song.artists.length ? song.artists.map(a => a.name).join(' / ') : '未知歌手'
}

function avatarText(name: string): string {
  return name ? name.slice(0, 1) : '歌'
}

function genderText(g: string): string {
  return ({ male: '男', female: '女', band: '乐队', group: '组合', unknown: '艺人' } as Record<string, string>)[g] || '艺人'
}

onMounted(() => {
  loadArtists()
  loadSongs()
  loadState()
  connectWS()
  clockTimer = window.setInterval(() => { nowTs.value = Date.now() }, 250)
})

onUnmounted(() => {
  if (socket) socket.close()
  if (reconnectTimer) clearTimeout(reconnectTimer)
  if (toastTimer) clearTimeout(toastTimer)
  if (clockTimer) clearInterval(clockTimer)
})
</script>

<template>
  <div class="mobile-app">
    <div class="toast" v-if="toastMsg">{{ toastMsg }}</div>

    <!-- 未设置形象/昵称前，不渲染点歌界面 -->
    <template v-if="profile">
    <header class="m-header">
      <div class="brand-row">
        <div class="brand">阿熊 KTV <small>HOME KARAOKE</small></div>
        <button class="profile-chip" @click="openProfile" title="更换形象与昵称">
          <img v-if="profile" :src="avatarUrl(profile.avatar)" :alt="profile.name" />
          <span class="profile-chip-name">{{ profile ? profile.name : '设置身份' }}</span>
        </button>
      </div>
      <div class="search-box" v-if="tab === 'order'">
        <span style="color: var(--gold); font-size: 16px">⌕</span>
        <input v-model="keyword" @input="loadSongs" placeholder="搜索歌名 / 歌手 / 拼音首字母" />
        <button class="clear" v-if="keyword" @click="keyword = ''; loadSongs()">×</button>
      </div>
      <div class="mode-tabs" v-if="tab === 'order'">
        <button v-for="m in (['title','initial','artist','language'] as const)" :key="m"
          :class="{ active: mode === m }" @click="setMode(m)">
          {{ { title: '按歌名', initial: '首字母', artist: '按歌手', language: '按语种' }[m] }}
        </button>
      </div>
    </header>

    <!-- 点歌 -->
    <main class="content" v-if="tab === 'order'">
      <template v-if="mode === 'initial'">
        <div class="section-title"><b>拼音首字母选歌</b><span>{{ activeInitial || '全部' }}</span></div>
        <div class="letter-grid">
          <button v-for="l in initials" :key="l" :class="{ active: activeInitial === l }" @click="pickInitial(l)">{{ l }}</button>
        </div>
      </template>
      <template v-if="mode === 'artist'">
        <div class="section-title"><b>歌星点歌</b><span>共 {{ artists.length }} 位</span></div>
        <div class="artist-grid">
          <div class="artist-card" v-for="a in artists" :key="a.id" :class="{ active: activeArtist === a.id }" @click="pickArtist(a.id)">
            <div class="artist-avatar">
              <img v-if="a.photo" :src="a.photo" :alt="a.name" style="width:100%;height:100%;border-radius:50%" />
              <span v-else>{{ avatarText(a.name) }}</span>
            </div>
            <div class="artist-name">{{ a.name }}</div>
            <div class="artist-sub">{{ genderText(a.gender) }} {{ a.nationality }}</div>
          </div>
        </div>
      </template>
      <template v-if="mode === 'language'">
        <div class="section-title"><b>语种点歌</b><span>{{ activeLanguage || '全部' }}</span></div>
        <div class="chips">
          <button class="chip" :class="{ active: activeLanguage === '' }" @click="pickLanguage('')">全部</button>
          <button class="chip" v-for="l in languages" :key="l" :class="{ active: activeLanguage === l }" @click="pickLanguage(l)">{{ l }}</button>
        </div>
      </template>

      <div class="section-title">
        <b>{{ keyword ? '搜索结果' : (activeInitial || activeLanguage || activeArtist ? '筛选结果' : '热门曲库') }}</b>
        <span>{{ songs.length }} 首</span>
      </div>
      <div class="song-list" v-if="songs.length">
        <div class="song-row" v-for="(s, i) in songs" :key="s.id"
          :class="{ playing: currentSong && currentSong.id === s.id }">
          <div class="song-no" :class="{ top: i < 3 }">{{ pad2(i + 1) }}</div>
          <div class="song-main">
            <div class="song-title">{{ s.title }}</div>
            <div class="song-meta">
              <span>{{ artistNames(s) }}</span>
              <span class="tag" v-for="l in s.languages" :key="l">{{ l }}</span>
              <span class="tag gold" v-if="s.media_type === 'video'">MV</span>
              <span>{{ formatDuration(s.duration) }}</span>
            </div>
          </div>
          <div class="song-actions">
            <button class="order-btn" :disabled="isQueued(s.id)" :class="{ ordered: isQueued(s.id) }" @click="orderSong(s)">
              {{ isQueued(s.id) ? '已点' : '点歌' }}
            </button>
          </div>
        </div>
      </div>
      <div class="empty" v-else>暂无歌曲，请先在后台扫描曲库</div>
    </main>

    <!-- 已点列表 -->
    <main class="content" v-if="tab === 'queue'">
      <div class="queue-head">
        <div class="section-title" style="margin:0"><b>已点歌曲</b><span>共 {{ queue.length }} 首</span></div>
        <div class="queue-actions">
          <button @click="clearQueue" style="color:var(--danger)">清空</button>
        </div>
      </div>
      <div class="song-list" v-if="queue.length">
        <div class="song-row" v-for="(it, i) in queue" :key="it.id"
          :class="{ playing: i === 0 && it.prepared, preparing: !it.prepared }">
          <div class="song-no" :class="{ top: i === 0 && it.prepared, preparing: !it.prepared }">
            {{ !it.prepared ? '⋯' : (i === 0 ? '▶' : pad2(i)) }}
          </div>
          <div class="song-main">
            <div class="song-title">{{ it.song ? it.song.title : '歌曲 #' + it.song_id }}</div>
            <div class="song-meta">
              <span>{{ it.song ? artistNames(it.song) : '' }}</span>
              <span class="singer-chip"><img :src="avatarUrl(it.added_by_avatar)" alt="" />{{ singerOf(it) }}</span>
              <span class="prep-tag pending" v-if="!it.prepared">准备中</span>
            </div>
          </div>
          <div class="queue-item-btns">
            <button v-if="i === 0" :disabled="!canSkip" :class="{ disabled: !canSkip }" @click="control('skip')">切歌</button>
            <button v-else @click="playNextItem(it.id)">插队</button>
            <button @click="removeItem(it.id)" style="color:var(--danger)">删除</button>
          </div>
        </div>
      </div>
      <div class="empty" v-else>还没有点歌，快去挑选吧</div>
    </main>

    <!-- 互动按钮列表 -->
    <main class="content" v-if="tab === 'interaction'">
      <div class="subpage-head">
        <button class="subpage-back" @click="switchTab('remote')">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d="M15.4 7.4 14 6l-6 6 6 6 1.4-1.4L10.8 12z"/></svg>
          返回
        </button>
        <b>互动玩法</b><span>点击上屏 · 5秒冷却</span>
      </div>
      <div class="fx-grid list" v-if="interactions.length">
        <button v-for="a in interactions" :key="a.id" class="fx-btn"
          :class="{ cooling: cooldownLeft(a.id) > 0 }"
          :disabled="cooldownLeft(a.id) > 0" @click="triggerInteraction(a)">
          <span class="fx-name">{{ a.name }}</span>
          <span class="fx-sub">{{ a.danmaku }}</span>
          <span class="fx-cd" v-if="cooldownLeft(a.id) > 0">{{ cooldownLeft(a.id) }}s</span>
          <span class="fx-snd" v-else-if="a.audio_path">♪</span>
        </button>
      </div>
      <div class="empty" v-else>暂无互动按钮，可在后台「互动管理」中添加</div>
    </main>

    <!-- 特控按钮列表 -->
    <main class="content" v-if="tab === 'special'">
      <div class="subpage-head">
        <button class="subpage-back" @click="switchTab('remote')">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d="M15.4 7.4 14 6l-6 6 6 6 1.4-1.4L10.8 12z"/></svg>
          返回
        </button>
        <b>特控</b><span>点击执行控制指令</span>
      </div>
      <div class="fx-grid list" v-if="customButtons.length">
        <button v-for="b in customButtons" :key="b.id" class="fx-btn special"
          :class="{ cooling: customCooldownLeft(b.id) > 0 }"
          :disabled="customCooldownLeft(b.id) > 0" @click="triggerCustomButton(b)">
          <span class="fx-name">{{ b.name }}</span>
          <span class="fx-sub">{{ b.cooldown ? '冷却 ' + b.cooldown + ' 秒' : '点击执行 API 指令' }}</span>
          <span class="fx-cd" v-if="customCooldownLeft(b.id) > 0">{{ customCooldownLeft(b.id) }}s</span>
          <span class="fx-snd" v-else-if="b.cooldown">⏱</span>
        </button>
      </div>
      <div class="empty" v-else>暂无特控按钮，可在后台「特控按钮」中添加</div>
    </main>

    <!-- 包厢控制 -->
    <main class="content" v-if="tab === 'remote'">
      <div class="room-header">
        <div class="room-title">包厢控制</div>
        <div class="room-sub">{{ currentSong ? currentSong.title : '当前没有正在播放的曲目' }}</div>
      </div>

      <div class="circle-grid">
        <button class="circle-btn primary" :disabled="adMode" :class="{ disabled: adMode }" @click="control(state.paused || !state.playing ? 'resume' : 'pause')">
          <span class="circle-ico">
            <svg v-if="state.paused || !state.playing" viewBox="0 0 24 24"><path fill="currentColor" d="M8 5v14l11-7z"/></svg>
            <svg v-else viewBox="0 0 24 24"><path fill="currentColor" d="M6 5h4v14H6zm8 0h4v14h-4z"/></svg>
          </span>
          <span class="circle-label">{{ state.paused || !state.playing ? '播放' : '暂停' }}</span>
        </button>
        <button class="circle-btn" :disabled="!canSkip" :class="{ disabled: !canSkip }" @click="control('skip')">
          <span class="circle-ico"><svg viewBox="0 0 24 24"><path fill="currentColor" d="M6 5l9 7-9 7V5zm11 0h2v14h-2z"/></svg></span>
          <span class="circle-label">切歌</span>
        </button>
        <button class="circle-btn" :class="['active', { disabled: adMode }]" :disabled="adMode" @click="toggleRole">
          <span class="circle-ico"><svg viewBox="0 0 24 24"><path fill="currentColor" d="M12 14a3 3 0 0 0 3-3V6a3 3 0 0 0-6 0v5a3 3 0 0 0 3 3zm5-3a5 5 0 0 1-10 0H5a7 7 0 0 0 6 6.92V21h2v-3.08A7 7 0 0 0 19 11h-2z"/></svg></span>
          <span class="circle-label">{{ state.role === 'accompaniment' ? '伴奏' : '原唱' }}</span>
        </button>
        <button class="circle-btn" :disabled="adMode" :class="{ disabled: adMode }" @click="control('seek', 0)">
          <span class="circle-ico"><svg viewBox="0 0 24 24"><path fill="currentColor" d="M12 5V1L7 6l5 5V7a5 5 0 1 1-5 5H4a8 8 0 1 0 8-7z"/></svg></span>
          <span class="circle-label">重唱</span>
        </button>
        <div class="circle-btn volume-split">
          <button class="vol-half vol-down" title="音量减" @click="changeVolume(-0.1)">
            <svg viewBox="0 0 24 24"><path fill="currentColor" d="M3 9v6h4l5 5V4L7 9H3zM15 11h6v2h-6z"/></svg>
          </button>
          <button class="vol-half vol-up" title="音量加" @click="changeVolume(0.1)">
            <svg viewBox="0 0 24 24"><path fill="currentColor" d="M3 9v6h4l5 5V4L7 9H3zM17 8h2v3h2v2h-2v3h-2v-3h-2v-2h2V8z"/></svg>
          </button>
          <span class="vol-split-divider"></span>
          <span class="vol-split-label">音量</span>
        </div>
        <button class="circle-btn" :class="{ active: isMuted }" @click="toggleMute">
          <span class="circle-ico">
            <svg v-if="isMuted" viewBox="0 0 24 24"><path fill="currentColor" d="M3 9v6h4l5 5V4L7 9H3zm13.59 1.41L15.17 12l1.42 1.41-1.41 1.42L13.76 13.4 12.34 14.8l-1.41-1.41 1.41-1.42-1.41-1.41 1.41-1.42 1.42 1.41 1.42-1.41 1.41 1.42z"/></svg>
            <svg v-else viewBox="0 0 24 24"><path fill="currentColor" d="M3 9v6h4l5 5V4L7 9H3zm13.5 3a4.5 4.5 0 0 0-2.5-4.03v8.05A4.5 4.5 0 0 0 16.5 12z"/></svg>
          </span>
          <span class="circle-label">{{ isMuted ? '取消静音' : '静音' }}</span>
        </button>
        <button v-if="interactions.length" class="circle-btn" @click="switchTab('interaction')">
          <span class="circle-ico"><svg viewBox="0 0 24 24"><path fill="currentColor" d="M12 2l2.2 6.2L20.5 10l-6.3 1.8L12 18l-2.2-6.2L3.5 10l6.3-1.8L12 2zm6.5 13l1 2.8 2.8 1-2.8 1-1 2.8-1-2.8-2.8-1 2.8-1 1-2.8z"/></svg></span>
          <span class="circle-label">互动</span>
        </button>
        <button v-if="customButtons.length" class="circle-btn custom" @click="switchTab('special')">
          <span class="circle-ico"><svg viewBox="0 0 24 24"><path fill="currentColor" d="M13 2L4 14h6l-1 8 11-12h-6l1-8z"/></svg></span>
          <span class="circle-label">特控</span>
        </button>
      </div>
      <div class="room-volume">当前音量 {{ volumePercent }}%</div>
    </main>

    <nav class="bottom-nav">
      <button :class="{ active: tab === 'order' }" @click="switchTab('order')">
        <span class="ico">♫</span><span>点歌</span>
      </button>
      <button :class="{ active: tab === 'queue' }" @click="switchTab('queue')">
        <span class="ico">☰</span><span>已点<em v-if="queuedCount" style="font-style:normal"> ({{ queuedCount }})</em></span>
      </button>
      <button :class="{ active: tab === 'remote' || tab === 'interaction' || tab === 'special' }" @click="switchTab('remote')">
        <span class="ico">◉</span><span>包厢控制</span>
      </button>
    </nav>
    </template>

    <!-- 首次进入强制设置 / 已设置后点击顶栏更换 -->
    <div class="profile-mask" :class="{ forced: !profile }" v-if="!profile || showProfileDialog">
      <div class="profile-card">
        <div class="profile-kicker">WELCOME TO HOME KTV</div>
        <div class="profile-title">{{ profile ? '更换点歌身份' : '选个形象，取个昵称' }}</div>
        <div class="profile-sub">你点的歌会带上昵称和形象，大屏上也能看到</div>
        <div class="profile-avatars">
          <button v-for="a in AVATARS" :key="a.id" class="profile-avatar"
            :class="{ active: draftAvatar === a.id }" @click="draftAvatar = a.id">
            <img :src="avatarUrl(a.id)" :alt="a.label" />
            <span>{{ a.label }}</span>
          </button>
        </div>
        <div class="profile-field">
          <input v-model="draftName" maxlength="16" placeholder="输入你的昵称" @keyup.enter="submitProfile" />
        </div>
        <button class="profile-submit" :disabled="!draftName.trim()" @click="submitProfile">{{ profile ? '保存身份' : '开始点歌' }}</button>
        <button class="profile-cancel" v-if="profile" @click="showProfileDialog = false">取消</button>
      </div>
    </div>
  </div>
</template>
