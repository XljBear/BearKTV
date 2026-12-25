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
	dataDir := pathEnv("DATA_DIR", "/var/lib/homektv", "./data")
	prepareDir := pathEnv("PREPARE_DIR", "/tmp/homektv-prepare", filepath.Join(os.TempDir(), "homektv-prepare"))
	adminUser := env("ADMIN_USER", "admin")
	adminPass := env("ADMIN_PASSWORD", "ktv123456")
	secret := env("JWT_SECRET", "")
	if secret == "" {
		secret = "homektv-" + absHash(dataDir+adminUser+adminPass)
	}
	ffmpeg := env("FFMPEG_BIN", "ffmpeg")
	probe := env("FFPROBE_BIN", siblingProbe(ffmpeg))
	return &Config{
		Addr:          env("ADDR", ":8080"),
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

// SetFFmpegDir 校验并设置 ffmpeg 程序所在目录；传空字符串恢复默认。
// 自动在该目录内查找 ffmpeg 与 ffprobe（含 .exe / 大小写兼容），两者都必须存在且可执行；
// 配置目录后 ffprobe 只会使用该目录内的程序，不会回退到 PATH。
func (c *Config) SetFFmpegDir(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	c.ffmu.RLock()
	defFFmpeg, defProbe := c.defaultFFmpeg, c.defaultProbe
	c.ffmu.RUnlock()
	if p == "" {
		c.ffmu.Lock()
		c.FFmpeg, c.FFprobe = defFFmpeg, defProbe
		c.ffmu.Unlock()
		return "", nil
	}
	if strings.ContainsAny(p, "\r\n") {
		return "", fmt.Errorf("ffmpeg 目录不能包含换行符")
	}
	dir := p
	// 兼容旧配置：若保存的是 ffmpeg 可执行文件路径，则取其所在目录
	if st, err := os.Stat(dir); err == nil && !st.IsDir() {
		base := strings.ToLower(filepath.Base(dir))
		if base == "ffmpeg" || base == "ffmpeg.exe" {
			dir = filepath.Dir(dir)
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("ffmpeg 目录无效: %s", p)
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return "", fmt.Errorf("ffmpeg 目录不存在或不是文件夹: %s", abs)
	}
	ffmpegBin, err := findToolInDir(abs, "ffmpeg")
	if err != nil {
		return "", fmt.Errorf("目录中没有 ffmpeg 可执行文件（ffmpeg 或 ffmpeg.exe）: %s", abs)
	}
	if err := checkRunnable(ffmpegBin); err != nil {
		return "", fmt.Errorf("ffmpeg 无法执行: %v", err)
	}
	probeBin, err := findToolInDir(abs, "ffprobe")
	if err != nil {
		return "", fmt.Errorf("目录中没有 ffprobe 可执行文件（ffprobe 或 ffprobe.exe），请确认两个程序都在同一目录: %s", abs)
	}
	if err := checkRunnable(probeBin); err != nil {
		return "", fmt.Errorf("ffprobe 无法执行: %v", err)
	}
	c.ffmu.Lock()
	c.FFmpeg, c.FFprobe = ffmpegBin, probeBin
	c.ffmu.Unlock()
	return abs, nil
}

// findToolInDir 在指定目录内查找工具程序，兼容 Windows .exe 与大小写差异
func findToolInDir(dir, name string) (string, error) {
	for _, cand := range []string{name, name + ".exe"} {
		p := filepath.Join(dir, cand)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	lower := strings.ToLower(name)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := strings.ToLower(e.Name())
		if n == lower || n == lower+".exe" {
			return filepath.Join(dir, e.Name()), nil
		}
	}
	return "", fmt.Errorf("not found")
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
	hint := "请检查 DATA_DIR 与 PREPARE_DIR 是否挂载为可写"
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
