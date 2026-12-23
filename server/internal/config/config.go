package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
	return &Config{
		Addr:          env("ADDR", ":8080"),
		MediaRoot:     mediaRoot,
		AdDir:         adDir,
		DataDir:       dataDir,
		PrepareDir:    prepareDir,
		AdminUser:     adminUser,
		AdminPassword: adminPass,
		JWTSecret:     secret,
		FFmpeg:        env("FFMPEG_BIN", "ffmpeg"),
		FFprobe:       env("FFPROBE_BIN", "ffprobe"),
		PrepareCount:  envInt("PREPARE_COUNT", 3),
		Workers:       envInt("PREPARE_WORKERS", 2),
		AuthEnabled:   envBool("AUTH_ENABLED", true),
	}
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

func (c *Config) WebDistDir() string {
	if v := strings.TrimSpace(os.Getenv("WEB_DIST")); v != "" {
		return v
	}
	candidates := []string{"./web/dist", "../web/dist", "/app/web/dist"}
	for _, p := range candidates {
		if _, err := os.Stat(filepath.Join(p, "index.html")); err == nil {
			return p
		}
	}
	return candidates[0]
}
