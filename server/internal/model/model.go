package model

import (
	"strings"
	"time"
	"unicode"

	"github.com/mozillazg/go-pinyin"
)

// Artist 歌手信息
type Artist struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Photo       string `json:"photo"`
	Gender      string `json:"gender"` // male | female | band | group | unknown
	Nationality string `json:"nationality"`
	Initial     string `json:"initial"`
	SongCount   int    `json:"song_count"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// AudioTrack 视频文件中的一条音轨（由 ffprobe 解析）
type AudioTrack struct {
	Index       int    `json:"index"`        // 音频流顺序，从 0 开始
	StreamIndex int    `json:"stream_index"` // 容器内流序号
	Codec       string `json:"codec"`
	Channels    int    `json:"channels"`
	SampleRate  int    `json:"sample_rate"`
	Title       string `json:"title"`
	Role        string `json:"role"` // original | accompaniment | none
}

// AudioSource 纯音频歌曲对应的独立原唱/伴奏文件，以 MD5 关联
type AudioSource struct {
	MD5   string `json:"md5"`
	Path  string `json:"path"` // 相对曲库根目录（<rootID>/...）
	Label string `json:"label"`
	Role  string `json:"role"` // original | accompaniment
}

// Song 曲目信息，MD5 为主关联键
type Song struct {
	ID                 int64         `json:"id"`
	MD5                string        `json:"md5"`
	Title              string        `json:"title"`
	Initial            string        `json:"initial"`
	ArtistIDs          []int64       `json:"artist_ids"`
	Artists            []Artist      `json:"artists"`
	Languages          []string      `json:"languages"`
	MediaType          string        `json:"media_type"` // video | audio
	FilePath           string        `json:"file_path"`
	FileName           string        `json:"file_name"`
	FileExt            string        `json:"file_ext"`
	FileSize           int64         `json:"file_size"`
	Duration           float64       `json:"duration"`
	AudioTracks        []AudioTrack  `json:"audio_tracks"`
	AudioSources       []AudioSource `json:"audio_sources"`
	OriginalTrack      *int          `json:"original_track"`
	AccompanimentTrack *int          `json:"accompaniment_track"`
	LRCPath            string        `json:"lrc_path"`
	LRCText            string        `json:"lrc_text"`
	BgVideoID          int64         `json:"bg_video_id"` // 纯音频歌曲指定的背景视频，0=自动分配
	PlayCount          int           `json:"play_count"`
	CreatedAt          string        `json:"created_at"`
	UpdatedAt          string        `json:"updated_at"`
}

// Ad 开屏广告视频
type Ad struct {
	ID        int64   `json:"id"`
	MD5       string  `json:"md5"`
	Title     string  `json:"title"`
	FilePath  string  `json:"file_path"`
	FileName  string  `json:"file_name"`
	Duration  float64 `json:"duration"`
	SortOrder int     `json:"sort_order"`
	Enabled   bool    `json:"enabled"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
}

// TickerAd 大屏顶部滚动文字广告
type TickerAd struct {
	ID        int64  `json:"id"`
	Text      string `json:"text"`
	SortOrder int    `json:"sort_order"`
	Enabled   bool   `json:"enabled"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// Interaction 包厢互动按钮：点击后大屏播放音效并飘过「昵称 + 弹幕」
type Interaction struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`       // 按钮名称
	Danmaku   string `json:"danmaku"`    // 弹幕内容
	AudioPath string `json:"audio_path"` // /uploads/... 音效地址，可空
	SortOrder int    `json:"sort_order"`
	Enabled   bool   `json:"enabled"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// MediaRoot 曲库扫描根目录（支持多个目录）
type MediaRoot struct {
	ID        int64  `json:"id"`
	Path      string `json:"path"`
	Enabled   bool   `json:"enabled"`
	SortOrder int    `json:"sort_order"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// AdRoot 开屏广告扫描目录（支持多个目录，与曲库目录分开管理）
type AdRoot = MediaRoot

// BgVideo 纯音频歌曲循环播放的背景视频素材
type BgVideo struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	FilePath  string  `json:"file_path"` // 相对 DATA_DIR，如 uploads/bg-videos/bg_xxx.mp4
	Duration  float64 `json:"duration"`
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	FileSize  int64   `json:"file_size"`
	SortOrder int     `json:"sort_order"`
	Enabled   bool    `json:"enabled"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
}

// CustomButton 特控按钮：点击后由服务端调用配置的 API 地址
type CustomButton struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	URL          string `json:"url"`
	Method       string `json:"method"`        // GET | POST
	BodyTemplate string `json:"body_template"` // POST 自定义 JSON 请求体模板，可空
	Cooldown     int    `json:"cooldown"`      // 冷却秒数，0 表示无冷却
	SortOrder    int    `json:"sort_order"`
	Enabled      bool   `json:"enabled"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

// QueueItem 播放队列项
type QueueItem struct {
	ID            int64  `json:"id"`
	SongID        int64  `json:"song_id"`
	SongMD5       string `json:"song_md5"`
	AddedBy       string `json:"added_by"`        // 点歌人昵称（由客户端提供，无认证）
	AddedByAvatar string `json:"added_by_avatar"` // 点歌人形象 ID
	Pinned        bool   `json:"pinned"`
	CreatedAt     string `json:"created_at"`
	Song          *Song  `json:"song,omitempty"`
	Prepared      bool   `json:"prepared"`
}

// PlaybackState 播放器实时状态
type PlaybackState struct {
	Connected      bool    `json:"connected"`
	Playing        bool    `json:"playing"`
	Paused         bool    `json:"paused"`
	Ended          bool    `json:"ended"`
	Progress       float64 `json:"progress"`
	Duration       float64 `json:"duration"`
	Volume         float64 `json:"volume"`
	TrackIndex     int     `json:"track_index"` // 0 = 原唱, 1 = 伴奏
	Role           string  `json:"role"`        // original | accompaniment
	CurrentSongID  int64   `json:"current_song_id"`
	CurrentSongMD5 string  `json:"current_song_md5"`
	UpdatedAt      string  `json:"updated_at"`
}

func Now() string {
	return time.Now().UTC().Format(time.RFC3339)
}

// NormalizeArtist 归一化艺人名称用于自动匹配：忽略大小写、点号、空格及常见连接符
// 例如 "S.H.E" 与 "SHE" 归一化后均为 "she"
// IsAllChinese 判断字符串是否完全由中文汉字组成（不含空格、英文字母、数字或标点）
func IsAllChinese(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.Is(unicode.Han, r) {
			return false
		}
	}
	return true
}

func NormalizeArtist(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '.', '·', '•', ' ', '\u3000', '-', '－', '–', '—', '_', '~':
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

var pyArgs = pinyin.Args{
	Style:     pinyin.FirstLetter,
	Separator: "",
}

// Initial 返回首字母（英文取大写，中文取拼音首字母，其他返回 #）
func Initial(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "#"
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r - 32)
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r > 0x4E00 && r < 0x9FA6:
			p := pinyin.Pinyin(string(r), pyArgs)
			if len(p) > 0 && len(p[0]) > 0 && len(p[0][0]) > 0 {
				c := strings.ToUpper(p[0][0][:1])
				if c >= "A" && c <= "Z" {
					b.WriteString(c)
					continue
				}
			}
			b.WriteRune('#')
		default:
			b.WriteRune('#')
		}
	}
	out := b.String()
	if out == "" {
		return "#"
	}
	return out
}
