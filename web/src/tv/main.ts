// 电视大屏播放器：无 Vue 运行时、纯 TS 编译为 ES5，兼容老安卓电视浏览器
import hlsUrl from 'hls.js/dist/hls.min.js?url'
import { avatarUrl } from '../shared/profile'

interface PlayData {
  song_id: number
  song_md5: string
  master_url: string
  role: string
  volume: number
  lrc: string
  duration: number
  progress?: number
  paused?: boolean
  title?: string
  artists?: { name: string; photo?: string }[]
  media_type?: string
  bg_video_url?: string
  added_by?: string
  added_by_avatar?: string
}

const video = document.getElementById('tv-video') as HTMLVideoElement
const bgVideo = document.getElementById('tv-bg') as HTMLVideoElement
const coverEl = document.getElementById('tv-cover') as HTMLDivElement
const lyricEl = document.getElementById('tv-lyric') as HTMLDivElement
const lrcStageEl = document.getElementById('tv-lrc-stage') as HTMLDivElement
const lrcViewportEl = document.getElementById('tv-lrc-viewport') as HTMLDivElement
const lrcListEl = document.getElementById('tv-lrc-list') as HTMLDivElement
const qrBox = document.getElementById('tv-qr-box') as HTMLDivElement
const qrImg = document.getElementById('tv-qr') as HTMLImageElement
const tickerEl = document.getElementById('tv-ticker') as HTMLDivElement
const tickerTrack = document.getElementById('tv-ticker-track') as HTMLDivElement
const songCardEl = document.getElementById('tv-song-card') as HTMLDivElement
const songAvatarBox = document.getElementById('tv-song-avatar') as HTMLDivElement
const songMetaEl = document.querySelector('#tv-song-card .tv-song-meta') as HTMLDivElement
const songAvatarImg = document.getElementById('tv-song-avatar-img') as HTMLImageElement
const songAvatarText = document.getElementById('tv-song-avatar-text') as HTMLSpanElement
const songTitleEl = document.getElementById('tv-song-title') as HTMLDivElement
const songArtistEl = document.getElementById('tv-song-artist') as HTMLDivElement
const upcomingEl = document.getElementById('tv-upcoming') as HTMLDivElement
const upcomingTitleEl = document.getElementById('tv-upcoming-title') as HTMLDivElement
const upcomingArtistEl = document.getElementById('tv-upcoming-artist') as HTMLDivElement
const upcomingAvatarBox = document.getElementById('tv-upcoming-avatar') as HTMLDivElement
const upcomingInfoEl = document.querySelector('#tv-upcoming .tv-song-info') as HTMLDivElement
const upcomingAvatarImg = document.getElementById('tv-upcoming-avatar-img') as HTMLImageElement
const upcomingAvatarText = document.getElementById('tv-upcoming-avatar-text') as HTMLSpanElement
const songSingerEl = document.getElementById('tv-song-singer') as HTMLDivElement
const songSingerImg = document.getElementById('tv-song-singer-avatar') as HTMLImageElement
const songSingerName = document.getElementById('tv-song-singer-name') as HTMLElement
const upcomingSingerEl = document.getElementById('tv-upcoming-singer') as HTMLDivElement
const upcomingSingerImg = document.getElementById('tv-upcoming-singer-avatar') as HTMLImageElement
const upcomingSingerName = document.getElementById('tv-upcoming-singer-name') as HTMLElement
const noSongsEl = document.getElementById('tv-no-songs') as HTMLDivElement
const roleToastEl = document.getElementById('tv-role-toast') as HTMLDivElement
const roleToastName = document.getElementById('tv-role-name') as HTMLDivElement
const roleToastKicker = document.getElementById('tv-role-kicker') as HTMLDivElement
const roleIconOriginal = document.getElementById('tv-role-icon-original') as HTMLElement
const roleIconAccompaniment = document.getElementById('tv-role-icon-accompaniment') as HTMLElement
const roleIconMuted = document.getElementById('tv-role-icon-muted') as HTMLElement
const roleIconUnmuted = document.getElementById('tv-role-icon-unmuted') as HTMLElement
const fxAudio = document.getElementById('tv-fx') as HTMLAudioElement
const danmakuLayer = document.getElementById('tv-danmaku-layer') as HTMLDivElement

let hls: any = null
let ws: WebSocket | null = null
let current: PlayData | null = null
let desiredVolume = 0.8
let mutedFallback = false
let lastReport = 0
let reconnectTimer: number | null = null
let pendingPlay: PlayData | null = null
let lrcLines: { time: number; text: string }[] = []
let lrcLineEls: HTMLDivElement[] = []
let lrcMode = false
let lrcActiveIdx = -1
let lastLyricIdx = -1
let adMode = false
let adList: any[] = []
let adIndex = 0
let tickerTimer: number | null = null
let tickerFadeTimer: number | null = null
let tickerAnimEnd: (() => void) | null = null
let tickerBusy = false
let tickerQueue: { text: string; duration: number }[] = []
let danmakuLane = 0
let danmakuChildren: HTMLDivElement[] = []
let lastUpcomingKey = ''
let coverTimer: number | null = null
let roleToastTimer: number | null = null

// 原唱/伴奏、静音/恢复音量等状态切换时中央弹出徽章与扩散光环，2.2 秒后自动淡出
const STATUS_TOASTS: { [key: string]: { name: string; kicker: string } } = {
  original: { name: '原唱模式', kicker: 'ORIGINAL VOCAL · 原唱' },
  accompaniment: { name: '伴奏模式', kicker: 'BACKING TRACK · 伴奏' },
  muted: { name: '已静音', kicker: 'MUTED · 静音' },
  unmuted: { name: '已恢复声音', kicker: 'SOUND ON · 恢复音量' }
}

function hideStatusToast(): void {
  if (roleToastTimer) { clearTimeout(roleToastTimer); roleToastTimer = null }
  if (roleToastEl) { roleToastEl.className = ''; roleToastEl.style.display = 'none' }
}

function showStatusToast(kind: string): void {
  if (!roleToastEl) return
  const cfg = STATUS_TOASTS[kind]
  if (!cfg) return
  hideStatusToast()
  roleToastName.textContent = cfg.name
  roleToastKicker.textContent = cfg.kicker
  const icons: { [key: string]: HTMLElement } = {
    original: roleIconOriginal,
    accompaniment: roleIconAccompaniment,
    muted: roleIconMuted,
    unmuted: roleIconUnmuted
  }
  for (const key in icons) {
    if (icons[key]) icons[key].style.display = key === kind ? 'block' : 'none'
  }
  roleToastEl.className = kind
  roleToastEl.style.display = 'flex'
  void roleToastEl.offsetWidth
  roleToastEl.className = kind + ' in'
  roleToastTimer = window.setTimeout(hideStatusToast, 2400)
}

// 切源加载期间用黑屏盖住旧浏览器自带的播放大按钮，视频真正开始播放或超时后揭开
function hideCover(): void {
  if (coverTimer) { clearTimeout(coverTimer); coverTimer = null }
  if (coverEl) coverEl.style.display = 'none'
}

function showCover(): void {
  if (!coverEl) return
  if (coverTimer) { clearTimeout(coverTimer); coverTimer = null }
  coverEl.style.display = 'block'
  coverTimer = window.setTimeout(hideCover, 1200)
}

// 纯音频背景视频独立循环播放，与主 HLS 音频分离；加载失败时自动隐藏回退静态底色
function stopBgVideo(): void {
  if (!bgVideo) return
  try { bgVideo.pause(); bgVideo.removeAttribute('src'); bgVideo.load() } catch (e) { /* ignore */ }
  bgVideo.style.display = 'none'
}

function playBgVideo(): void {
  if (!bgVideo || bgVideo.style.display === 'none' || !bgVideo.getAttribute('src')) return
  bgVideo.muted = true
  try {
    const p = bgVideo.play()
    if (p && typeof p.catch === 'function') p.catch(function () {})
  } catch (e) { /* ignore */ }
}

function startBgVideo(url: string): void {
  if (!bgVideo || !url) { stopBgVideo(); return }
  stopBgVideo()
  bgVideo.src = url
  bgVideo.muted = true
  bgVideo.volume = 0
  bgVideo.style.display = 'block'
  playBgVideo()
}

if (bgVideo) {
  bgVideo.addEventListener('error', function () { bgVideo.style.display = 'none' })
}

function loadScript(src: string, cb: () => void): void {
  const s = document.createElement('script')
  s.src = src
  s.onload = cb
  s.onerror = cb
  document.head.appendChild(s)
}

function parseLRC(text: string): void {
  lrcLines = []
  lastLyricIdx = -1
  if (!text) return
  const tag = /\[(\d{1,3}):(\d{2}(?:\.\d{1,3})?)\]/g
  const lines = text.split(/\r?\n/)
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i].trim()
    const content = line.replace(tag, '').replace(/\[.*?\]/g, '').trim()
    if (!content) continue
    tag.lastIndex = 0
    let m: RegExpExecArray | null
    while ((m = tag.exec(line)) !== null) {
      const t = parseInt(m[1], 10) * 60 + parseFloat(m[2])
      lrcLines.push({ time: t, text: content })
    }
  }
  lrcLines.sort(function (a, b) { return a.time - b.time })
}

// 纯音频且有 LRC 时进入全屏滚动歌词模式；视频歌曲保持原有单行歌词
function setupLyrics(data: PlayData): void {
  parseLRC(data.lrc || '')
  lrcMode = data.media_type === 'audio' && lrcLines.length > 0
  lrcActiveIdx = -1
  lrcLineEls = []
  if (lrcStageEl) lrcStageEl.style.display = 'none'
  if (lrcListEl) lrcListEl.innerHTML = ''
  if (lyricEl) lyricEl.style.display = 'none'
  if (!lrcMode || !lrcListEl || !lrcStageEl) return
  for (let i = 0; i < lrcLines.length; i++) {
    const el = document.createElement('div')
    el.className = 'tv-lrc-line'
    el.textContent = lrcLines[i].text
    lrcListEl.appendChild(el)
    lrcLineEls.push(el)
  }
  lrcStageEl.style.display = 'block'
  ;(lrcListEl.style as any).webkitTransition = 'none'
  lrcListEl.style.transition = 'none'
  updateLyricMode(true)
  // 恢复平滑滚动动画，避免切歌时从旧位置滑入
  void lrcListEl.offsetWidth
  ;(lrcListEl.style as any).webkitTransition = ''
  lrcListEl.style.transition = ''
}

function updateLyricMode(force: boolean): void {
  if (!lrcMode || !lrcListEl || !lrcViewportEl || !lrcLineEls.length) return
  const t = video.currentTime || 0
  let idx = -1
  for (let i = 0; i < lrcLines.length; i++) {
    if (lrcLines[i].time <= t) idx = i
    else break
  }
  if (idx === lrcActiveIdx && !force) return
  lrcActiveIdx = idx
  for (let j = 0; j < lrcLineEls.length; j++) {
    let cls = 'tv-lrc-line'
    if (j === idx) cls += ' active'
    else if (j === idx - 1 || j === idx + 1) cls += ' near'
    lrcLineEls[j].className = cls
  }
  const target = idx >= 0 ? lrcLineEls[idx] : lrcLineEls[0]
  if (target) {
    const h = lrcViewportEl.clientHeight || window.innerHeight || 1080
    const y = Math.round(h / 2 - (target.offsetTop + target.offsetHeight / 2))
    ;(lrcListEl.style as any).webkitTransform = 'translateY(' + y + 'px)'
    lrcListEl.style.transform = 'translateY(' + y + 'px)'
  }
}

function updateLyric(): void {
  if (lrcMode) { updateLyricMode(false); return }
  if (!lrcLines.length || !lyricEl) return
  const t = video.currentTime || 0
  let idx = -1
  for (let i = 0; i < lrcLines.length; i++) {
    if (lrcLines[i].time <= t) idx = i
    else break
  }
  if (idx !== lastLyricIdx) {
    lastLyricIdx = idx
    lyricEl.style.display = idx >= 0 ? 'block' : 'none'
    lyricEl.textContent = idx >= 0 ? lrcLines[idx].text : ''
  }
}

// 大屏按自身实际视频进度主动请求下一首预告，避免时长偏差或状态节流导致漏发
function checkUpcomingRequest(): void {
  if (adMode || !current || !ws || ws.readyState !== 1) return
  if (video.paused || video.ended || !isFinite(video.duration) || video.duration <= 0) return
  const progress = isFinite(video.currentTime) ? video.currentTime : 0
  const remain = video.duration - progress
  if (remain <= 0 || remain > 22) return
  if (lastUpcomingKey === current.song_md5) return
  lastUpcomingKey = current.song_md5
  try {
    ws.send(JSON.stringify({
      type: 'upcoming_request',
      payload: { song_md5: current.song_md5, progress: progress, duration: video.duration }
    }))
  } catch (e) { /* ignore */ }
}

function currentRole(): string {
  if (!hls || !hls.audioTracks || hls.audioTracks.length < 2) {
    return current ? current.role : 'original'
  }
  return hls.audioTrack === 1 ? 'accompaniment' : 'original'
}

function report(force: boolean): void {
  const now = Date.now()
  if (!force && now - lastReport < 900) return
  lastReport = now
  if (!ws || ws.readyState !== 1) return
  try {
    ws.send(JSON.stringify({
      type: 'state',
      payload: {
        ad: adMode,
        playing: !video.paused && !video.ended,
        paused: video.paused && !video.ended,
        ended: video.ended,
        progress: isFinite(video.currentTime) ? video.currentTime : 0,
        duration: isFinite(video.duration) ? video.duration : (current ? current.duration : 0),
        volume: video.volume,
        track_index: adMode ? 0 : (hls && hls.audioTracks && hls.audioTracks.length > 1 ? hls.audioTrack : (current && current.role === 'accompaniment' ? 1 : 0)),
        role: adMode ? 'original' : currentRole(),
        song_id: adMode ? 0 : (current ? current.song_id : 0),
        song_md5: adMode ? '' : (current ? current.song_md5 : '')
      }
    }))
  } catch (e) { /* ignore */ }
}

// 音轨切换走 HLS alternate audio（hls.audioTrack）：视频流不重载，画面无缝衔接
function setRole(role: string): void {
  if (!current) return
  current.role = role
  const idx = role === 'accompaniment' ? 1 : 0
  if (hls && hls.audioTracks && hls.audioTracks.length > idx) {
    try { hls.audioTrack = idx } catch (e) { /* ignore */ }
  }
  report(true)
}

function tryPlay(): void {
  const p = video.play()
  if (p && typeof p.catch === 'function') {
    p.catch(function () {
      // 浏览器禁止带声音自动播放时先静音播放，等待任意按键/点击恢复音量
      mutedFallback = true
      video.muted = true
      const p2 = video.play()
      if (p2 && typeof p2.catch === 'function') p2.catch(function () {})
    })
  }
}

let songCardTimer: number | null = null
let songCardHideTimer: number | null = null
let upcomingTimer: number | null = null
let upcomingHideTimer: number | null = null
let noSongsTimer: number | null = null
let noSongsHideTimer: number | null = null

function hideUpcoming(): void {
  if (upcomingTimer) { clearTimeout(upcomingTimer); upcomingTimer = null }
  if (upcomingHideTimer) { clearTimeout(upcomingHideTimer); upcomingHideTimer = null }
  if (upcomingEl) { upcomingEl.className = ''; upcomingEl.style.display = 'none' }
}

function hideNoSongs(): void {
  if (noSongsTimer) { clearTimeout(noSongsTimer); noSongsTimer = null }
  if (noSongsHideTimer) { clearTimeout(noSongsHideTimer); noSongsHideTimer = null }
  if (noSongsEl) { noSongsEl.className = ''; noSongsEl.style.display = 'none' }
}

function showNoSongs(): void {
  if (!noSongsEl) return
  hideNoSongs()
  hideUpcoming()
  noSongsEl.style.display = 'block'
  void noSongsEl.offsetWidth
  noSongsEl.className = 'in'
  noSongsTimer = window.setTimeout(function () {
    noSongsTimer = null
    noSongsEl.className = 'out'
    noSongsHideTimer = window.setTimeout(hideNoSongs, 600)
  }, 5000)
}

// 节目卡中展示点歌人形象与昵称（由手机端提供，服务端不做认证）
function setSinger(box: HTMLDivElement, img: HTMLImageElement, nameEl: HTMLElement,
  name: string, avatar: string): void {
  if (!box || !nameEl) return
  const text = name ? String(name) : ''
  if (!text) {
    box.style.display = 'none'
    return
  }
  nameEl.textContent = text
  if (img) {
    if (avatar) {
      img.src = avatarUrl(avatar)
      img.style.display = 'block'
    } else {
      img.style.display = 'none'
    }
  }
  box.style.display = 'inline-flex'
}

// 艺人头像：仅在配置了头像且图片加载成功时显示圆圈，否则隐藏整个头像位并去掉文字左侧留白
function setArtistAvatar(box: HTMLDivElement, info: HTMLDivElement, img: HTMLImageElement,
  text: HTMLElement, photo: string): void {
  if (!box) return
  function hide(): void {
    box.style.display = 'none'
    if (info) info.style.marginLeft = '0'
  }
  function show(): void {
    if (img.getAttribute('src') !== photo) return
    box.style.display = ''
    if (info) info.style.marginLeft = ''
    img.style.display = 'block'
    text.style.display = 'none'
  }
  if (!photo) {
    hide()
    return
  }
  if (img.getAttribute('src') === photo) {
    if (img.style.display === 'block') show()
    return
  }
  box.style.display = ''
  if (info) info.style.marginLeft = ''
  img.style.display = 'none'
  text.style.display = 'block'
  img.onload = show
  img.onerror = function () {
    if (img.getAttribute('src') === photo) hide()
  }
  img.src = photo
}

// 一首歌快结束时右上角预告下一首；无下一首则显示「没有更多已点歌曲」提醒
function showUpcoming(payload: any): void {
  if (!upcomingEl) return
  if (!payload || !payload.has_next) { showNoSongs(); return }
  hideUpcoming()
  hideNoSongs()
  upcomingTitleEl.textContent = payload.title || ''
  const artists = payload.artists || []
  const names: string[] = []
  let photo = ''
  for (let i = 0; i < artists.length; i++) {
    if (artists[i].name) names.push(artists[i].name)
    if (!photo && artists[i].photo) photo = artists[i].photo || ''
  }
  upcomingArtistEl.textContent = names.length ? names.join(' / ') : '未知歌手'
  setArtistAvatar(upcomingAvatarBox, upcomingInfoEl, upcomingAvatarImg, upcomingAvatarText, photo)
  setSinger(upcomingSingerEl, upcomingSingerImg, upcomingSingerName, payload.added_by || '', payload.added_by_avatar || '')
  upcomingEl.style.display = 'flex'
  void upcomingEl.offsetWidth
  upcomingEl.className = 'in'
  upcomingTimer = window.setTimeout(function () {
    upcomingTimer = null
    upcomingEl.className = 'out'
    upcomingHideTimer = window.setTimeout(hideUpcoming, 600)
  }, 12000)
}

function hideSongCardDone(): void {
  if (!songCardEl) return
  songCardEl.className = ''
  songCardEl.style.display = 'none'
  songCardHideTimer = null
}

// 切歌时左下角上屏歌名、艺人头像与信息，5 秒后滑出淡出
function showSongCard(data: PlayData): void {
  if (!songCardEl || !data.title) return
  if (songCardTimer) { clearTimeout(songCardTimer); songCardTimer = null }
  if (songCardHideTimer) { clearTimeout(songCardHideTimer); songCardHideTimer = null }
  songTitleEl.textContent = data.title
  const artists = data.artists || []
  const names: string[] = []
  let photo = ''
  for (let i = 0; i < artists.length; i++) {
    if (artists[i].name) names.push(artists[i].name)
    if (!photo && artists[i].photo) photo = artists[i].photo || ''
  }
  songArtistEl.textContent = names.length ? names.join(' / ') : '未知歌手'
  setArtistAvatar(songAvatarBox, songMetaEl, songAvatarImg, songAvatarText, photo)
  setSinger(songSingerEl, songSingerImg, songSingerName, data.added_by || '', data.added_by_avatar || '')
  songCardEl.className = ''
  songCardEl.style.display = 'flex'
  void songCardEl.offsetWidth
  songCardEl.className = 'in'
  songCardTimer = window.setTimeout(function () {
    songCardTimer = null
    songCardEl.className = 'out'
    songCardHideTimer = window.setTimeout(hideSongCardDone, 650)
  }, 5000)
}

let fullscreenRequested = false
function attachFullscreenGesture(): void {
  // 浏览器不允许网页主动申请自动播放授权；通过首次任意按键/点击激活用户手势，
  // 解除静音并尝试重新有声播放，同时请求全屏（仅请求一次，播放激活监听持续保留）
  const unlock = function () {
    if (mutedFallback) {
      mutedFallback = false
      video.muted = false
      video.volume = desiredVolume
      if (fxAudio) { fxAudio.muted = desiredVolume <= 0; fxAudio.volume = desiredVolume }
    }
    const ctx = ensureAudioContext()
    if (ctx && ctx.state === 'suspended' && typeof ctx.resume === 'function') {
      try {
        const r = ctx.resume()
        if (r && typeof r.catch === 'function') r.catch(function () {})
      } catch (e) { /* ignore */ }
    }
    if (!fullscreenRequested) {
      fullscreenRequested = true
      const el = document.documentElement as any
      if (!document.fullscreenElement && el.requestFullscreen) {
        el.requestFullscreen().catch(function () {})
      } else if (el.webkitRequestFullscreen) {
        try { el.webkitRequestFullscreen() } catch (e) { /* ignore */ }
      }
    }
    if (video.paused) tryPlay()
    playBgVideo()
    report(true)
  }
  document.addEventListener('keydown', unlock)
  document.addEventListener('pointerdown', unlock)
  video.addEventListener('pointerdown', unlock)
}

// 进入大屏时按服务端进度跳转，并保持暂停/播放状态一致
// 老电视浏览器 hls.js 不一定触发 loadedmetadata（或已提前触发），多渠道触发并加兜底确保一定会调用播放
function applySync(data: PlayData): void {
  var target = typeof data.progress === 'number' && data.progress > 0 ? data.progress : 0
  var done = false
  var events = ['loadedmetadata', 'durationchange', 'canplay']
  var fallbackTimer: number | null = null
  var seekAndPlay = function () {
    if (done) return
    done = true
    for (var i = 0; i < events.length; i++) video.removeEventListener(events[i], seekAndPlay)
    if (fallbackTimer !== null) { clearTimeout(fallbackTimer); fallbackTimer = null }
    if (target > 0 && isFinite(video.duration) && video.duration > 0) {
      try { video.currentTime = Math.min(target, Math.max(0, video.duration - 0.2)) } catch (e) { /* ignore */ }
    }
    if (data.paused) {
      video.pause()
      if (bgVideo) bgVideo.pause()
    } else {
      tryPlay()
      playBgVideo()
    }
    report(true)
  }
  for (var j = 0; j < events.length; j++) video.addEventListener(events[j], seekAndPlay)
  fallbackTimer = window.setTimeout(seekAndPlay, 1500)
  if (video.readyState >= 1) seekAndPlay()
}

function play(data: PlayData, isAd?: boolean): void {
  if (!data || !data.master_url) return
  adMode = !!isAd
  current = data
  hideUpcoming()
  hideNoSongs()
  hideStatusToast()
  lastUpcomingKey = ''
  try {
    video.controls = false
    video.removeAttribute('poster')
  } catch (e) { /* ignore */ }
  showCover()
  if (!isAd && data.bg_video_url) startBgVideo(data.bg_video_url)
  else stopBgVideo()
  if (!isAd) showSongCard(data)
  desiredVolume = typeof data.volume === 'number' ? data.volume : 0.8
  video.volume = desiredVolume
  video.muted = false
  mutedFallback = false
  setupLyrics(data)

  if (hls) {
    hls.destroy()
    hls = null
  }
  const HlsCtor = window.Hls
  if (HlsCtor && HlsCtor.isSupported()) {
    hls = new HlsCtor({
      enableWorker: false, // 老安卓电视 WebView 中 worker 兼容性差
      lowLatencyMode: false,
      maxBufferLength: 30,
      backBufferLength: 10
    })
    hls.on(HlsCtor.Events.MANIFEST_PARSED, function () {
      const idx = data.role === 'accompaniment' ? 1 : 0
      if (hls.audioTracks && hls.audioTracks.length > idx) {
        hls.audioTrack = idx
      }
      applySync(data)
    })
    hls.on(HlsCtor.Events.AUDIO_TRACK_SWITCHED, function () { report(true) })
    hls.on(HlsCtor.Events.ERROR, function (_evt: any, info: any) {
      if (info && info.fatal) {
        if (info.type === 'mediaError' && hls.recoverMediaError) hls.recoverMediaError()
        else if (current) play(current, adMode)
      }
    })
    hls.loadSource(data.master_url)
    hls.attachMedia(video)
  } else if (video.canPlayType('application/vnd.apple.mpegurl')) {
    video.src = data.master_url
    const once = function () {
      video.removeEventListener('loadedmetadata', once)
      applySync(data)
    }
    video.addEventListener('loadedmetadata', once)
  } else {
    // 不支持 MSE 的老浏览器：直接使用服务端原始文件（若可用）
    video.src = data.master_url
    applySync(data)
  }
}

function playAdAt(i: number): void {
  if (!adList.length) {
    adMode = false
    return
  }
  adIndex = ((i % adList.length) + adList.length) % adList.length
  const ad = adList[adIndex]
  play({
    song_id: 0,
    song_md5: ad.md5,
    master_url: ad.master_url,
    role: 'original',
    volume: desiredVolume,
    lrc: '',
    duration: ad.duration || 0,
    progress: 0,
    paused: false
  }, true)
}

function playAds(list: any[]): void {
  adList = list || []
  if (!adList.length) {
    adMode = false
    handleCommand('stop', null)
    return
  }
  playAdAt(0)
}

function handleCommand(action: string, value: any): void {
  switch (action) {
    case 'pause':
      if (adMode) break
      video.pause()
      if (bgVideo) bgVideo.pause()
      report(true)
      break
    case 'resume':
      if (adMode) break
      tryPlay()
      playBgVideo()
      report(true)
      break
    case 'toggle_play':
      if (adMode) break
      if (video.paused) { tryPlay(); playBgVideo() }
      else { video.pause(); if (bgVideo) bgVideo.pause() }
      report(true)
      break
    case 'skip':
      if (adMode) {
        playAdAt(adIndex + 1)
        return
      }
      break
    case 'volume': {
      const wasMuted = desiredVolume <= 0
      desiredVolume = Math.max(0, Math.min(1, Number(value) || 0))
      const nowMuted = desiredVolume <= 0
      video.volume = desiredVolume
      video.muted = nowMuted
      if (fxAudio) { fxAudio.volume = desiredVolume; fxAudio.muted = nowMuted }
      if (mutedFallback && desiredVolume > 0) { mutedFallback = false; video.muted = false }
      if (wasMuted !== nowMuted) showStatusToast(nowMuted ? 'muted' : 'unmuted')
      report(true)
      break
    }
    case 'mute': {
      const wasMuted = desiredVolume <= 0
      const nowMuted = !!value
      if (nowMuted) {
        desiredVolume = 0
        video.muted = true
        if (fxAudio) fxAudio.muted = true
      } else {
        if (desiredVolume <= 0) desiredVolume = 0.8
        video.muted = false
        if (fxAudio) fxAudio.muted = false
        video.volume = desiredVolume
        if (fxAudio) fxAudio.volume = desiredVolume
      }
      if (wasMuted !== nowMuted) showStatusToast(nowMuted ? 'muted' : 'unmuted')
      report(true)
      break
    }
    case 'role': {
      if (adMode) break
      const nextRole = value === 'accompaniment' ? 'accompaniment' : 'original'
      if (current && current.role !== nextRole) showStatusToast(nextRole)
      setRole(nextRole)
      break
    }
    case 'seek':
      if (adMode) break
      video.currentTime = Number(value) || 0
      report(true)
      break
    case 'stop':
      adMode = false
      adList = []
      hideCover()
      hideStatusToast()
      lrcMode = false
      if (lrcStageEl) lrcStageEl.style.display = 'none'
      stopBgVideo()
      video.pause()
      video.removeAttribute('src')
      video.load()
      if (hls) { hls.destroy(); hls = null }
      current = null
      report(true)
      break
    case 'bg_video':
      // 后台变更背景素材时即时切换，不重载当前音频
      if (value) startBgVideo(String(value))
      else stopBgVideo()
      break
    default:
      break
  }
}

// 顶部 KTV 滚动广告条：文字完整滚出屏幕后淡出，新内容排队等待当前条播完
function clearTickerListeners(): void {
  if (tickerAnimEnd && tickerTrack) {
    tickerTrack.removeEventListener('animationend', tickerAnimEnd)
    tickerTrack.removeEventListener('webkitAnimationEnd', tickerAnimEnd)
    tickerAnimEnd = null
  }
  if (tickerTimer) { clearTimeout(tickerTimer); tickerTimer = null }
}

function fadeOutTicker(done: () => void): void {
  if (!tickerEl || !tickerTrack) { done(); return }
  if (tickerFadeTimer) { clearTimeout(tickerFadeTimer); tickerFadeTimer = null }
  tickerEl.className = '' // 触发 0.6s 淡出，此时文字已完全滚出屏幕
  tickerFadeTimer = window.setTimeout(function () {
    tickerEl.style.display = 'none'
    tickerTrack.className = ''
    tickerTrack.textContent = ''
    tickerFadeTimer = null
    done()
  }, 700)
}

function pumpTicker(): void {
  // 画面已无滚动条时释放卡住的忙碌状态，避免新推送白等
  if (tickerBusy && tickerEl && tickerEl.style.display === 'none') tickerBusy = false
  if (tickerBusy || tickerQueue.length === 0) return
  const next = tickerQueue.shift()
  if (!next) return
  tickerBusy = true
  showTicker(next.text, next.duration, function () {
    tickerBusy = false
    pumpTicker()
  })
}

function enqueueTicker(text: string, duration: number): void {
  if (!text) return
  if (tickerQueue.length >= 20) tickerQueue.shift() // 防止极端堆积
  tickerQueue.push({ text: text, duration: duration })
  pumpTicker()
}

function showTicker(text: string, duration: number, done: () => void): void {
  if (!tickerEl || !tickerTrack) { done(); return }
  clearTickerListeners()
  if (tickerFadeTimer) { clearTimeout(tickerFadeTimer); tickerFadeTimer = null }
  const baseDur = Math.max(10, Math.min(180, Number(duration) || 30))
  tickerEl.className = ''
  tickerTrack.className = ''
  tickerTrack.textContent = text
  tickerEl.style.display = 'block'
  // 按「距离 / 时间」换算时长，保证长短字幕滚动速度一致（后台时长决定基准速度）
  const viewport = window.innerWidth || document.documentElement.clientWidth || 1920
  const textWidth = tickerTrack.offsetWidth || 600
  const speed = (viewport + 1200) / baseDur
  const sec = Math.max(8, Math.min(180, (viewport + textWidth) / speed))
  ;(tickerTrack.style as any).webkitAnimationDuration = sec + 's'
  tickerTrack.style.animationDuration = sec + 's'
  void tickerEl.offsetWidth
  void tickerTrack.offsetWidth
  tickerEl.className = 'show'   // 淡入
  tickerTrack.className = 'run' // 从屏幕右侧外滚到完全离开左侧

  let finished = false
  const onEnd = function () {
    if (finished) return
    finished = true
    clearTickerListeners()
    fadeOutTicker(done)
  }
  tickerAnimEnd = onEnd
  tickerTrack.addEventListener('animationend', onEnd)
  tickerTrack.addEventListener('webkitAnimationEnd', onEnd)
  // 老电视 WebView 未触发 animationend 时的兜底，留足动画时间
  tickerTimer = window.setTimeout(onEnd, sec * 1000 + 2000)
}

// 互动弹幕与音效：不重载 MV，多条弹幕自动分 4 轨飘过
function removeDanmaku(el: HTMLDivElement): void {
  let finished = false
  const cleanup = function () {
    if (finished) return
    finished = true
    el.removeEventListener('animationend', cleanup)
    el.removeEventListener('webkitAnimationEnd', cleanup)
    if (el.parentNode) el.parentNode.removeChild(el)
    const idx = danmakuChildren.indexOf(el)
    if (idx >= 0) danmakuChildren.splice(idx, 1)
  }
  el.addEventListener('animationend', cleanup)
  el.addEventListener('webkitAnimationEnd', cleanup)
  window.setTimeout(cleanup, 11000)
}

function showDanmaku(payload: any): void {
  if (!danmakuLayer || !payload) return
  const name = payload.added_by ? String(payload.added_by) : '歌友'
  const msg = payload.danmaku ? String(payload.danmaku) : ''
  if (!msg) return
  while (danmakuChildren.length >= 12) {
    const old = danmakuChildren.shift()
    if (old && old.parentNode) old.parentNode.removeChild(old)
  }
  const el = document.createElement('div')
  el.className = 'tv-danmaku'
  const avatar = payload.added_by_avatar ? String(payload.added_by_avatar) : ''
  if (avatar) {
    const img = document.createElement('img')
    img.src = avatarUrl(avatar)
    img.alt = ''
    img.style.display = 'block'
    el.appendChild(img)
  }
  const who = document.createElement('span')
  who.className = 'who'
  who.textContent = name + '：'
  const text = document.createElement('span')
  text.className = 'msg'
  text.textContent = msg
  el.appendChild(who)
  el.appendChild(text)
  const lane = danmakuLane % 4
  danmakuLane++
  el.style.top = (lane * 25) + '%'
  ;(el.style as any).webkitAnimationDuration = '9s'
  el.style.animationDuration = '9s'
  danmakuLayer.appendChild(el)
  danmakuChildren.push(el)
  void el.offsetWidth
  el.className = 'tv-danmaku run'
  removeDanmaku(el)
}

// 老浏览器 <audio> 受自动播放/多媒体实例限制时，用 Web Audio 解码播放兜底
let audioCtx: any = null
function ensureAudioContext(): any {
  if (audioCtx) return audioCtx
  const Ctor = (window as any).AudioContext || (window as any).webkitAudioContext
  if (!Ctor) return null
  try { audioCtx = new Ctor() } catch (e) { audioCtx = null }
  return audioCtx
}

function playFxViaWebAudio(url: string): void {
  const ctx = ensureAudioContext()
  if (!ctx) return
  if (ctx.state === 'suspended' && typeof ctx.resume === 'function') {
    try {
      const r = ctx.resume()
      if (r && typeof r.catch === 'function') r.catch(function () {})
    } catch (e) { /* ignore */ }
  }
  try {
    const xhr = new XMLHttpRequest()
    xhr.open('GET', url, true)
    xhr.responseType = 'arraybuffer'
    xhr.onload = function () {
      if (!xhr.response) return
      const start = function (buf: any) {
        try {
          const src = ctx.createBufferSource()
          src.buffer = buf
          const gain = ctx.createGain()
          gain.gain.value = desiredVolume <= 0 ? 0 : desiredVolume
          src.connect(gain)
          gain.connect(ctx.destination)
          src.start(0)
        } catch (e) { /* ignore */ }
      }
      try {
        const ret = ctx.decodeAudioData(xhr.response, start, function () {})
        if (ret && typeof ret.then === 'function') ret.then(start, function () {})
      } catch (e) { /* ignore */ }
    }
    xhr.send()
  } catch (e) { /* ignore */ }
}

function playInteraction(payload: any): void {
  showDanmaku(payload)
  const url = payload && payload.audio_url ? String(payload.audio_url) : ''
  if (!fxAudio || !url) return
  try {
    fxAudio.pause()
    fxAudio.src = url
    fxAudio.volume = desiredVolume
    fxAudio.muted = desiredVolume <= 0 || mutedFallback
    // 老 WebKit 在 readyState=0 时设置 currentTime 会抛错，导致后续 play() 不执行
    if (typeof fxAudio.load === 'function') fxAudio.load()
    const p = fxAudio.play()
    if (p && typeof p.catch === 'function') {
      p.catch(function () { playFxViaWebAudio(url) })
    } else {
      // 老浏览器 play() 不返回 Promise：延迟检测是否真的出声，未播则走 Web Audio 兜底
      window.setTimeout(function () {
        if (fxAudio.paused) playFxViaWebAudio(url)
      }, 350)
    }
  } catch (e) {
    playFxViaWebAudio(url)
  }
}

function connect(): void {
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
  ws = new WebSocket(proto + '//' + location.host + '/api/ws?role=tv')
  ws.onopen = function () {
    report(true)
    if (pendingPlay) {
      const p = pendingPlay
      pendingPlay = null
      play(p)
    }
  }
  ws.onmessage = function (evt) {
    try {
      const msg = JSON.parse(evt.data)
      if (msg.type === 'play') {
        if (ws && ws.readyState === 1) play(msg.payload)
        else pendingPlay = msg.payload
      } else if (msg.type === 'play_ads') {
        if (ws && ws.readyState === 1) playAds(msg.payload && msg.payload.ads ? msg.payload.ads : [])
      } else if (msg.type === 'ticker_ad' && msg.payload) {
        enqueueTicker(msg.payload.text || '', Number(msg.payload.duration) || 30)
      } else if (msg.type === 'upcoming' && msg.payload) {
        showUpcoming(msg.payload)
      } else if (msg.type === 'interaction' && msg.payload) {
        playInteraction(msg.payload)
      } else if (msg.type === 'command' && msg.payload) {
        handleCommand(msg.payload.action, msg.payload.value)
      }
    } catch (e) { /* ignore */ }
  }
  ws.onclose = function () {
    if (reconnectTimer) clearTimeout(reconnectTimer)
    reconnectTimer = window.setTimeout(connect, 3000)
  }
  ws.onerror = function () { /* onclose handles reconnect */ }
}

video.addEventListener('timeupdate', function () {
  updateLyric(); report(false); checkUpcomingRequest()
  if (coverEl && coverEl.style.display !== 'none' && video.currentTime > 0.1) hideCover()
})
video.addEventListener('play', function () { hideCover(); playBgVideo(); report(true) })
video.addEventListener('playing', function () { hideCover(); playBgVideo() })
video.addEventListener('pause', function () { report(true) })
video.addEventListener('ended', function () {
  if (adMode) {
    playAdAt(adIndex + 1)
    return
  }
  report(true)
})
video.addEventListener('volumechange', function () { report(true) })
video.addEventListener('loadedmetadata', function () { report(true) })
setInterval(function () { report(false); checkUpcomingRequest() }, 1000)
attachFullscreenGesture()

// 右上角展示扫码点歌二维码（由服务端按局域网地址生成）
function loadQR(): void {
  if (!qrImg || !qrBox) return
  qrImg.onload = function () { qrBox.style.display = 'block' }
  qrImg.onerror = function () { qrBox.style.display = 'none' }
  qrImg.src = '/api/qrcode'
}

loadQR()
loadScript(hlsUrl, function () {
  connect()
})
