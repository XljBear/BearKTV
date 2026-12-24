package config

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Config struct {
	Addr          string
	MediaRoot     string // read-only MV library mount
	AdDir         string // read-only splash ad videos mount
	DataDir       string // writable sqlite db + uploads
	PrepareDir    string // temp dir for ffmpeg HLS output
	AdminUser     string
	AdminPassword string
	JWTSecret     string
	FFmpeg        string
	FFprobe       string
	PrepareCount  int
	Workers       int
	AuthEnabled   bool

	ffmu          sync.RWMutex
	defaultFFmpeg string
	defaultProbe  string
	probeExplicit bool
}

// InContainer 判断运行环境是否为容器，避免本机运行时误用容器绝对路径
func InContainer() bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	if os.Getenv("container") != "" || os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		return true
	}
	return false
}

func pathEnv(key, containerDefault, localDefault string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	if InContainer() {
		return containerDefault
	}
	return localDefault
}

func Load() *Config {
	mediaRoot := pathEnv("MEDIA_ROOT", "/media", "./media")
	adDir := pathEnv("AD_DIR", "/ads", "./ads")
	dataDir := pathEnv("DATA_DIR", "/var/lib/homektv", "./data")
	prepareDir := pathEnv("PREPARE_DIR", "/tmp/homektv-prepare", filepath.Join(os.TempDir(), "homektv-prepare"))
	adminUser := env("ADMIN_USER", "admin")
	adminPass := env("ADMIN_PASSWORD", "ktv123456")
	secret := env("JWT_SECRET", "")
	if secret == "" {
		secret = "homektv-" + absHash(dataDir+adminUser+adminPass)
	}
	ffmpeg := env("FFMPEG_BIN", "ffmpeg")
	probeExplicit := strings.TrimSpace(os.Getenv("FFPROBE_BIN")) != ""
	probe := env("FFPROBE_BIN", siblingProbe(ffmpeg))
	return &Config{
		Addr:          env("ADDR", ":8080"),
		MediaRoot:     mediaRoot,
		AdDir:         adDir,
		DataDir:       dataDir,
		PrepareDir:    prepareDir,
		AdminUser:     adminUser,
		AdminPassword: adminPass,
		JWTSecret:     secret,
		FFmpeg:        ffmpeg,
		FFprobe:       probe,
		PrepareCount:  envInt("PREPARE_COUNT", 6),
		Workers:       envInt("PREPARE_WORKERS", 2),
		AuthEnabled:   envBool("AUTH_ENABLED", true),
		defaultFFmpeg: ffmpeg,
		defaultProbe:  probe,
		probeExplicit: probeExplicit,
	}
}

// siblingProbe 根据 ffmpeg 路径推断同目录的 ffprobe；未带目录时返回 PATH 中的 ffprobe
func siblingProbe(ffmpegPath string) string {
	p := strings.TrimSpace(ffmpegPath)
	if strings.ContainsAny(p, `/\`) {
		dir := filepath.Dir(p)
		return filepath.Join(dir, "ffprobe"+filepath.Ext(p))
	}
	return "ffprobe"
}

// FFmpegBin 返回当前生效的 ffmpeg 可执行程序路径（线程安全）
func (c *Config) FFmpegBin() string {
	c.ffmu.RLock()
	defer c.ffmu.RUnlock()
	return c.FFmpeg
}

// FFprobeBin 返回当前生效的 ffprobe 可执行程序路径（线程安全）
func (c *Config) FFprobeBin() string {
	c.ffmu.RLock()
	defer c.ffmu.RUnlock()
	return c.FFprobe
}

// SetFFmpegPath 校验并设置 ffmpeg 可执行程序位置；传空字符串恢复默认
func (c *Config) SetFFmpegPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	c.ffmu.RLock()
	defFFmpeg, defProbe, probeExplicit := c.defaultFFmpeg, c.defaultProbe, c.probeExplicit
	c.ffmu.RUnlock()
	if p == "" {
		c.ffmu.Lock()
		c.FFmpeg, c.FFprobe = defFFmpeg, defProbe
		c.ffmu.Unlock()
		return "", nil
	}
	if strings.ContainsAny(p, "\r\n") {
		return "", fmt.Errorf("ffmpeg 路径不能包含换行符")
	}
	resolved, err := resolveExecutable(p)
	if err != nil {
		return "", fmt.Errorf("找不到 ffmpeg 可执行文件: %s", p)
	}
	if err := checkRunnable(resolved); err != nil {
		return "", fmt.Errorf("ffmpeg 无法执行: %v", err)
	}
	probe := ""
	if strings.ContainsAny(resolved, `/\`) {
		cand := siblingProbe(resolved)
		if r, err := resolveExecutable(cand); err == nil {
			if err := checkRunnable(r); err == nil {
				probe = r
			}
		}
	}
	if probe == "" && probeExplicit {
		if r, err := resolveExecutable(defProbe); err == nil {
			if err := checkRunnable(r); err == nil {
				probe = r
			}
		}
	}
	if probe == "" {
		if r, err := resolveExecutable("ffprobe"); err == nil {
			if err := checkRunnable(r); err == nil {
				probe = r
			}
		}
	}
	if probe == "" {
		return "", fmt.Errorf("未找到与 ffmpeg 配套的 ffprobe（请确认 ffprobe 与 ffmpeg 在同一目录或在 PATH 中）")
	}
	c.ffmu.Lock()
	c.FFmpeg, c.FFprobe = resolved, probe
	c.ffmu.Unlock()
	return resolved, nil
}

func resolveExecutable(p string) (string, error) {
	if strings.ContainsAny(p, `/\`) {
		abs, err := filepath.Abs(p)
		if err != nil {
			abs = p
		}
		st, err := os.Stat(abs)
		if err != nil || st.IsDir() {
			return "", fmt.Errorf("not found")
		}
		return abs, nil
	}
	return exec.LookPath(p)
}

func checkRunnable(bin string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "-version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// CheckWritable 启动时预检可写目录，给出明确的排查提示
func (c *Config) CheckWritable() error {
	hint := "请检查 DATA_DIR 与 PREPARE_DIR 是否挂载为可写；只读 MV 曲库应挂载到 MEDIA_ROOT（容器内默认 /media），不要挂到 DATA_DIR"
	for _, dir := range []string{c.DataDir, c.PrepareDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("目录 %s 不可创建/不可写: %w\n%s", dir, err, hint)
		}
		probe := filepath.Join(dir, ".write-test-"+strconv.Itoa(os.Getpid()))
		if err := os.WriteFile(probe, []byte("ok"), 0o644); err != nil {
			return fmt.Errorf("目录 %s 没有写权限: %w\n%s", dir, err, hint)
		}
		_ = os.Remove(probe)
	}
	if st, err := os.Stat(c.MediaRoot); err != nil || !st.IsDir() {
		return fmt.Errorf("曲库目录 %s 不存在，请挂载外部 MV 目录到 MEDIA_ROOT", c.MediaRoot)
	}
	// 广告目录为可选只读挂载；本地直跑时自动创建
	if _, err := os.Stat(c.AdDir); err != nil {
		_ = os.MkdirAll(c.AdDir, 0o755)
	}
	return nil
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func envBool(key string, def bool) bool {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		b, err := strconv.ParseBool(v)
		if err == nil {
			return b
		}
	}
	return def
}

func absHash(s string) string {
	var h uint64 = 14695981039346656037
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return strconv.FormatUint(h, 16)
}

func (c *Config) DBPath() string    { return filepath.Join(c.DataDir, "ktv.db") }
func (c *Config) UploadDir() string { return filepath.Join(c.DataDir, "uploads") }
