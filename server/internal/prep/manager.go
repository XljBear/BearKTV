package prep

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"homektv/internal/config"
	"homektv/internal/db"
	"homektv/internal/ffmpeg"
	"homektv/internal/model"
)

type TrackInfo struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
	Role  string `json:"role"`
}

type Prepared struct {
	MD5       string      `json:"md5"`
	MasterURL string      `json:"master_url"`
	Tracks    []TrackInfo `json:"tracks"`
	Ready     bool        `json:"ready"`
}

type meta struct {
	Fingerprint string `json:"fingerprint"`
	PreparedAt  string `json:"prepared_at"`
}

type Manager struct {
	cfg          *config.Config
	store        *db.Store
	URLPrefix    string                           // 静态访问前缀，默认 /prepared/，广告为 /prepared/ads/
	PathResolver func(rel string) (string, error) // 相对路径解析器，默认曲库目录，广告用独立目录
	busy         atomic.Int32
	mu           sync.Mutex
	jobs         chan prepJob
	ready        map[string]Prepared
	inflight     map[string]bool // 防止同一 MD5 并发重复转码，互相删除 .building 目录
	onReady      func(md5 string)
}

type prepJob struct {
	song model.Song
}

func NewManager(cfg *config.Config, store *db.Store, onReady func(md5 string)) *Manager {
	m := &Manager{
		cfg: cfg, store: store,
		URLPrefix:    "/prepared/",
		PathResolver: store.SongAbsPath,
		jobs:         make(chan prepJob, 32),
		ready:        map[string]Prepared{},
		inflight:     map[string]bool{},
		onReady:      onReady,
	}
	for i := 0; i < cfg.Workers; i++ {
		go m.worker()
	}
	return m
}

func (m *Manager) dir(md5 string) string { return filepath.Join(m.cfg.PrepareDir, md5) }

func (m *Manager) Get(md5 string) (Prepared, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.ready[md5]
	if ok {
		// 磁盘缓存被意外删除时不要虚报就绪，交由 Request 重新生成
		if _, err := os.Stat(filepath.Join(m.dir(md5), "master.m3u8")); err != nil {
			delete(m.ready, md5)
			return Prepared{}, false
		}
	}
	return p, ok
}

// Request 将曲目加入预生成队列（幂等）
func (m *Manager) Request(song model.Song) {
	if p, err := m.buildPrepared(song); err == nil {
		m.mu.Lock()
		m.ready[song.MD5] = p
		m.mu.Unlock()
		if m.onReady != nil {
			m.onReady(song.MD5)
		}
		return
	}
	m.mu.Lock()
	if m.inflight[song.MD5] {
		m.mu.Unlock()
		return
	}
	m.inflight[song.MD5] = true
	m.mu.Unlock()
	select {
	case m.jobs <- prepJob{song: song}:
	default:
		m.mu.Lock()
		delete(m.inflight, song.MD5)
		m.mu.Unlock()
	}
}

// Pending 返回尚未完成的预处理任务数
func (m *Manager) Pending() int { return int(m.busy.Load()) + len(m.jobs) }

func (m *Manager) worker() {
	for job := range m.jobs {
		m.busy.Add(1)
		p, err := m.prepare(job.song)
		m.busy.Add(-1)
		m.mu.Lock()
		delete(m.inflight, job.song.MD5)
		if err == nil {
			m.ready[job.song.MD5] = p
		}
		m.mu.Unlock()
		if err != nil {
			fmt.Printf("[prep] %s failed: %v\n", job.song.Title, err)
			continue
		}
		if m.onReady != nil {
			m.onReady(job.song.MD5)
		}
	}
}

func (m *Manager) buildPrepared(song model.Song) (Prepared, error) {
	dir := m.dir(song.MD5)
	if _, err := os.Stat(filepath.Join(dir, "master.m3u8")); err != nil {
		return Prepared{}, err
	}
	if _, err := os.Stat(filepath.Join(dir, "audio_0.m3u8")); err != nil {
		return Prepared{}, err
	}
	if _, err := os.Stat(filepath.Join(dir, "audio_1.m3u8")); err != nil {
		return Prepared{}, err
	}
	b, err := os.ReadFile(filepath.Join(dir, ".meta"))
	if err != nil {
		return Prepared{}, err
	}
	var mt meta
	if err := json.Unmarshal(b, &mt); err != nil {
		return Prepared{}, err
	}
	if mt.Fingerprint != m.fingerprint(song) {
		return Prepared{}, fmt.Errorf("stale cache")
	}
	return Prepared{
		MD5:       song.MD5,
		MasterURL: m.URLPrefix + song.MD5 + "/master.m3u8",
		Tracks:    trackInfos(song),
		Ready:     true,
	}, nil
}

func (m *Manager) fingerprint(song model.Song) string {
	orig, accomp := 0, 0
	if song.OriginalTrack != nil {
		orig = *song.OriginalTrack
	}
	if song.AccompanimentTrack != nil {
		accomp = *song.AccompanimentTrack
	}
	return fmt.Sprintf("%s|%s|%d|%d|%d|%s", song.MD5, song.FilePath, song.FileSize,
		orig, accomp, sourceKey(song))
}

func sourceKey(song model.Song) string {
	if song.MediaType == "audio" {
		var b strings.Builder
		for _, s := range song.AudioSources {
			b.WriteString(s.MD5)
			b.WriteByte(',')
		}
		return b.String()
	}
	return ""
}

func trackInfos(song model.Song) []TrackInfo {
	return []TrackInfo{
		{Index: 0, Name: "原唱", Role: "original"},
		{Index: 1, Name: "伴奏", Role: "accompaniment"},
	}
}

// isCacheDirName 仅匹配本管理器生成的缓存目录（32位 MD5 或 <md5>.<pid>.building），
// 防止歌曲缓存清理误删 PREPARE_DIR 下的 ads 等子目录
func isCacheDirName(name string) bool {
	base := name
	if i := strings.IndexByte(base, '.'); i > 0 {
		if !strings.HasSuffix(base[i:], ".building") {
			return false
		}
		base = base[:i]
	}
	if len(base) != 32 {
		return false
	}
	for _, ch := range base {
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')) {
			return false
		}
	}
	return true
}

// CleanupAll 启动时清空上次运行遗留的媒体预处理缓存
func (m *Manager) CleanupAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	entries, err := os.ReadDir(m.cfg.PrepareDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !isCacheDirName(e.Name()) {
			continue
		}
		p := filepath.Join(m.cfg.PrepareDir, e.Name())
		if strings.HasSuffix(e.Name(), ".building") {
			// 仅清理超过 30 分钟的残留构建目录，避免打断其他实例正在进行的转码
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > 30*time.Minute {
				_ = os.RemoveAll(p)
			}
			continue
		}
		_ = os.RemoveAll(p)
	}
	m.ready = map[string]Prepared{}
	m.inflight = map[string]bool{}
}

// Cleanup 删除已不在队列且不是当前播放曲目的本地缓存
func (m *Manager) Cleanup(keep map[string]bool) {
	entries, err := os.ReadDir(m.cfg.PrepareDir)
	if err != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range entries {
		// 只处理标准缓存目录，且绝不删除正在转码的 .building 目录
		if !e.IsDir() || !isCacheDirName(e.Name()) || keep[e.Name()] ||
			strings.HasSuffix(e.Name(), ".building") {
			continue
		}
		_ = os.RemoveAll(filepath.Join(m.cfg.PrepareDir, e.Name()))
		delete(m.ready, e.Name())
	}
}

func (m *Manager) prepare(song model.Song) (Prepared, error) {
	if p, err := m.buildPrepared(song); err == nil {
		return p, nil
	}
	abs, err := m.PathResolver(song.FilePath)
	if err != nil {
		return Prepared{}, err
	}
	probe, err := ffmpeg.Probe(m.cfg.FFprobeBin(), abs)
	if err != nil {
		return Prepared{}, err
	}

	// 临时目录带 PID，避免同机另一个实例/重启时的启动清理误删正在转码的目录
	tmp := filepath.Join(m.cfg.PrepareDir, fmt.Sprintf("%s.%d.building", song.MD5, os.Getpid()))
	final := m.dir(song.MD5)
	_ = os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return Prepared{}, err
	}
	defer os.RemoveAll(tmp)

	duration := probe.Duration
	if duration <= 0 {
		duration = song.Duration
	}

	if duration <= 0 {
		duration = 600
	}
	durStr := strconv.FormatFloat(duration, 'f', 2, 64)

	// 背景视频由大屏直接循环播放原始文件，此处只处理MV画面与音频，避免额外视频转码耗时
	// 优先无损 copy；若源 H.264 码流有异常 NAL 导致封装失败，自动降级为 libx264 重编码
	useCopy := canCopyVideo(song, probe)
	args := m.ffmpegArgs(song, abs, probe, durStr, !useCopy)
	attempts := 2
	if useCopy {
		attempts = 1 // copy 失败直接走重编码兜底，不浪费重试
	}
	err = m.runFFmpeg(tmp, args, attempts)
	if err != nil && useCopy {
		_ = os.RemoveAll(tmp)
		if mkErr := os.MkdirAll(tmp, 0o755); mkErr != nil {
			return Prepared{}, mkErr
		}
		args = m.ffmpegArgs(song, abs, probe, durStr, true)
		err = m.runFFmpeg(tmp, args, 2)
	}
	if err != nil {
		return Prepared{}, fmt.Errorf("hls: %w", err)
	}

	master := "#EXTM3U\n#EXT-X-VERSION:3\n" +
		"#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"aac\",NAME=\"原唱\",DEFAULT=YES,AUTOSELECT=YES,URI=\"audio_0.m3u8\"\n" +
		"#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"aac\",NAME=\"伴奏\",DEFAULT=NO,AUTOSELECT=NO,URI=\"audio_1.m3u8\"\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=1200000,CODECS=\"avc1.4d401f,mp4a.40.2\",AUDIO=\"aac\"\n" +
		"video.m3u8\n"
	if err := os.WriteFile(filepath.Join(tmp, "master.m3u8"), []byte(master), 0o644); err != nil {
		return Prepared{}, err
	}
	mb, _ := json.Marshal(meta{Fingerprint: m.fingerprint(song), PreparedAt: model.Now()})
	if err := os.WriteFile(filepath.Join(tmp, ".meta"), mb, 0o644); err != nil {
		return Prepared{}, err
	}

	_ = os.RemoveAll(final)
	if err := os.Rename(tmp, final); err != nil {
		return Prepared{}, err
	}
	return Prepared{
		MD5:       song.MD5,
		MasterURL: m.URLPrefix + song.MD5 + "/master.m3u8",
		Tracks:    trackInfos(song),
		Ready:     true,
	}, nil
}

// canCopyVideo 判断源视频是否满足无损 copy 到 HLS 的条件
func canCopyVideo(song model.Song, probe ffmpeg.ProbeResult) bool {
	if song.MediaType != "video" || probe.VideoStream == nil {
		return false
	}
	vs := probe.VideoStream
	return vs.CodecName == "h264" && vs.Width <= 1280 && vs.Height <= 720 &&
		(vs.PixFmt == "yuv420p" || vs.PixFmt == "")
}

// ffmpegArgs 构造单次 ffmpeg 命令：同时输出画面与两条音轨，共享同一解码时钟，
// 保证音画严格对齐，且 hls.js 切换音轨时无需重载视频流（不黑屏、不闪烁）
func (m *Manager) ffmpegArgs(song model.Song, abs string, probe ffmpeg.ProbeResult, durStr string, forceReencode bool) []string {
	isVideo := song.MediaType == "video" && probe.VideoStream != nil
	args := []string{"-y"}
	if isVideo {
		args = append(args, "-i", abs) // 输入 0：视频
	} else {
		// 纯音频：轻量静态底色占位画面（背景视频由大屏独立循环播放，不在此转码）
		args = append(args, "-f", "lavfi", "-t", durStr, "-i", "color=c=0x0b0d17:s=640x360:r=5")
	}
	inputCount := 1

	var videoCodec []string
	if isVideo {
		if !forceReencode && canCopyVideo(song, probe) {
			videoCodec = []string{"-c:v", "copy"}
		} else {
			videoCodec = []string{"-c:v", "libx264", "-preset", "veryfast", "-threads", "2", "-profile:v", "main",
				"-level", "3.1", "-pix_fmt", "yuv420p", "-vf", "scale='min(1280,iw)':-2"}
		}
	} else {
		videoCodec = []string{"-c:v", "libx264", "-preset", "ultrafast", "-threads", "2",
			"-pix_fmt", "yuv420p", "-g", "25"}
	}

	// 收集全部输入（ffmpeg 要求所有 -i 必须位于所有输出之前）
	audioInputs := m.resolveAudioInputs(song, abs, probe)
	audioMap := make([]string, len(audioInputs))
	for i, in := range audioInputs {
		switch {
		case in.StreamIndex == -2:
			// 无音频轨的视频：补静音音轨
			audioMap[i] = fmt.Sprintf("%d:a:0", inputCount)
			args = append(args, "-f", "lavfi", "-t", durStr, "-i", "anullsrc=r=44100:cl=stereo")
			inputCount++
		case isVideo && in.Path == abs:
			// 视频内多音轨：复用输入 0，按容器绝对流序号映射
			audioMap[i] = fmt.Sprintf("0:%d", in.StreamIndex)
		default:
			// 独立原唱/伴奏文件
			audioMap[i] = fmt.Sprintf("%d:a:0", inputCount)
			args = append(args, "-i", in.Path)
			inputCount++
		}
	}

	// 输出 1：画面 HLS
	outV := []string{"-map", "0:v:0", "-an"}
	outV = append(outV, videoCodec...)
	outV = append(outV, "-avoid_negative_ts", "make_zero")
	if !isVideo {
		outV = append(outV, "-t", durStr)
	}
	outV = append(outV, hlsArgs("video_%04d.ts", "video.m3u8")...)
	args = append(args, outV...)

	// 输出 2/3：原唱、伴奏音轨 HLS（与画面同一次解码生成，时间戳一致）
	for i := range audioInputs {
		out := []string{"-map", audioMap[i], "-vn",
			"-c:a", "aac", "-b:a", "192k", "-ar", "44100", "-ac", "2",
			"-avoid_negative_ts", "make_zero"}
		if !isVideo {
			out = append(out, "-t", durStr)
		}
		out = append(out, hlsArgs(fmt.Sprintf("audio_%d_%%04d.ts", i), fmt.Sprintf("audio_%d.m3u8", i))...)
		args = append(args, out...)
	}
	return args
}

type audioInput struct {
	Path        string
	StreamIndex int // -1 表示文件中唯一音频
}

func (m *Manager) resolveAudioInputs(song model.Song, mainAbs string, probe ffmpeg.ProbeResult) []audioInput {
	roles := []*int{song.OriginalTrack, song.AccompanimentTrack}
	out := make([]audioInput, 2)
	for i, rolePtr := range roles {
		idx := 0
		if rolePtr != nil {
			idx = *rolePtr
		}
		if song.MediaType == "audio" {
			p := mainAbs
			if idx >= 0 && idx < len(song.AudioSources) {
				if resolved, ok := m.store.ResolvePathByMD5(song.AudioSources[idx].MD5); ok {
					if abs, err := m.store.SongAbsPath(resolved); err == nil {
						p = abs
					}
				}
			}
			out[i] = audioInput{Path: p, StreamIndex: -1}
		} else {
			streamIdx := -2 // 无音频轨
			if idx >= 0 && idx < len(song.AudioTracks) {
				streamIdx = song.AudioTracks[idx].StreamIndex
			} else if idx >= 0 && idx < len(probe.AudioStream) {
				streamIdx = probe.AudioStream[idx].Index
			} else if len(probe.AudioStream) > 0 {
				streamIdx = probe.AudioStream[0].Index
			}
			out[i] = audioInput{Path: mainAbs, StreamIndex: streamIdx}
		}
	}
	return out
}

func hlsArgs(segPattern, playlist string) []string {
	return []string{
		"-f", "hls", "-hls_time", "6", "-hls_playlist_type", "vod",
		"-hls_list_size", "0", "-hls_segment_filename", segPattern, playlist,
	}
}

func (m *Manager) runFFmpeg(workDir string, args []string, attempts int) error {
	var out []byte
	var err error
	for attempt := 0; attempt < attempts; attempt++ {
		// 每次尝试前确保工作目录存在（目录被外部清理时自动重建）
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			return fmt.Errorf("mkdir %s: %w", workDir, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		cmd := exec.CommandContext(ctx, m.cfg.FFmpegBin(), args...)
		cmd.Dir = workDir
		out, err = cmd.CombinedOutput()
		cancel()
		if err == nil {
			return nil
		}
		// 并发转码时偶发中断，短暂等待后自动重试一次
		if attempt == 0 {
			time.Sleep(300 * time.Millisecond)
		}
	}
	return fmt.Errorf("%v: %s", err, ffmpegErrorSummary(string(out)))
}

// ffmpegErrorSummary 提取真正的错误行，避免只看到 x264 统计日志与 Conversion failed
func ffmpegErrorSummary(raw string) string {
	var errLines []string
	for _, l := range strings.Split(raw, "\n") {
		low := strings.ToLower(l)
		if strings.Contains(low, "error") || strings.Contains(low, "failed") ||
			strings.Contains(low, "no space") || strings.Contains(low, "invalid") ||
			strings.Contains(low, "cannot") || strings.Contains(low, "permission denied") {
			s := strings.TrimSpace(l)
			if s != "" && len(errLines) < 6 {
				errLines = append(errLines, s)
			}
		}
	}
	tail := strings.TrimSpace(raw)
	if len(tail) > 500 {
		tail = tail[len(tail)-500:]
	}
	if len(errLines) > 0 {
		return strings.Join(errLines, " | ") + " || tail: " + tail
	}
	return tail
}
