<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { get, post, put } from '../../shared/api'

const emit = defineEmits<{ (e: 'notify', msg: string): void }>()
const origin = window.location.origin
const oldPassword = ref('')
const newPassword = ref('')
const saving = ref(false)
const prepareCount = ref(6)
const preparingSave = ref(false)

async function loadSettings() {
  try {
    const res = await get<{ prepare_count: number }>('/api/admin/settings')
    prepareCount.value = res.prepare_count || 6
  } catch (e: any) { emit('notify', e.message) }
}

async function savePrepareCount() {
  preparingSave.value = true
  try {
    const res = await put<{ prepare_count: number }>('/api/admin/settings', {
      prepare_count: Number(prepareCount.value)
    })
    prepareCount.value = res.prepare_count
    emit('notify', '已保存并立即开始预处理')
  } catch (e: any) { emit('notify', e.message) } finally { preparingSave.value = false }
}

onMounted(loadSettings)

async function changePassword() {
  saving.value = true
  try {
    await post('/api/auth/password', { old_password: oldPassword.value, new_password: newPassword.value })
    oldPassword.value = ''
    newPassword.value = ''
    emit('notify', '密码已更新')
  } catch (e: any) { emit('notify', e.message) } finally { saving.value = false }
}

function copy(url: string) {
  if (navigator.clipboard) navigator.clipboard.writeText(url).then(() => emit('notify', '已复制'))
}
</script>

<template>
  <div>
    <div class="page-head"><h1>系统设置</h1></div>
    <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(300px,1fr));gap:16px">
      <div class="card">
        <h3 style="margin-top:0">访问地址</h3>
        <div class="field" style="margin-bottom:12px">
          <label>手机点歌端</label>
          <div style="display:flex;gap:8px"><input :value="origin + '/'" readonly /><button class="ghost-btn" @click="copy(origin + '/')">复制</button></div>
        </div>
        <div class="field" style="margin-bottom:12px">
          <label>电视大屏（浏览器打开即全屏播放，无任何控制 UI）</label>
          <div style="display:flex;gap:8px"><input :value="origin + '/tv'" readonly /><button class="ghost-btn" @click="copy(origin + '/tv')">复制</button></div>
        </div>
        <div class="hint">电视端通过 WebSocket 与服务端连接，接收播放指令并实时回传播放进度、暂停、结束、音量、当前音轨与原唱/伴奏状态。</div>
      </div>

      <div class="card">
        <h3 style="margin-top:0">修改登录密码</h3>
        <div class="field" style="margin-bottom:12px"><label>原密码</label><input v-model="oldPassword" type="password" /></div>
        <div class="field" style="margin-bottom:14px"><label>新密码（至少 4 位）</label><input v-model="newPassword" type="password" /></div>
        <button class="gold-btn" :disabled="saving" @click="changePassword">{{ saving ? '提交中...' : '修改密码' }}</button>
      </div>

      <div class="card">
        <h3 style="margin-top:0">预处理设置</h3>
        <div class="field" style="margin-bottom:12px">
          <label>提前准备的曲目数量（1~20，默认 6）</label>
          <div style="display:flex;gap:8px">
            <input type="number" min="1" max="20" v-model.number="prepareCount" style="width:100px" />
            <button class="gold-btn" :disabled="preparingSave" @click="savePrepareCount">
              {{ preparingSave ? '保存中...' : '保存' }}
            </button>
          </div>
        </div>
        <div class="hint">服务端会提前把队列前 N 首用 ffmpeg 转为 HLS 多音轨缓存；有曲目插队或置顶时会立即处理，无需等待下一轮。保存后即时生效。</div>
      </div>

      <div class="card">
        <h3 style="margin-top:0">部署说明</h3>
        <div class="hint">
          • Docker Compose 部署，SQLite 数据库存于 <b>/var/lib/homektv/ktv.db</b>（可写卷）<br />
          • MV 曲库目录以只读方式挂载到 <b>/media</b>（勿挂到数据目录）<br />
          • 服务端用 ffmpeg 提前将队列前 N 首（默认 6 首，后台可配置）转为画面 + 多音轨音频 + m3u8 播放列表，放入临时目录<br />
          • 歌曲播放结束且队列中已不存在时，自动清理该曲目的本地缓存<br />
          • 环境变量：ADMIN_USER、ADMIN_PASSWORD、MEDIA_ROOT、DATA_DIR、PREPARE_COUNT（仅首次初始化默认值）
        </div>
      </div>
    </div>
  </div>
</template>
