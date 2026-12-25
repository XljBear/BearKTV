<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { get, post, put } from '../../shared/api'

const emit = defineEmits<{ (e: 'notify', msg: string): void }>()
const oldPassword = ref('')
const newPassword = ref('')
const saving = ref(false)
const prepareCount = ref(6)
const preparingSave = ref(false)
const ffmpegPath = ref('')
const ffmpegBin = ref('')
const ffprobeBin = ref('')
const ffmpegSave = ref(false)
const historyCount = ref(0)
const historySaving = ref(false)

async function loadSettings() {
  try {
    const res = await get<{ prepare_count: number; ffmpeg_path: string; ffmpeg_bin: string; ffprobe_bin: string }>('/api/admin/settings')
    prepareCount.value = res.prepare_count || 6
    ffmpegPath.value = res.ffmpeg_path || ''
    ffmpegBin.value = res.ffmpeg_bin || ''
    ffprobeBin.value = res.ffprobe_bin || ''
  } catch (e: any) { emit('notify', e.message) }
}

async function saveFFmpegPath() {
  ffmpegSave.value = true
  try {
    const res = await put<{ ffmpeg_path: string; ffmpeg_bin: string; ffprobe_bin: string }>('/api/admin/settings', {
      ffmpeg_path: ffmpegPath.value.trim()
    })
    ffmpegPath.value = res.ffmpeg_path || ''
    ffmpegBin.value = res.ffmpeg_bin || ''
    ffprobeBin.value = res.ffprobe_bin || ''
    emit('notify', '已保存，后续转码立即使用新的 ffmpeg')
  } catch (e: any) { emit('notify', e.message) } finally { ffmpegSave.value = false }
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

async function loadHistoryCount() {
  try {
    const res = await get<any[]>('/api/order-history')
    historyCount.value = Array.isArray(res) ? res.length : 0
  } catch (e: any) { emit('notify', e.message) }
}

async function clearHistory() {
  historySaving.value = true
  try {
    await post('/api/admin/order-history/clear')
    historyCount.value = 0
    emit('notify', '已清空历史已点')
  } catch (e: any) { emit('notify', e.message) } finally { historySaving.value = false }
}

onMounted(() => { loadSettings(); loadHistoryCount() })

async function changePassword() {
  saving.value = true
  try {
    await post('/api/auth/password', { old_password: oldPassword.value, new_password: newPassword.value })
    oldPassword.value = ''
    newPassword.value = ''
    emit('notify', '密码已更新')
  } catch (e: any) { emit('notify', e.message) } finally { saving.value = false }
}
</script>

<template>
  <div>
    <div class="page-head"><h1>系统设置</h1></div>
    <div style="display:flex;flex-direction:column;gap:16px;max-width:960px">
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
        <h3 style="margin-top:0">ffmpeg 程序目录</h3>
        <div class="field" style="margin-bottom:12px">
          <label>ffmpeg 程序所在目录（留空使用默认 PATH）</label>
          <div style="display:flex;gap:8px">
            <input v-model="ffmpegPath" placeholder="例如 /usr/local/bin 或 C:\ffmpeg\bin" style="flex:1;min-width:0" />
            <button class="gold-btn" :disabled="ffmpegSave" @click="saveFFmpegPath">
              {{ ffmpegSave ? '校验中...' : '保存' }}
            </button>
          </div>
        </div>
        <div class="hint" style="line-height:1.7">
          自动在该目录下查找 <code>ffmpeg</code> 与 <code>ffprobe</code>（含 <code>.exe</code>），两个程序必须都在同一目录。<br />
          当前生效：ffmpeg <code>{{ ffmpegBin || 'ffmpeg' }}</code><br />
          ffprobe <code>{{ ffprobeBin || 'ffprobe' }}</code><br />
          保存时会实际执行两个程序校验，配置目录后 ffprobe 只使用该目录内的程序；留空保存恢复默认，保存后无需重启。
        </div>
      </div>

      <div class="card">
        <h3 style="margin-top:0">历史已点</h3>
        <div class="hint" style="margin-bottom:12px;line-height:1.7">
          手机端「已点 → 历史已点」列表仅保存在服务内存中，服务重启后自动清空；当前记录 {{ historyCount }} 首。
        </div>
        <button class="gold-btn" :disabled="historySaving || historyCount === 0" @click="clearHistory">
          {{ historySaving ? '清空中...' : '清空历史已点' }}
        </button>
      </div>
    </div>
  </div>
</template>
