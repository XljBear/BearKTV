// 手机点歌人身份（仅保存在浏览器 localStorage，服务端不做认证，只接收昵称与形象 ID）
export interface SingerProfile {
  name: string
  avatar: string
}

export interface AvatarPreset {
  id: string
  label: string
}

export const AVATARS: AvatarPreset[] = [
  { id: 'bear', label: '小熊' },
  { id: 'fish', label: '小鱼' },
  { id: 'cat', label: '小猫' },
  { id: 'fox', label: '狐狸' },
  { id: 'panda', label: '熊猫' },
  { id: 'rabbit', label: '兔子' },
  { id: 'frog', label: '青蛙' },
  { id: 'penguin', label: '企鹅' },
  { id: 'lion', label: '狮子' }
]

const STORAGE_KEY = 'homektv_singer_profile'

// 内联 SVG 卡通形象：离线可用，老安卓电视 WebView 也能稳定显示
const FACES: Record<string, string> = {
  bear: '<circle cx="32" cy="32" r="31" fill="#F6D8A8"/>' +
    '<circle cx="16" cy="17" r="8" fill="#A9683C"/><circle cx="48" cy="17" r="8" fill="#A9683C"/>' +
    '<circle cx="16" cy="17" r="4" fill="#E7B98A"/><circle cx="48" cy="17" r="4" fill="#E7B98A"/>' +
    '<circle cx="32" cy="35" r="20" fill="#C5834E"/>' +
    '<ellipse cx="32" cy="42" rx="10" ry="8" fill="#F3D8B6"/>' +
    '<circle cx="25" cy="32" r="2.4" fill="#3B2416"/><circle cx="39" cy="32" r="2.4" fill="#3B2416"/>' +
    '<ellipse cx="32" cy="39" rx="3.2" ry="2.2" fill="#4A2C1A"/>' +
    '<path d="M29 43q3 3 6 0" fill="none" stroke="#4A2C1A" stroke-width="1.6" stroke-linecap="round"/>',
  fish: '<circle cx="32" cy="32" r="31" fill="#DDF4FF"/>' +
    '<polygon points="18,32 5,21 5,43" fill="#4FB6E8"/>' +
    '<polygon points="29,19 35,11 42,19" fill="#3BA5D8"/>' +
    '<ellipse cx="35" cy="33" rx="19" ry="14" fill="#63C8F0"/>' +
    '<path d="M24 26q6 4 12 0" fill="none" stroke="#A8E3FA" stroke-width="2" stroke-linecap="round"/>' +
    '<circle cx="43" cy="30" r="3" fill="#1E3A52"/><circle cx="44" cy="29" r="1" fill="#FFFFFF"/>' +
    '<circle cx="39" cy="37" r="2.6" fill="#F7A8B8"/>' +
    '<path d="M47 36q3 2 5-1" fill="none" stroke="#1E3A52" stroke-width="1.6" stroke-linecap="round"/>' +
    '<circle cx="52" cy="19" r="2.4" fill="#FFFFFF" opacity=".9"/>' +
    '<circle cx="57" cy="14" r="1.4" fill="#FFFFFF" opacity=".8"/>',
  cat: '<circle cx="32" cy="32" r="31" fill="#FFE2C4"/>' +
    '<polygon points="14,30 16,10 29,21" fill="#F5A65B"/><polygon points="50,30 48,10 35,21" fill="#F5A65B"/>' +
    '<polygon points="17,25 18,15 26,22" fill="#F7B8A0"/><polygon points="47,25 46,15 38,22" fill="#F7B8A0"/>' +
    '<circle cx="32" cy="36" r="19" fill="#F5A65B"/>' +
    '<path d="M23 20v7M32 17v7M41 20v7" stroke="#D6803B" stroke-width="2.2" stroke-linecap="round"/>' +
    '<circle cx="25" cy="34" r="2.3" fill="#3B2416"/><circle cx="39" cy="34" r="2.3" fill="#3B2416"/>' +
    '<polygon points="30,40 34,40 32,43" fill="#E87B8B"/>' +
    '<path d="M13 38h9M13 42h9M42 38h9M42 42h9" stroke="#9B5A2E" stroke-width="1.3" stroke-linecap="round"/>',
  fox: '<circle cx="32" cy="32" r="31" fill="#FFD8CC"/>' +
    '<polygon points="12,28 15,9 29,22" fill="#E86A3C"/><polygon points="52,28 49,9 35,22" fill="#E86A3C"/>' +
    '<polygon points="16,23 17,14 25,21" fill="#F7C6B2"/><polygon points="48,23 47,14 39,21" fill="#F7C6B2"/>' +
    '<path d="M14 34q0-16 18-16t18 16q0 16-18 18T14 34z" fill="#F2844F"/>' +
    '<path d="M16 38q6 14 16 14t16-14q-8 5-16 5t-16-5z" fill="#FFF2E8"/>' +
    '<circle cx="25" cy="33" r="2.3" fill="#3B2416"/><circle cx="39" cy="33" r="2.3" fill="#3B2416"/>' +
    '<ellipse cx="32" cy="42" rx="3" ry="2.2" fill="#4A2C1A"/>',
  panda: '<circle cx="32" cy="32" r="31" fill="#DDF3E4"/>' +
    '<circle cx="16" cy="17" r="8" fill="#2B2F38"/><circle cx="48" cy="17" r="8" fill="#2B2F38"/>' +
    '<circle cx="32" cy="35" r="20" fill="#FFFFFF"/>' +
    '<ellipse cx="24" cy="33" rx="5.5" ry="7" fill="#2B2F38" transform="rotate(-14 24 33)"/>' +
    '<ellipse cx="40" cy="33" rx="5.5" ry="7" fill="#2B2F38" transform="rotate(14 40 33)"/>' +
    '<circle cx="24.5" cy="33" r="1.8" fill="#FFFFFF"/><circle cx="39.5" cy="33" r="1.8" fill="#FFFFFF"/>' +
    '<ellipse cx="32" cy="42" rx="3.2" ry="2.3" fill="#2B2F38"/>' +
    '<path d="M29 46q3 2.5 6 0" fill="none" stroke="#2B2F38" stroke-width="1.6" stroke-linecap="round"/>',
  rabbit: '<circle cx="32" cy="32" r="31" fill="#FFE0EC"/>' +
    '<ellipse cx="22" cy="15" rx="6" ry="12" fill="#FFFFFF" transform="rotate(-10 22 15)"/>' +
    '<ellipse cx="42" cy="15" rx="6" ry="12" fill="#FFFFFF" transform="rotate(10 42 15)"/>' +
    '<ellipse cx="22" cy="16" rx="3" ry="8" fill="#F7B5C8" transform="rotate(-10 22 16)"/>' +
    '<ellipse cx="42" cy="16" rx="3" ry="8" fill="#F7B5C8" transform="rotate(10 42 16)"/>' +
    '<circle cx="32" cy="39" r="17" fill="#FFFFFF"/>' +
    '<circle cx="26" cy="37" r="2.2" fill="#3B2416"/><circle cx="38" cy="37" r="2.2" fill="#3B2416"/>' +
    '<circle cx="21" cy="42" r="2.8" fill="#F8C2D2"/><circle cx="43" cy="42" r="2.8" fill="#F8C2D2"/>' +
    '<polygon points="30,42 34,42 32,44.5" fill="#E87B8B"/>' +
    '<path d="M29 46q3 2.5 6 0" fill="none" stroke="#C46A7E" stroke-width="1.5" stroke-linecap="round"/>',
  frog: '<circle cx="32" cy="32" r="31" fill="#D8F3C8"/>' +
    '<circle cx="21" cy="24" r="8" fill="#6CC36E"/><circle cx="43" cy="24" r="8" fill="#6CC36E"/>' +
    '<circle cx="21" cy="23" r="5.5" fill="#FFFFFF"/><circle cx="43" cy="23" r="5.5" fill="#FFFFFF"/>' +
    '<circle cx="22" cy="23" r="2.5" fill="#213823"/><circle cx="42" cy="23" r="2.5" fill="#213823"/>' +
    '<ellipse cx="32" cy="39" rx="20" ry="16" fill="#6CC36E"/>' +
    '<circle cx="23" cy="40" r="2.7" fill="#F5A9B8"/><circle cx="41" cy="40" r="2.7" fill="#F5A9B8"/>' +
    '<path d="M21 43q11 9 22 0" fill="none" stroke="#2D5630" stroke-width="2" stroke-linecap="round"/>',
  penguin: '<circle cx="32" cy="32" r="31" fill="#D6ECFF"/>' +
    '<circle cx="32" cy="33" r="21" fill="#263550"/>' +
    '<path d="M17 34q0-9 15-9t15 9q0 15-15 15T17 34z" fill="#FFFFFF"/>' +
    '<circle cx="25" cy="32" r="2.4" fill="#1D283F"/><circle cx="39" cy="32" r="2.4" fill="#1D283F"/>' +
    '<circle cx="25.8" cy="31.2" r="0.8" fill="#FFFFFF"/><circle cx="39.8" cy="31.2" r="0.8" fill="#FFFFFF"/>' +
    '<polygon points="28,38 36,38 32,44" fill="#F3A63B"/>' +
    '<circle cx="22" cy="39" r="2.6" fill="#F9C9CF"/><circle cx="42" cy="39" r="2.6" fill="#F9C9CF"/>',
  lion: '<circle cx="32" cy="32" r="31" fill="#FFEBB8"/>' +
    '<circle cx="32" cy="33" r="23" fill="#E59630"/>' +
    '<circle cx="14" cy="22" r="6" fill="#E59630"/><circle cx="50" cy="22" r="6" fill="#E59630"/>' +
    '<circle cx="14" cy="44" r="6" fill="#E59630"/><circle cx="50" cy="44" r="6" fill="#E59630"/>' +
    '<circle cx="32" cy="34" r="16" fill="#F8C563"/>' +
    '<circle cx="26" cy="32" r="2.2" fill="#4A2C1A"/><circle cx="38" cy="32" r="2.2" fill="#4A2C1A"/>' +
    '<ellipse cx="32" cy="39" rx="3.4" ry="2.4" fill="#A6522B"/>' +
    '<path d="M28 43q4 3 8 0" fill="none" stroke="#A6522B" stroke-width="1.6" stroke-linecap="round"/>'
}

const urlCache: Record<string, string> = {}

export function avatarUrl(id: string): string {
  const key = FACES[id] ? id : AVATARS[0].id
  if (urlCache[key]) return urlCache[key]
  const svg = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">' + FACES[key] + '</svg>'
  let url: string
  if (typeof btoa === 'function') {
    url = 'data:image/svg+xml;base64,' + btoa(svg)
  } else {
    url = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(svg)
  }
  urlCache[key] = url
  return url
}

export function loadProfile(): SingerProfile | null {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (!raw) return null
    const obj = JSON.parse(raw)
    if (!obj || typeof obj.name !== 'string') return null
    const name = obj.name.trim()
    if (!name) return null
    const avatar = FACES[obj.avatar] ? obj.avatar : AVATARS[0].id
    return { name: name.slice(0, 16), avatar }
  } catch (e) {
    return null
  }
}

export function saveProfile(profile: SingerProfile): SingerProfile {
  const name = (profile.name || '').trim().slice(0, 16) || '神秘歌友'
  const avatar = FACES[profile.avatar] ? profile.avatar : AVATARS[0].id
  const saved = { name, avatar }
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(saved))
  } catch (e) { /* 隐私模式下忽略存储失败，本次会话内仍生效 */ }
  return saved
}
