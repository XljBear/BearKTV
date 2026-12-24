<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { get, post, getToken, setToken } from '../shared/api'
import SongsPanel from './components/SongsPanel.vue'
import ArtistsPanel from './components/ArtistsPanel.vue'
import ScanPanel from './components/ScanPanel.vue'
import AdsPanel from './components/AdsPanel.vue'
import BgVideosPanel from './components/BgVideosPanel.vue'
import TickerAdsPanel from './components/TickerAdsPanel.vue'
import InteractionsPanel from './components/InteractionsPanel.vue'
import WebhooksPanel from './components/WebhooksPanel.vue'
import CustomButtonsPanel from './components/CustomButtonsPanel.vue'
import SettingsPanel from './components/SettingsPanel.vue'

const authed = ref(false)
const username = ref('')
const password = ref('')
const err = ref('')
const loading = ref(false)
const page = ref<'songs' | 'artists' | 'scan' | 'ads' | 'bgvideos' | 'ticker' | 'interaction' | 'custom' | 'webhooks' | 'settings'>('songs')
const toastMsg = ref('')
let toastTimer: number | null = null

function notify(msg: string) {
  toastMsg.value = msg
  if (toastTimer) clearTimeout(toastTimer)
  toastTimer = window.setTimeout(() => { toastMsg.value = '' }, 2500)
}

async function login() {
  err.value = ''
  loading.value = true
  try {
    const res = await post<{ token: string; username: string }>('/api/auth/login', {
      username: username.value.trim(), password: password.value
    })
    setToken(res.token)
    authed.value = true
  } catch (e: any) { err.value = e.message } finally { loading.value = false }
}

function logout() {
  setToken('')
  authed.value = false
  password.value = ''
}

onMounted(async () => {
  if (getToken()) {
    try {
      await get('/api/auth/me')
      authed.value = true
    } catch (e) { setToken('') }
  }
})
</script>

<template>
  <div class="toast" v-if="toastMsg">{{ toastMsg }}</div>

  <div class="login-wrap" v-if="!authed">
    <div class="login-card">
      <h1>阿熊 KTV 后台</h1>
      <p>曲库管理 · 歌手信息 · 扫描与音轨设置</p>
      <div class="field">
        <label>账号</label>
        <input v-model="username" placeholder="admin" @keyup.enter="login" />
      </div>
      <div class="field">
        <label>密码</label>
        <input v-model="password" type="password" placeholder="请输入密码" @keyup.enter="login" />
      </div>
      <div v-if="err" style="color:var(--danger);font-size:12px;margin-bottom:10px">{{ err }}</div>
      <button class="gold-btn" :disabled="loading" @click="login">{{ loading ? '登录中...' : '登录' }}</button>
      <div class="hint" style="margin-top:16px;text-align:center">默认账号由环境变量 ADMIN_USER / ADMIN_PASSWORD 配置</div>
    </div>
  </div>

  <div class="admin-layout" v-else>
    <aside class="sidebar">
      <div class="logo">阿熊 KTV<small>MUSIC LIBRARY</small></div>
      <button class="nav-btn" :class="{ active: page === 'songs' }" @click="page = 'songs'">♫ 曲库管理</button>
      <button class="nav-btn" :class="{ active: page === 'artists' }" @click="page = 'artists'">◉ 歌手管理</button>
      <button class="nav-btn" :class="{ active: page === 'scan' }" @click="page = 'scan'">⤓ 目录扫描</button>
      <button class="nav-btn" :class="{ active: page === 'ads' }" @click="page = 'ads'">▶ 开屏广告</button>
      <button class="nav-btn" :class="{ active: page === 'bgvideos' }" @click="page = 'bgvideos'">▤ 背景视频</button>
      <button class="nav-btn" :class="{ active: page === 'ticker' }" @click="page = 'ticker'">〰 滚动广告</button>
      <button class="nav-btn" :class="{ active: page === 'interaction' }" @click="page = 'interaction'">✦ 互动管理</button>
      <button class="nav-btn" :class="{ active: page === 'custom' }" @click="page = 'custom'">▣ 自定义按钮</button>
      <button class="nav-btn" :class="{ active: page === 'webhooks' }" @click="page = 'webhooks'">⇄ API 回调</button>
      <button class="nav-btn" :class="{ active: page === 'settings' }" @click="page = 'settings'">⚙ 系统设置</button>
      <div class="foot">
        <a href="/" target="_blank">手机点歌端 ↗</a><br />
        <a href="/tv" target="_blank">电视播放端 ↗</a><br /><br />
        <button class="ghost-btn" style="width:100%;font-size:12px;padding:6px" @click="logout">退出登录</button>
      </div>
    </aside>
    <main class="main-area">
      <SongsPanel v-if="page === 'songs'" @notify="notify" @go-scan="page = 'scan'" />
      <ArtistsPanel v-else-if="page === 'artists'" @notify="notify" />
      <ScanPanel v-else-if="page === 'scan'" @notify="notify" @go-songs="page = 'songs'" />
      <AdsPanel v-else-if="page === 'ads'" @notify="notify" />
      <BgVideosPanel v-else-if="page === 'bgvideos'" @notify="notify" />
      <TickerAdsPanel v-else-if="page === 'ticker'" @notify="notify" />
      <InteractionsPanel v-else-if="page === 'interaction'" @notify="notify" />
      <CustomButtonsPanel v-else-if="page === 'custom'" @notify="notify" />
      <WebhooksPanel v-else-if="page === 'webhooks'" @notify="notify" />
      <SettingsPanel v-else @notify="notify" />
    </main>
  </div>
</template>
