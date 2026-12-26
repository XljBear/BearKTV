<script setup lang="ts">
import { ref, computed, watch, nextTick, onMounted, onUnmounted } from 'vue'
import { get, post, del, wsUrl, formatDuration } from '../shared/api'
import { AVATARS, avatarUrl, loadProfile, saveProfile } from '../shared/profile'
import type { SingerProfile } from '../shared/profile'
import type { Song, Artist, Snapshot, QueueItem, Interaction, CustomButton, WsMessage, OrderHistoryEntry } from '../shared/types'

const PAGE_SIZE = 20
const HOT_LIMIT = 100
const tab = ref<'order' | 'queue' | 'interaction' | 'special' | 'remote'>('order')
const queueView = ref<'current' | 'history'>('current')
const orderHistory = ref<OrderHistoryEntry[]>([])
const orderView = ref<'home' | 'hot' | 'new' | 'artist' | 'search'>('home')
const artistGender = ref<'all' | 'male' | 'female' | 'group' | 'unknown'>('all')
const artistKeyword = ref('')
const activeArtist = ref<number | null>(null)
const activeArtistName = ref('')
const keyword = ref('')
const showMoreFilters = ref(false)
const activeInitial = ref('')
const activeLanguage = ref('')
const songs = ref<Song[]>([])
const artists = ref<Artist[]>([])
const listLoading = ref(false)
const listLoadingMore = ref(false)
const listHasMore = ref(true)
const listTotal = ref(0)
const listPage = ref(0)
let listSeq = 0
let searchTimer: number | null = null
let artistTimer: number | null = null
let artistSeq = 0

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
const genderTabs = [
  { key: 'all', label: '全部' },
  { key: 'male', label: '男歌星' },
  { key: 'female', label: '女歌星' },
  { key: 'group', label: '组合' },
  { key: 'unknown', label: '未分类' }
] as const
const toastMsg = ref('')
let toastTimer: number | null = null
const mHeader = ref<HTMLElement | null>(null)
const headerH = ref(62)
function syncHeaderHeight() {
  nextTick(() => {
    if (mHeader.value) headerH.value = mHeader.value.getBoundingClientRect().height
  })
}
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
  syncHeaderHeight()
  notify('你好，' + profile.value.name + ' ♪')
}

function singerOf(it: QueueItem): string {
  return it.added_by || '手机点歌'
}

function isSelf(it: QueueItem): boolean {
  return !!profile.value && (it.added_by || '') === profile.value.name
}

function isHistorySelf(h: OrderHistoryEntry): boolean {
  return !!profile.value && (h.added_by || '') === profile.value.name
}

const state = computed(() => snapshot.value.state)
const queue = computed(() => snapshot.value.queue)
const currentSong = computed(() => queue.value[0] ? queue.value[0].song : null)
const queuedCount = computed(() => queue.value.length)
const headPrepared = computed(() => queue.value.length > 0 && queue.value[0].prepared)
const canSkip = computed(() => headPrepared.value || queue.value.length === 1)
const adMode = computed(() => !!snapshot.value.ad_mode)
const volumeFloatPercent = ref(0)
const volumeFloatShow = ref(false)
const volumeFloatFade = ref(false)
let volumeFloatTimer: number | null = null
let volumeFadeTimer: number | null = null
function showVolumeFloat(percent: number) {
  volumeFloatPercent.value = percent
  volumeFloatShow.value = true
  volumeFloatFade.value = false
  if (volumeFloatTimer) clearTimeout(volumeFloatTimer)
  if (volumeFadeTimer) clearTimeout(volumeFadeTimer)
  volumeFloatTimer = window.setTimeout(() => {
    volumeFloatFade.value = true
    volumeFadeTimer = window.setTimeout(() => { volumeFloatShow.value = false }, 420)
  }, 1200)
}
const progressPercent = computed(() => {
  const d = state.value.duration || 0
  return d > 0 ? Math.max(0, Math.min(100, Math.round((state.value.progress || 0) / d * 100))) : 0
})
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

// 每次切换页面或子视图都滚回顶部
function scrollTop(): void {
  nextTick(() => {
    window.scrollTo(0, 0)
    document.documentElement.scrollTop = 0
    document.body.scrollTop = 0
  })
}

function isSongListView(): boolean {
  return tab.value === 'order' && (
    orderView.value === 'hot' || orderView.value === 'new' ||
    orderView.value === 'search' || (orderView.value === 'artist' && activeArtist.value !== null)
  )
}

// 与浏览器历史同步：进入子页面压栈，后退键/手势返回上一页而不是直接离开点歌页
interface KtvRoute {
  tab: typeof tab.value
  orderView: typeof orderView.value
  artistId: number | null
  artistName: string
  queueView: typeof queueView.value
}
function currentRoute(): KtvRoute {
  return {
    tab: tab.value,
    orderView: orderView.value,
    artistId: activeArtist.value,
    artistName: activeArtistName.value,
    queueView: queueView.value
  }
}
function sameRoute(a: KtvRoute, b: KtvRoute): boolean {
  return a.tab === b.tab && a.orderView === b.orderView &&
    a.artistId === b.artistId && a.queueView === b.queueView
}
function pushRoute(): void {
  const st = history.state
  const route = currentRoute()
  if (st && st.ktv && sameRoute(st.route, route)) return
  const depth = st && st.ktv ? Number(st.depth || 0) + 1 : 1
  history.pushState({ ktv: true, depth, route }, '', location.href)
}
function applyRoute(r: KtvRoute): void {
  const prevTab = tab.value
  tab.value = r.tab
  orderView.value = r.orderView
  activeArtist.value = r.artistId
  activeArtistName.value = r.artistName
  queueView.value = r.queueView
  keyword.value = ''
  activeInitial.value = ''
  activeLanguage.value = ''
  showMoreFilters.value = false
  if (tab.value === 'queue' && prevTab !== 'queue') loadOrderHistory()
  if (tab.value === 'order') {
    if (isSongListView()) loadSongList(true)
    else if (orderView.value === 'artist' && activeArtist.value === null) {
      artistKeyword.value = ''
      loadArtists()
    }
  }
  scrollTop()
}
function onPopState(e: PopStateEvent): void {
  const st = e.state
  if (st && st.ktv && st.route) applyRoute(st.route as KtvRoute)
}
function goBack(fallback: () => void): void {
  const st = history.state
  if (st && st.ktv && Number(st.depth || 0) > 0) history.back()
  else fallback()
}
function goRemote(): void { goBack(() => switchTab('remote')) }
function goOrder(): void { goBack(() => switchTab('order')) }

function switchTab(t: typeof tab.value): void {
  tab.value = t
  if (t === 'queue') loadOrderHistory()
  if (t === 'order') {
    orderView.value = 'home'
    activeArtist.value = null
    activeArtistName.value = ''
    keyword.value = ''
  }
  pushRoute()
  scrollTop()
}

watch(tab, scrollTop)
watch([tab, orderView], syncHeaderHeight)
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
  const params: string[] = []
  if (artistGender.value !== 'all') params.push('gender=' + artistGender.value)
  if (artistKeyword.value.trim()) params.push('keyword=' + encodeURIComponent(artistKeyword.value.trim()))
  const mySeq = ++artistSeq
  try {
    const res = await get<Artist[]>('/api/artists' + (params.length ? '?' + params.join('&') : ''))
    if (mySeq === artistSeq) artists.value = res || []
  } catch (e: any) { notify(e.message) }
}

function onArtistSearchInput() {
  if (artistTimer) clearTimeout(artistTimer)
  artistTimer = window.setTimeout(() => loadArtists(), 260)
}

function clearArtistSearch() {
  if (artistTimer) clearTimeout(artistTimer)
  artistKeyword.value = ''
  loadArtists()
}

async function loadOrderHistory() {
  try {
    orderHistory.value = await get<OrderHistoryEntry[]>('/api/order-history') || []
  } catch (e: any) { notify(e.message) }
}

function pickQueueView(v: typeof queueView.value) {
  queueView.value = v
  if (v === 'history') loadOrderHistory()
  pushRoute()
  scrollTop()
}

async function loadSongList(reset: boolean) {
  if (reset) {
    songs.value = []
    listPage.value = 0
    listTotal.value = 0
    listHasMore.value = true
    listLoading.value = true
  } else {
    if (listLoading.value || listLoadingMore.value || !listHasMore.value) return
    listLoadingMore.value = true
  }
  const mySeq = ++listSeq
  const params: string[] = ['page=' + (listPage.value + 1), 'page_size=' + PAGE_SIZE]
  if (orderView.value === 'hot') params.push('sort=hot')
  else if (orderView.value === 'new') params.push('sort=new')
  else if (orderView.value === 'artist' && activeArtist.value) params.push('artist_id=' + activeArtist.value)
  else if (orderView.value === 'search') {
    if (keyword.value.trim()) params.push('keyword=' + encodeURIComponent(keyword.value.trim()))
    if (activeInitial.value) params.push('initial=' + encodeURIComponent(activeInitial.value))
    if (activeLanguage.value) params.push('language=' + encodeURIComponent(activeLanguage.value))
  }
  try {
    const res = await get<{ items: Song[]; total: number }>('/api/songs?' + params.join('&'))
    if (mySeq !== listSeq) return
    const items = res.items || []
    songs.value = reset ? items : songs.value.concat(items)
    listTotal.value = orderView.value === 'hot' ? Math.min(res.total || 0, HOT_LIMIT) : (res.total || 0)
    listPage.value = listPage.value + 1
    listHasMore.value = items.length > 0 && songs.value.length < listTotal.value
    nextTick(() => onScroll())
  } catch (e: any) {
    if (mySeq === listSeq) notify(e.message)
  } finally {
    if (mySeq === listSeq) {
      listLoading.value = false
      listLoadingMore.value = false
    }
  }
}

function onScroll(): void {
  if (!isSongListView() || !listHasMore.value || listLoading.value || listLoadingMore.value) return
  const remain = document.documentElement.scrollHeight - (window.scrollY + window.innerHeight)
  if (remain < 180) loadSongList(false)
}

function openView(v: typeof orderView.value) {
  orderView.value = v
  activeArtist.value = null
  activeArtistName.value = ''
  keyword.value = ''
  activeInitial.value = ''
  activeLanguage.value = ''
  showMoreFilters.value = false
  pushRoute()
  scrollTop()
  if (v === 'hot' || v === 'new' || v === 'search') loadSongList(true)
  else if (v === 'artist') { artistKeyword.value = ''; loadArtists() }
}

function openArtistSongs(a: Artist) {
  activeArtist.value = a.id
  activeArtistName.value = a.name
  pushRoute()
  scrollTop()
  loadSongList(true)
}

function goOrderHome() {
  goBack(() => openView('home'))
}

function pickGender(g: typeof artistGender.value) {
  artistGender.value = g
  loadArtists()
  scrollTop()
}

function onSearchInput() {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = window.setTimeout(() => loadSongList(true), 260)
}

function clearSearch() {
  keyword.value = ''
  loadSongList(true)
}

function pickInitial(l: string) {
  activeInitial.value = activeInitial.value === l ? '' : l
  loadSongList(true)
}

function pickLanguage(l: string) {
  activeLanguage.value = activeLanguage.value === l ? '' : l
  loadSongList(true)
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

async function reorderHistory(e: OrderHistoryEntry) {
  if (!profile.value || isQueued(e.song_id)) return
  try {
    snapshot.value = await post<Snapshot>('/api/queue', {
      song_id: e.song_id,
      added_by: profile.value.name,
      added_by_avatar: profile.value.avatar
    })
    notify('✓ 已再点：' + (e.title || ('歌曲 #' + e.song_id)))
  } catch (err: any) { notify(err.message) }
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
    const next = Math.min(1, (lastVolume.value || 0.8) + delta)
    control('volume', next)
    showVolumeFloat(Math.round(next * 100))
    return
  }
  const next = Math.max(0, Math.min(1, state.value.volume + delta))
  if (next > 0) lastVolume.value = next
  control('volume', next)
  showVolumeFloat(Math.round(next * 100))
}

function toggleMute() {
  if (isMuted.value) {
    const next = lastVolume.value || 0.8
    control('volume', next)
    showVolumeFloat(Math.round(next * 100))
  } else {
    if (state.value.volume > 0) lastVolume.value = state.value.volume
    control('volume', 0)
    showVolumeFloat(0)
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
  history.replaceState({ ktv: true, depth: 0, route: currentRoute() }, '', location.href)
  window.addEventListener('popstate', onPopState)
  loadArtists()
  loadState()
  connectWS()
  syncHeaderHeight()
  window.addEventListener('scroll', onScroll, { passive: true })
  window.addEventListener('resize', syncHeaderHeight)
  clockTimer = window.setInterval(() => { nowTs.value = Date.now() }, 250)
})

onUnmounted(() => {
  window.removeEventListener('popstate', onPopState)
  window.removeEventListener('scroll', onScroll)
  window.removeEventListener('resize', syncHeaderHeight)
  if (socket) socket.close()
  if (reconnectTimer) clearTimeout(reconnectTimer)
  if (toastTimer) clearTimeout(toastTimer)
  if (searchTimer) clearTimeout(searchTimer)
  if (artistTimer) clearTimeout(artistTimer)
  if (volumeFloatTimer) clearTimeout(volumeFloatTimer)
  if (volumeFadeTimer) clearTimeout(volumeFadeTimer)
  if (clockTimer) clearInterval(clockTimer)
})
</script>

<template>
  <div class="mobile-app" :style="{ '--m-header-h': headerH + 'px' }">
    <div class="toast" v-if="toastMsg">{{ toastMsg }}</div>
    <div class="volume-float" :class="{ fading: volumeFloatFade }" v-if="volumeFloatShow">
      <div class="vf-ico">
        <svg v-if="volumeFloatPercent === 0" viewBox="0 0 24 24"><path fill="currentColor" d="M3 9v6h4l5 5V4L7 9H3zm13.59 1.41L15.17 12l1.42 1.41-1.41 1.42L13.76 13.4 12.34 14.8l-1.41-1.41 1.41-1.42-1.41-1.41 1.41-1.42 1.42 1.41 1.42-1.41 1.41 1.42z"/></svg>
        <svg v-else viewBox="0 0 24 24"><path fill="currentColor" d="M3 9v6h4l5 5V4L7 9H3zm13.5 3a4.5 4.5 0 0 0-2.5-4.03v8.05A4.5 4.5 0 0 0 16.5 12z"/></svg>
      </div>
      <div class="vf-body">
        <div class="vf-top">
          <span class="vf-value">{{ volumeFloatPercent }}<small>%</small></span>
          <span class="vf-label">{{ volumeFloatPercent === 0 ? '已静音' : '音量' }}</span>
        </div>
        <div class="vf-bar"><span :class="{ muted: volumeFloatPercent === 0 }" :style="{ width: volumeFloatPercent + '%' }"></span></div>
      </div>
    </div>

    <!-- 未设置形象/昵称前，不渲染点歌界面 -->
    <template v-if="profile">
    <header class="m-header" ref="mHeader">
      <div class="brand-row">
        <div class="brand">阿熊 KTV <small>HOME KARAOKE</small></div>
        <button class="profile-chip" @click="openProfile" title="更换形象与昵称">
          <img v-if="profile" :src="avatarUrl(profile.avatar)" :alt="profile.name" />
          <span class="profile-chip-name">{{ profile ? profile.name : '设置身份' }}</span>
        </button>
      </div>
      <div class="search-box" v-if="tab === 'order' && orderView === 'search'">
        <span class="search-ico">⌕</span>
        <input v-model="keyword" @input="onSearchInput" placeholder="搜索歌名 / 歌手 / 拼音首字母" />
        <button class="clear" v-if="keyword" @click="clearSearch">×</button>
      </div>
    </header>

    <!-- 点歌 -->
    <main class="content" v-if="tab === 'order'">
      <!-- 首页：四大点歌入口 -->
      <template v-if="orderView === 'home'">
        <div class="ktv-hero">
          <div class="ktv-kicker">NOW SINGING · 欢唱此刻</div>
          <div class="ktv-title">点歌台</div>
          <div class="ktv-now" v-if="currentSong" @click="switchTab('queue')">
            <span class="eq"><i></i><i></i><i></i></span>
            <span class="ktv-now-label">正在播放</span>
            <span class="ktv-now-song">{{ currentSong.title }}</span>
            <span class="ktv-now-arrow">›</span>
          </div>
          <div class="ktv-now empty" v-else>大屏待机中 · 选首歌开场吧</div>
        </div>

        <div class="ktv-grid">
          <button class="ktv-tile hot" @click="openView('hot')">
            <span class="ktv-tile-glow"></span>
            <span class="ktv-tile-icon">♨</span>
            <span class="ktv-tile-body">
              <span class="ktv-tile-title">热门歌曲</span>
              <span class="ktv-tile-sub">点播排行 TOP 100</span>
            </span>
            <span class="ktv-tile-arrow">›</span>
          </button>
          <button class="ktv-tile new" @click="openView('new')">
            <span class="ktv-tile-glow"></span>
            <span class="ktv-tile-icon">✦</span>
            <span class="ktv-tile-body">
              <span class="ktv-tile-title">新歌速递</span>
              <span class="ktv-tile-sub">最近添加新曲</span>
            </span>
            <span class="ktv-tile-arrow">›</span>
          </button>
          <button class="ktv-tile star" @click="openView('artist')">
            <span class="ktv-tile-glow"></span>
            <span class="ktv-tile-icon">★</span>
            <span class="ktv-tile-body">
              <span class="ktv-tile-title">歌星点歌</span>
              <span class="ktv-tile-sub">男 · 女 · 组合</span>
            </span>
            <span class="ktv-tile-arrow">›</span>
          </button>
          <button class="ktv-tile search" @click="openView('search')">
            <span class="ktv-tile-glow"></span>
            <span class="ktv-tile-icon">⌕</span>
            <span class="ktv-tile-body">
              <span class="ktv-tile-title">歌名搜索</span>
              <span class="ktv-tile-sub">查找全部歌曲</span>
            </span>
            <span class="ktv-tile-arrow">›</span>
          </button>
        </div>

      </template>

      <!-- 子页：歌曲列表（热门 / 新歌 / 搜索 / 某歌手） -->
      <template v-else-if="isSongListView()">
        <div class="subpage-head">
          <button class="subpage-back" @click="goOrderHome">
            <svg viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d="M15.4 7.4 14 6l-6 6 6 6 1.4-1.4L10.8 12z"/></svg>
            返回
          </button>
          <b>{{ orderView === 'hot' ? '热门歌曲' : orderView === 'new' ? '新歌速递' : orderView === 'artist' ? activeArtistName : '全部歌曲' }}</b>
          <span v-if="listTotal">共 {{ listTotal }} 首</span>
        </div>

        <template v-if="orderView === 'search'">
          <div class="chips compact">
            <button class="chip" :class="{ active: !showMoreFilters }" @click="showMoreFilters = false">全部</button>
            <button class="chip" :class="{ active: showMoreFilters }" @click="showMoreFilters = !showMoreFilters">更多筛选</button>
          </div>
          <template v-if="showMoreFilters">
            <div class="chips compact">
              <button class="chip" :class="{ active: activeLanguage === '' }" @click="pickLanguage('')">全部语种</button>
              <button class="chip" v-for="l in languages" :key="l" :class="{ active: activeLanguage === l }" @click="pickLanguage(l)">{{ l }}</button>
            </div>
            <div class="letter-grid">
              <button v-for="l in initials" :key="l" :class="{ active: activeInitial === l }" @click="pickInitial(l)">{{ l }}</button>
            </div>
          </template>
        </template>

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
        <div class="list-end" v-if="!listLoading && songs.length && !listHasMore">后面没有啦</div>
        <div class="list-end" v-else-if="listLoadingMore">加载中...</div>
        <div class="empty" v-else-if="!listLoading && !songs.length">
          {{ orderView === 'search' && (keyword || activeInitial || activeLanguage) ? '没有找到匹配的歌曲' : '暂无歌曲，请先在后台扫描曲库' }}
        </div>
      </template>

      <!-- 子页：歌星点歌（男女组合分类） -->
      <template v-else>
        <div class="subpage-head">
          <button class="subpage-back" @click="goOrderHome">
            <svg viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d="M15.4 7.4 14 6l-6 6 6 6 1.4-1.4L10.8 12z"/></svg>
            返回
          </button>
          <b>歌星点歌</b>
          <span>共 {{ artists.length }} 位</span>
        </div>
        <div class="search-box artist-search">
          <span class="search-ico">⌕</span>
          <input v-model="artistKeyword" @input="onArtistSearchInput" placeholder="搜索歌星 / 拼音首字母" />
          <button class="clear" v-if="artistKeyword" @click="clearArtistSearch">×</button>
        </div>
        <div class="chips compact">
          <button class="chip" v-for="g in genderTabs" :key="g.key"
            :class="{ active: artistGender === g.key }" @click="pickGender(g.key)">{{ g.label }}</button>
        </div>
        <div class="hint" v-if="artistGender === 'unknown'" style="font-size:11px;color:var(--muted);margin:-4px 0 10px">
          未分类歌手可在后台「歌手管理」中设置男 / 女 / 组合
        </div>
        <div class="artist-grid" v-if="artists.length">
          <div class="artist-card" v-for="a in artists" :key="a.id" @click="openArtistSongs(a)">
            <div class="artist-avatar">
              <img v-if="a.photo" :src="a.photo" :alt="a.name" style="width:100%;height:100%;border-radius:50%" />
              <span v-else>{{ avatarText(a.name) }}</span>
            </div>
            <div class="artist-name">{{ a.name }}</div>
            <div class="artist-sub">{{ genderText(a.gender) }} {{ a.song_count || 0 }} 首</div>
          </div>
        </div>
        <div class="empty" v-else>{{ artistKeyword.trim() ? '没有找到匹配的歌星' : '该分类暂无歌手' }}</div>
      </template>
    </main>

    <!-- 已点列表：微信群聊界面 -->
    <main class="content chat-room" v-if="tab === 'queue'">
      <div class="wx-bar">
        <button class="wx-back" @click="goOrder">‹ 点歌</button>
        <div class="wx-bar-title">
          <b>{{ queueView === 'current' ? '包厢点歌群' : '历史记录' }}</b>
          <span>({{ queueView === 'current' ? queue.length : orderHistory.length }})</span>
        </div>
        <span class="wx-bar-spacer"></span>
      </div>
      <div class="wx-switch">
        <button :class="{ active: queueView === 'current' }" @click="pickQueueView('current')">群聊 ({{ queue.length }})</button>
        <button :class="{ active: queueView === 'history' }" @click="pickQueueView('history')">历史记录 ({{ orderHistory.length }})</button>
      </div>
      <div class="wx-chat">
        <div class="wx-system">{{ queueView === 'current' ? '♪ 包厢点歌群 · 点歌消息实时同步' : '以下是本次开机的历史点歌记录' }}</div>
        <template v-if="queueView === 'current'">
          <div class="chat-list" v-if="queue.length">
            <div class="chat-msg" v-for="(it, i) in queue" :key="it.id" :class="{ self: isSelf(it) }">
              <img class="chat-avatar" :src="avatarUrl(it.added_by_avatar)" :alt="singerOf(it)" />
              <div class="chat-col">
                <div class="chat-nick">{{ singerOf(it) }}</div>
                <div class="chat-bubble" :class="{ playing: i === 0 && it.prepared, preparing: !it.prepared }">
                  <div class="chat-song-title">{{ it.song ? it.song.title : '歌曲 #' + it.song_id }}</div>
                  <div class="chat-song-sub">{{ it.song ? artistNames(it.song) : '' }}</div>
                  <div class="chat-voice" :class="{ active: i === 0 && it.prepared }">
                    <span class="cv-ico">
                      <svg viewBox="0 0 24 24"><path fill="currentColor" d="M3 9v6h4l5 5V4L7 9H3zm13.5 3a4.5 4.5 0 0 0-2.5-4.03v8.05A4.5 4.5 0 0 0 16.5 12z"/></svg>
                    </span>
                    <span class="cv-track">
                      <span class="cv-fill" :style="{ width: (i === 0 && it.prepared ? progressPercent : 0) + '%' }"></span>
                    </span>
                    <span class="cv-time">{{ i === 0 && it.prepared ? formatDuration(state.progress) : formatDuration(it.song ? it.song.duration : 0) }}</span>
                  </div>
                  <div class="chat-foot">
                    <span class="chat-tag" v-if="!it.prepared">准备中</span>
                    <span class="chat-tag live" v-else-if="i === 0">♪ 演唱中</span>
                    <span class="chat-tag" v-else>待唱 {{ pad2(i) }}</span>
                    <div class="chat-btns">
                      <button v-if="i === 0" :disabled="!canSkip" :class="{ disabled: !canSkip }" @click="control('skip')">切歌</button>
                      <button v-if="i > 1" @click="playNextItem(it.id)">插队</button>
                      <button v-if="i > 0" class="danger" @click="removeItem(it.id)">删除</button>
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </div>
          <div class="empty" v-else>还没有点歌，快去挑选吧</div>
        </template>
        <template v-else>
          <div class="chat-list" v-if="orderHistory.length">
            <div class="chat-msg" v-for="h in orderHistory" :key="h.song_id" :class="{ self: isHistorySelf(h) }">
              <img class="chat-avatar" :src="avatarUrl(h.added_by_avatar)" :alt="h.added_by || '手机点歌'" />
              <div class="chat-col">
                <div class="chat-nick">{{ h.added_by || '手机点歌' }}</div>
                <div class="chat-bubble">
                  <div class="chat-song-title">{{ h.title || ('歌曲 #' + h.song_id) }}</div>
                  <div class="chat-song-sub">{{ h.artists || '未知歌手' }}</div>
                  <div class="chat-voice history">
                    <span class="cv-ico">
                      <svg viewBox="0 0 24 24"><path fill="currentColor" d="M3 9v6h4l5 5V4L7 9H3zm13.5 3a4.5 4.5 0 0 0-2.5-4.03v8.05A4.5 4.5 0 0 0 16.5 12z"/></svg>
                    </span>
                    <span class="cv-track"><span class="cv-fill" style="width:100%"></span></span>
                    <span class="cv-time">已唱</span>
                  </div>
                  <div class="chat-foot">
                    <span class="chat-tag">{{ h.ordered_at }}</span>
                    <span class="chat-tag" v-if="h.count > 1">点过 {{ h.count }} 次</span>
                    <div class="chat-btns">
                      <button :disabled="isQueued(h.song_id)" :class="{ ordered: isQueued(h.song_id) }" @click="reorderHistory(h)">
                        {{ isQueued(h.song_id) ? '已点' : '再点' }}
                      </button>
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </div>
          <div class="empty" v-else>还没有历史点歌记录</div>
        </template>
      </div>
      <div class="wx-input-bar">
        <button class="wx-plus" @click="switchTab('order')" title="去点歌">＋</button>
        <button class="wx-input" @click="switchTab('order')">点歌请到点歌台…</button>
        <button class="wx-send" @click="switchTab('order')">点歌</button>
      </div>
    </main>

    <!-- 互动按钮列表 -->
    <main class="content" v-if="tab === 'interaction'">
      <div class="subpage-head">
        <button class="subpage-back" @click="goRemote">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d="M15.4 7.4 14 6l-6 6 6 6 1.4-1.4L10.8 12z"/></svg>
          返回
        </button>
        <b>互动指令</b><span>点击上屏</span>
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

    <!-- 现场控制按钮列表 -->
    <main class="content" v-if="tab === 'special'">
      <div class="subpage-head">
        <button class="subpage-back" @click="goRemote">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d="M15.4 7.4 14 6l-6 6 6 6 1.4-1.4L10.8 12z"/></svg>
          返回
        </button>
        <b>现场控制</b>
      </div>
      <div class="fx-grid list" v-if="customButtons.length">
        <button v-for="b in customButtons" :key="b.id" class="fx-btn special"
          :class="{ cooling: customCooldownLeft(b.id) > 0 }"
          :disabled="customCooldownLeft(b.id) > 0" @click="triggerCustomButton(b)">
          <span class="fx-name">{{ b.name }}</span>
        </button>
      </div>
      <div class="empty" v-else>暂无现场控制按钮，可在后台「现场控制」中添加</div>
    </main>

    <!-- 包厢控制 -->
    <main class="content" v-if="tab === 'remote'">
      <div class="room-hero">
        <div class="room-kicker">ROOM CONTROL · 包厢掌控</div>
        <div class="room-hero-top">
          <div class="room-hero-title">包厢控制</div>
          <span class="room-live" :class="{ idle: !state.playing || state.paused }">
            <i v-if="state.playing && !state.paused"></i>{{ !state.playing ? '待机中' : state.paused ? '已暂停' : '演唱中' }}
          </span>
        </div>
        <div class="room-now" v-if="currentSong" @click="switchTab('queue')">
          <span class="eq" v-if="state.playing && !state.paused"><i></i><i></i><i></i></span>
          <img v-if="queue[0] && queue[0].added_by_avatar" class="room-now-avatar"
            :src="avatarUrl(queue[0].added_by_avatar)" alt="" />
          <div class="room-now-info">
            <div class="room-now-title">{{ currentSong.title }}</div>
            <div class="room-now-meta">
              <span>{{ artistNames(currentSong) }}</span>
              <span v-if="queue[0]">· {{ singerOf(queue[0]) }} 点播</span>
            </div>
          </div>
          <span class="room-now-arrow">›</span>
        </div>
        <div class="room-now empty" v-else>大屏待机中 · 点首歌开场吧</div>
        <div class="room-progress" v-if="currentSong">
          <div class="room-progress-bar"><span :style="{ width: progressPercent + '%' }"></span></div>
          <div class="room-progress-time">
            <span>{{ formatDuration(state.progress) }}</span>
            <span>{{ formatDuration(state.duration) }}</span>
          </div>
        </div>
      </div>

      <div class="room-section-title"><span>播放控制</span><small>PLAYBACK</small></div>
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
      </div>

      <div class="room-extras" v-if="interactions.length || customButtons.length">
        <button v-if="interactions.length" class="room-extra" @click="switchTab('interaction')">
          <span class="re-ico">
            <svg viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d="M12 2l1.9 6.1L20 10l-6.1 1.9L12 18l-1.9-6.1L4 10l6.1-1.9L12 2zm6.5 12.5l.8 2.2 2.2.8-2.2.8-.8 2.2-.8-2.2-2.2-.8 2.2-.8.8-2.2z"/></svg>
          </span>
          <span class="re-text">互动指令</span>
        </button>
        <button v-if="customButtons.length" class="room-extra special" @click="switchTab('special')">
          <span class="re-ico">
            <svg viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d="M13 2L4 14h6l-1 8 9-12h-6l1-8z"/></svg>
          </span>
          <span class="re-text">现场控制</span>
        </button>
      </div>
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
