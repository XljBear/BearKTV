export interface Artist {
  id: number
  name: string
  photo: string
  gender: 'male' | 'female' | 'band' | 'group' | 'unknown' | string
  nationality: string
  initial: string
  song_count: number
  created_at?: string
  updated_at?: string
}

export interface AudioTrack {
  index: number
  stream_index: number
  codec: string
  channels: number
  sample_rate: number
  title: string
  role: 'original' | 'accompaniment' | 'none'
}

export interface AudioSource {
  md5: string
  path: string
  label: string
  role: 'original' | 'accompaniment' | 'none'
}

export interface Song {
  id: number
  md5: string
  title: string
  initial: string
  artist_ids: number[]
  artists: Artist[]
  languages: string[]
  media_type: 'video' | 'audio'
  file_path: string
  file_name: string
  file_ext: string
  file_size: number
  duration: number
  audio_tracks: AudioTrack[]
  audio_sources: AudioSource[]
  original_track: number | null
  accompaniment_track: number | null
  lrc_path: string
  lrc_text: string
  bg_video_id: number
  play_count: number
  created_at: string
  updated_at: string
}

export interface QueueItem {
  id: number
  song_id: number
  song_md5: string
  added_by: string
  added_by_avatar: string
  pinned: boolean
  created_at: string
  song: Song | null
  prepared: boolean
}

export interface PlaybackState {
  connected: boolean
  playing: boolean
  paused: boolean
  ended: boolean
  progress: number
  duration: number
  volume: number
  track_index: number
  role: 'original' | 'accompaniment'
  current_song_id: number
  current_song_md5: string
  updated_at: string
}

export interface Prepared {
  md5: string
  master_url: string
  tracks: { index: number; name: string; role: string }[]
  ready: boolean
}

export interface Interaction {
  id: number
  name: string
  danmaku: string
  audio_path: string
  sort_order: number
  enabled: boolean
}

export interface BgVideo {
  id: number
  name: string
  file_path: string
  duration: number
  width: number
  height: number
  file_size: number
  sort_order: number
  enabled: boolean
  created_at: string
  updated_at: string
}

export interface CustomButton {
  id: number
  name: string
  url: string
  method: string
  body_template?: string
  cooldown?: number
  sort_order: number
  enabled: boolean
}

export interface Snapshot {
  queue: QueueItem[]
  state: PlaybackState
  prepared: Record<string, Prepared>
  ads?: any[]
  ad_mode?: boolean
  interactions?: Interaction[]
  custom_buttons?: CustomButton[]
}

export interface MediaRoot {
  id: number
  path: string
  enabled: boolean
  sort_order: number
  created_at: string
  updated_at: string
}

export type AdRoot = MediaRoot

export interface ScanStatus {
  root_id?: number
  root_path?: string
  running: boolean
  scanned: number
  added: number
  updated: number
  unchanged: number
  errors: number
  current_path: string
  started_at: string
  finished_at: string
}

export interface MediaFile {
  name: string
  path: string
  dir: boolean
  size?: number
  type?: string
}

export interface PlayCommand {
  queue_id: number
  song_id: number
  song_md5: string
  title: string
  artists: Artist[]
  added_by?: string
  added_by_avatar?: string
  master_url: string
  tracks: { index: number; name: string; role: string }[]
  role: 'original' | 'accompaniment'
  volume: number
  duration: number
  lrc: string
}

export interface WsMessage {
  type: string
  payload: any
}

export interface OrderHistoryEntry {
  song_id: number
  title: string
  artists: string
  added_by: string
  added_by_avatar: string
  ordered_at: string
  count: number
}
