package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/skip2/go-qrcode"

	"homektv/internal/artfetch"
	"homektv/internal/auth"
	"homektv/internal/config"
	"homektv/internal/db"
	"homektv/internal/ffmpeg"
	"homektv/internal/media"
	"homektv/internal/model"
	"homektv/internal/queue"
	"homektv/internal/webhook"
	"homektv/internal/ws"
)

type Server struct {
	cfg              *config.Config
	store            *db.Store
	auth             *auth.Manager
	scan             *media.Scanner
	ctrl             *queue.Controller
	hub              *ws.Hub
	hooks            *webhook.Dispatcher
	fetcher          *artfetch.Client
	customCooldownMu sync.Mutex
	customCooldown   map[int64]time.Time // 特控按钮上次触发后的冷却截止时间
}

func New(cfg *config.Config, store *db.Store, authMgr *auth.Manager, scanner *media.Scanner, ctrl *queue.Controller, hub *ws.Hub) *Server {
	return &Server{cfg: cfg, store: store, auth: authMgr, scan: scanner, ctrl: ctrl, hub: hub,
		fetcher: artfetch.New(), customCooldown: map[int64]time.Time{}}
}

func (s *Server) SetWebhook(d *webhook.Dispatcher) { s.hooks = d }

func (s *Server) SetFetcher(f *artfetch.Client) { s.fetcher = f }

func (s *Server) Router() *gin.Engine {
	// 强制 Release 模式并去掉 Gin 默认请求日志，避免输出调试信息
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Next()
	})

	// 预处理 HLS 文件与上传图片
	r.Static("/prepared", s.cfg.PrepareDir)
	r.Static("/uploads", s.cfg.UploadDir())

	api := r.Group("/api")
	{
		api.POST("/auth/login", s.login)
		api.GET("/auth/me", s.auth.Middleware(), func(c *gin.Context) {
			c.JSON(200, gin.H{"username": c.GetString("username")})
		})
		api.POST("/auth/password", s.auth.Middleware(), s.changePassword)

		// 公共曲库检索（手机点歌端）
		api.GET("/artists", s.listArtists)
		api.GET("/songs", s.listSongs)
		api.GET("/songs/:id", s.getSong)
		api.GET("/meta", s.meta)
		api.GET("/qrcode", s.qrcode)

		// 点歌、队列与播放控制
		api.GET("/state", func(c *gin.Context) { c.JSON(200, s.ctrl.Snapshot()) })
		api.POST("/queue", s.enqueue)
		api.POST("/queue/play-now", s.playNow)
		api.POST("/queue/:id/pin", s.pin)
		api.POST("/queue/:id/play-next", s.playNext)
		api.DELETE("/queue/:id", s.deleteQueue)
		api.DELETE("/queue", s.clearQueue)
		api.GET("/order-history", s.listOrderHistory)
		api.POST("/control", s.control)
		api.GET("/interactions", s.listEnabledInteractions)
		api.POST("/interactions/:id/trigger", s.triggerInteraction)
		api.GET("/custom-buttons", s.listCustomButtons)
		api.POST("/custom-buttons/:id/trigger", s.triggerCustomButton)
		api.GET("/ws", s.hub.ServeWS(s.ctrl.OnClientConnect, s.ctrl.OnMessage, s.ctrl.OnClientDisconnect))

		// 后台管理（需登录）
		admin := api.Group("/admin", s.auth.Middleware())
		{
			admin.POST("/artists", s.createArtist)
			admin.PUT("/artists/:id", s.updateArtist)
			admin.DELETE("/artists/:id", s.deleteArtist)
			admin.POST("/artists/sync-photos", s.syncArtistPhotos)
			admin.GET("/artists/search-photos", s.searchArtistPhotos)
			admin.POST("/artists/fetch-photo", s.fetchArtistPhoto)
			admin.POST("/upload", s.upload)
			admin.GET("/files", s.listFiles)
			admin.GET("/lrc", s.readLRC)
			admin.POST("/probe", s.probe)
			admin.GET("/media-roots", s.listMediaRoots)
			admin.POST("/media-roots", s.createMediaRoot)
			admin.PUT("/media-roots/:id", s.updateMediaRoot)
			admin.DELETE("/media-roots/:id", s.deleteMediaRoot)
			admin.POST("/scan/start", s.startScan)
			admin.GET("/scan/status", func(c *gin.Context) { c.JSON(200, s.scan.Status()) })
			admin.GET("/settings", s.adminSettings)
			admin.PUT("/settings", s.updateAdminSettings)
			admin.GET("/webhooks", s.getWebhooks)
			admin.PUT("/webhooks", s.saveWebhooks)
			admin.POST("/webhooks/test", s.testWebhook)
			admin.POST("/order-history/clear", s.clearOrderHistory)
			admin.POST("/songs", s.manualAddSong)
			admin.PUT("/songs/batch", s.batchUpdateSongs)
			admin.DELETE("/songs/batch", s.batchDeleteSongs)
			admin.PUT("/songs/:id", s.updateSong)
			admin.DELETE("/songs/:id", s.deleteSong)
			admin.GET("/ad-roots", s.listAdRoots)
			admin.POST("/ad-roots", s.createAdRoot)
			admin.PUT("/ad-roots/:id", s.updateAdRoot)
			admin.DELETE("/ad-roots/:id", s.deleteAdRoot)
			admin.GET("/ads", s.listAds)
			admin.POST("/ads/scan", s.scanAds)
			admin.PUT("/ads/:id", s.updateAd)
			admin.DELETE("/ads/:id", s.deleteAd)
			admin.GET("/ticker-ads", s.listTickerAds)
			admin.POST("/ticker-ads", s.createTickerAd)
			admin.POST("/ticker-ads/push", s.pushTickerAd)
			admin.PUT("/ticker-ads/settings", s.updateTickerSettings)
			admin.PUT("/ticker-ads/reorder", s.reorderTickerAds)
			admin.PUT("/ticker-ads/:id", s.updateTickerAd)
			admin.DELETE("/ticker-ads/:id", s.deleteTickerAd)
			admin.GET("/interactions", s.listInteractions)
			admin.POST("/interactions", s.createInteraction)
			admin.POST("/interactions/upload-audio", s.uploadInteractionAudio)
			admin.PUT("/interactions/:id", s.updateInteraction)
			admin.DELETE("/interactions/:id", s.deleteInteraction)
			admin.GET("/bg-videos", s.listBgVideos)
			admin.POST("/bg-videos", s.uploadBgVideo)
			admin.PUT("/bg-videos/:id", s.updateBgVideo)
			admin.DELETE("/bg-videos/:id", s.deleteBgVideo)
			admin.GET("/custom-buttons", s.listAdminCustomButtons)
			admin.POST("/custom-buttons", s.createCustomButton)
			admin.POST("/custom-buttons/:id/test", s.testCustomButton)
			admin.PUT("/custom-buttons/:id", s.updateCustomButton)
			admin.DELETE("/custom-buttons/:id", s.deleteCustomButton)
		}
	}

	// 前端三端页面已通过 go:embed 打包进二进制（入口 HTML 禁用缓存，确保刷新总能拿到最新资源 hash）
	webFS := WebFS()
	servePage := func(c *gin.Context, name string) {
		data, err := fs.ReadFile(webFS, name)
		if err != nil {
			c.String(http.StatusNotFound, "page not found: %s", name)
			return
		}
		c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
		c.Header("Pragma", "no-cache")
		c.Data(http.StatusOK, "text/html; charset=utf-8", data)
	}
	if assetsFS, err := fs.Sub(webFS, "assets"); err == nil {
		r.StaticFS("/assets", http.FS(assetsFS))
	}
	r.GET("/", func(c *gin.Context) { servePage(c, "index.html") })
	r.GET("/mobile", func(c *gin.Context) { servePage(c, "index.html") })
	r.GET("/admin", func(c *gin.Context) { servePage(c, "admin.html") })
	r.GET("/tv", func(c *gin.Context) { servePage(c, "tv.html") })
	r.NoRoute(func(c *gin.Context) {
		p := c.Request.URL.Path
		if strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/prepared/") || strings.HasPrefix(p, "/uploads/") {
			c.JSON(404, gin.H{"error": "not found"})
			return
		}
		servePage(c, "index.html")
	})
	return r
}

func (s *Server) login(c *gin.Context) {
	var req struct{ Username, Password string }
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	ok, err := s.store.Authenticate(req.Username, req.Password)
	if err != nil {
		fail(c, 500, err)
		return
	}
	if !ok {
		c.JSON(401, gin.H{"error": "账号或密码错误"})
		return
	}
	token, err := s.auth.Issue(req.Username)
	if err != nil {
		fail(c, 500, err)
		return
	}
	c.JSON(200, gin.H{"token": token, "username": req.Username})
}

func (s *Server) changePassword(c *gin.Context) {
	var req struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	if err := s.store.ChangePassword(c.GetString("username"), req.OldPassword, req.NewPassword); err != nil {
		fail(c, 400, err)
		return
	}
	ok(c, gin.H{"message": "密码已更新"})
}

func (s *Server) listArtists(c *gin.Context) {
	list, err := s.store.ListArtists(c.Query("keyword"), c.Query("gender"))
	if err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, list)
}

func (s *Server) createArtist(c *gin.Context) {
	var a model.Artist
	if err := c.ShouldBindJSON(&a); err != nil {
		fail(c, 400, err)
		return
	}
	if strings.TrimSpace(a.Name) == "" {
		fail(c, 400, errors.New("艺人姓名不能为空"))
		return
	}
	a.ID = 0
	if err := s.store.SaveArtist(&a); err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, a)
}

func (s *Server) updateArtist(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	a, err := s.store.GetArtist(id)
	if errors.Is(err, db.ErrNotFound) {
		fail(c, 404, err)
		return
	}
	if err := c.ShouldBindJSON(&a); err != nil {
		fail(c, 400, err)
		return
	}
	a.ID = id
	if err := s.store.SaveArtist(&a); err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, a)
}

func (s *Server) deleteArtist(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	a, err := s.store.GetArtist(id)
	if errors.Is(err, db.ErrNotFound) {
		fail(c, 404, err)
		return
	}
	if err != nil {
		fail(c, 500, err)
		return
	}
	if err := s.store.DeleteArtist(id); err != nil {
		fail(c, 500, err)
		return
	}
	s.removeArtistPhoto(a.Photo, id)
	ok(c, gin.H{"deleted": id})
}

const (
	uploadArtistsDir  = "artists"
	uploadImagesDir   = "images"
	uploadFXDir       = "fx"
	uploadBgVideosDir = "bg-videos"
)

// removeArtistPhoto 删除歌手后清理其本地头像文件；共享同一路径或外部地址则不删除
func (s *Server) removeArtistPhoto(photo string, deletedID int64) {
	if !strings.HasPrefix(photo, "/uploads/") {
		return
	}
	rel := strings.TrimPrefix(photo, "/uploads/")
	if rel == "" || strings.Contains(rel, "..") || strings.ContainsAny(rel, `\`) || filepath.IsAbs(rel) {
		return
	}
	rel = filepath.Clean(rel)
	if dir := filepath.Dir(rel); dir != "." && dir != uploadArtistsDir && dir != uploadImagesDir {
		return
	}
	ext := strings.ToLower(filepath.Ext(rel))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif":
	default:
		return
	}
	list, err := s.store.ListArtists("")
	if err != nil {
		return
	}
	for _, a := range list {
		if a.ID != deletedID && a.Photo == photo {
			return
		}
	}
	_ = os.Remove(filepath.Join(s.cfg.UploadDir(), rel))
}

type syncPhotoItem struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"` // ok / no_match / no_photo / failed
	Photo  string `json:"photo,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// syncArtistPhotos 为未设置头像的艺人按完全一致的姓名从网易云拉取头像并保存到本地
func (s *Server) syncArtistPhotos(c *gin.Context) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	_ = c.ShouldBindJSON(&req) // 允许空 body，表示同步全部未设置头像的艺人
	artists, err := s.store.ListArtistsWithoutPhoto(req.IDs)
	if err != nil {
		fail(c, 500, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Minute)
	defer cancel()
	results := make([]syncPhotoItem, 0, len(artists))
	matched, noMatch, failed := 0, 0, 0
	for i, a := range artists {
		if i > 0 {
			select {
			case <-ctx.Done():
				results = append(results, syncPhotoItem{ID: a.ID, Name: a.Name, Status: "failed", Reason: "同步超时"})
				failed++
				continue
			case <-time.After(150 * time.Millisecond):
			}
		}
		item := syncPhotoItem{ID: a.ID, Name: a.Name}
		picURL, err := s.fetcher.ExactPhotoURL(ctx, a.Name)
		switch {
		case errors.Is(err, artfetch.ErrNotFound):
			item.Status = "no_match"
			noMatch++
		case errors.Is(err, artfetch.ErrNoPhoto):
			item.Status = "no_photo"
			noMatch++
		case err != nil:
			item.Status = "failed"
			item.Reason = err.Error()
			failed++
		default:
			local, derr := s.fetcher.Download(ctx, picURL, filepath.Join(s.cfg.UploadDir(), uploadArtistsDir), "/uploads/"+uploadArtistsDir, fmt.Sprintf("%d", a.ID))
			if derr != nil {
				item.Status = "failed"
				item.Reason = derr.Error()
				failed++
			} else if updated, uerr := s.store.SetArtistPhotoIfEmpty(a.ID, local); uerr != nil {
				item.Status = "failed"
				item.Reason = uerr.Error()
				failed++
			} else if updated {
				item.Status = "ok"
				item.Photo = local
				matched++
			} else {
				item.Status = "failed"
				item.Reason = "头像已被设置，跳过"
				failed++
			}
		}
		results = append(results, item)
	}
	ok(c, gin.H{
		"total":    len(artists),
		"matched":  matched,
		"no_match": noMatch,
		"failed":   failed,
		"results":  results,
	})
}

// searchArtistPhotos 按姓名搜索候选头像，供后台人工选择
func (s *Server) searchArtistPhotos(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	if q == "" {
		fail(c, 400, errors.New("请输入搜索关键字"))
		return
	}
	list, err := s.fetcher.Search(c.Request.Context(), q, 30)
	if err != nil {
		fail(c, 502, err)
		return
	}
	ok(c, gin.H{"items": list})
}

// fetchArtistPhoto 将选中的网易云头像下载到本地并返回本地路径
func (s *Server) fetchArtistPhoto(c *gin.Context) {
	var req struct {
		URL string `json:"url"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	local, err := s.fetcher.Download(c.Request.Context(), req.URL, filepath.Join(s.cfg.UploadDir(), uploadArtistsDir), "/uploads/"+uploadArtistsDir, "pick")
	if err != nil {
		if errors.Is(err, artfetch.ErrBadURL) || errors.Is(err, artfetch.ErrBadImage) {
			fail(c, 400, err)
		} else {
			fail(c, 502, err)
		}
		return
	}
	ok(c, gin.H{"url": local})
}

func (s *Server) upload(c *gin.Context) {
	f, err := c.FormFile("file")
	if err != nil {
		fail(c, 400, err)
		return
	}
	ext := strings.ToLower(filepath.Ext(f.Filename))
	if ext != ".jpg" && ext != ".jpeg" && ext != ".png" && ext != ".webp" && ext != ".gif" {
		fail(c, 400, errors.New("仅支持 jpg/png/webp/gif 图片"))
		return
	}
	category := strings.TrimSpace(c.PostForm("category"))
	if category == "" {
		category = uploadImagesDir
	}
	if category != uploadArtistsDir && category != uploadImagesDir {
		fail(c, 400, errors.New("上传分类无效"))
		return
	}
	dir := filepath.Join(s.cfg.UploadDir(), category)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fail(c, 500, err)
		return
	}
	name := fmt.Sprintf("photo_%d_%d%s", os.Getpid(), time.Now().UnixNano(), ext)
	dst := filepath.Join(dir, name)
	if err := c.SaveUploadedFile(f, dst); err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, gin.H{"url": "/uploads/" + category + "/" + name})
}

func (s *Server) listFiles(c *gin.Context) {
	files, err := s.scan.ListFiles(c.Query("dir"))
	if err != nil {
		fail(c, 400, err)
		return
	}
	ok(c, files)
}

func (s *Server) readLRC(c *gin.Context) {
	abs, err := s.store.SongAbsPath(c.Query("path"))
	if err != nil {
		fail(c, 400, err)
		return
	}
	if strings.ToLower(filepath.Ext(abs)) != ".lrc" {
		fail(c, 400, errors.New("仅支持 .lrc 文件"))
		return
	}
	b, err := os.ReadFile(abs)
	if err != nil {
		fail(c, 404, err)
		return
	}
	ok(c, gin.H{"path": c.Query("path"), "text": string(b)})
}

func (s *Server) probe(c *gin.Context) {
	var req struct {
		Path string `json:"path"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	abs, err := s.store.SongAbsPath(req.Path)
	if err != nil {
		fail(c, 400, err)
		return
	}
	p, err := ffmpeg.Probe(s.cfg.FFprobeBin(), abs)
	if err != nil {
		fail(c, 500, err)
		return
	}
	ext := strings.ToLower(filepath.Ext(req.Path))
	mediaType := ffmpeg.MediaType(ext)
	tracks := []model.AudioTrack{}
	if mediaType == "video" {
		tracks = ffmpeg.DefaultAudioTracks(p.AudioStream)
	}
	ok(c, gin.H{"duration": p.Duration, "media_type": mediaType, "audio_tracks": tracks})
}

func (s *Server) startScan(c *gin.Context) {
	var req struct {
		RootID int64 `json:"root_id"`
	}
	// 允许空 body；传 root_id 时仅扫描该目录
	_ = c.ShouldBindJSON(&req)
	if !s.scan.Start(req.RootID) {
		c.JSON(200, gin.H{"started": false, "message": "扫描正在进行中", "status": s.scan.Status()})
		return
	}
	c.JSON(200, gin.H{"started": true, "status": s.scan.Status()})
}

func (s *Server) adminSettings(c *gin.Context) {
	ok(c, gin.H{
		"prepare_count": s.ctrl.PrepareCount(),
		"ffmpeg_path":   s.store.GetSetting("ffmpeg_path"),
		"ffmpeg_bin":    s.cfg.FFmpegBin(),
		"ffprobe_bin":   s.cfg.FFprobeBin(),
	})
}

func (s *Server) updateAdminSettings(c *gin.Context) {
	var req struct {
		PrepareCount *int    `json:"prepare_count"`
		FFmpegPath   *string `json:"ffmpeg_path"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || (req.PrepareCount == nil && req.FFmpegPath == nil) {
		fail(c, 400, errors.New("缺少可更新的设置项"))
		return
	}
	if req.PrepareCount != nil {
		if _, err := s.ctrl.SetPrepareCount(*req.PrepareCount); err != nil {
			fail(c, 400, err)
			return
		}
	}
	if req.FFmpegPath != nil {
		resolved, err := s.cfg.SetFFmpegDir(*req.FFmpegPath)
		if err != nil {
			fail(c, 400, err)
			return
		}
		if err := s.store.SetSetting("ffmpeg_path", resolved); err != nil {
			fail(c, 500, err)
			return
		}
	}
	ok(c, gin.H{
		"prepare_count": s.ctrl.PrepareCount(),
		"ffmpeg_path":   s.store.GetSetting("ffmpeg_path"),
		"ffmpeg_bin":    s.cfg.FFmpegBin(),
		"ffprobe_bin":   s.cfg.FFprobeBin(),
	})
}

// ---------- API 回调配置 ----------

func (s *Server) getWebhooks(c *gin.Context) {
	if s.hooks == nil {
		ok(c, webhook.Config{Enabled: false, URLs: map[string][]string{}})
		return
	}
	ok(c, s.hooks.Config())
}

func (s *Server) saveWebhooks(c *gin.Context) {
	if s.hooks == nil {
		fail(c, 500, errors.New("回调服务未初始化"))
		return
	}
	var cfg webhook.Config
	if err := c.ShouldBindJSON(&cfg); err != nil {
		fail(c, 400, err)
		return
	}
	saved, err := s.hooks.Save(cfg)
	if err != nil {
		fail(c, 400, err)
		return
	}
	ok(c, saved)
}

func (s *Server) testWebhook(c *gin.Context) {
	if s.hooks == nil {
		fail(c, 500, errors.New("回调服务未初始化"))
		return
	}
	var req struct {
		Event string `json:"event"`
	}
	_ = c.ShouldBindJSON(&req)
	if req.Event == "" {
		req.Event = webhook.EventSongEnqueue
	}
	if req.Event != webhook.EventSongEnqueue && req.Event != webhook.EventSongPlay && req.Event != webhook.EventControl {
		fail(c, 400, errors.New("未知事件类型"))
		return
	}
	cfg := s.hooks.Config()
	urls := cfg.URLs[req.Event]
	if !cfg.Enabled || len(urls) == 0 {
		fail(c, 400, errors.New("请先启用并配置该事件的回调地址"))
		return
	}
	s.hooks.Emit(req.Event, map[string]any{
		"test":    true,
		"event":   req.Event,
		"message": "HomeKTV API 回调测试",
	})
	ok(c, gin.H{"sent": len(urls), "event": req.Event})
}

func (s *Server) listSongs(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	size, _ := strconv.Atoi(c.Query("page_size"))
	artistID, _ := strconv.ParseInt(c.Query("artist_id"), 10, 64)
	songs, total, err := s.store.ListSongs(db.SongFilter{
		Keyword:    c.Query("keyword"),
		Initial:    c.Query("initial"),
		ArtistID:   artistID,
		Unassigned: c.Query("unassigned") == "1" || c.Query("unassigned") == "true",
		Language:   c.Query("language"),
		MediaType:  c.Query("media_type"),
		Sort:       c.Query("sort"),
		Page:       page,
		PageSize:   size,
	})
	if err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, gin.H{"items": songs, "total": total, "page": page, "page_size": size})
}

func (s *Server) getSong(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	so, err := s.store.GetSong(id)
	if errors.Is(err, db.ErrNotFound) {
		fail(c, 404, err)
		return
	}
	if err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, so)
}

type songRequest struct {
	Title              string              `json:"title"`
	Path               string              `json:"path"`
	ArtistIDs          []int64             `json:"artist_ids"`
	Languages          []string            `json:"languages"`
	OriginalTrack      *int                `json:"original_track"`
	AccompanimentTrack *int                `json:"accompaniment_track"`
	AudioTracks        []model.AudioTrack  `json:"audio_tracks"`
	AudioSources       []model.AudioSource `json:"audio_sources"`
	LRCPath            string              `json:"lrc_path"`
	LRCText            string              `json:"lrc_text"`
	BgVideoID          *int64              `json:"bg_video_id"`
}

func (s *Server) manualAddSong(c *gin.Context) {
	var req songRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	if req.Path == "" {
		fail(c, 400, errors.New("请选择媒体文件"))
		return
	}
	so, err := s.scan.ImportFile(req.Path, nil)
	if err != nil {
		fail(c, 400, err)
		return
	}
	if req.Title != "" {
		so.Title = req.Title
	}
	if req.ArtistIDs != nil {
		so.ArtistIDs = req.ArtistIDs
	}
	if req.Languages != nil {
		so.Languages = req.Languages
	}
	if req.AudioTracks != nil && len(req.AudioTracks) > 0 {
		so.AudioTracks = req.AudioTracks
	}
	if req.AudioSources != nil && len(req.AudioSources) > 0 {
		so.AudioSources = req.AudioSources
		for i := range so.AudioSources {
			abs, err := s.store.SongAbsPath(so.AudioSources[i].Path)
			if err == nil {
				if sum, err := ffmpeg.HashFile(abs); err == nil {
					so.AudioSources[i].MD5 = sum
					_ = s.store.UpsertFileIndex(sum, so.AudioSources[i].Path, 0)
				}
			}
		}
	}
	if req.OriginalTrack != nil {
		so.OriginalTrack = req.OriginalTrack
	}
	if req.AccompanimentTrack != nil {
		so.AccompanimentTrack = req.AccompanimentTrack
	}
	if req.LRCPath != "" {
		so.LRCPath = req.LRCPath
	}
	if req.LRCText != "" {
		so.LRCText = req.LRCText
	}
	if req.BgVideoID != nil {
		so.BgVideoID = *req.BgVideoID
	}
	if err := s.store.SaveSong(&so); err != nil {
		fail(c, 500, err)
		return
	}
	so, _ = s.store.GetSong(so.ID)
	ok(c, so)
}

func (s *Server) updateSong(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	so, err := s.store.GetSong(id)
	if errors.Is(err, db.ErrNotFound) {
		fail(c, 404, err)
		return
	}
	if err != nil {
		fail(c, 500, err)
		return
	}
	var req songRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	if strings.TrimSpace(req.Title) != "" {
		so.Title = strings.TrimSpace(req.Title)
	}
	if req.ArtistIDs != nil {
		so.ArtistIDs = req.ArtistIDs
	}
	if req.Languages != nil {
		so.Languages = req.Languages
	}
	if req.AudioTracks != nil {
		so.AudioTracks = req.AudioTracks
	}
	if req.AudioSources != nil {
		so.AudioSources = req.AudioSources
		for i := range so.AudioSources {
			if so.AudioSources[i].Path == "" {
				if p, ok := s.store.ResolvePathByMD5(so.AudioSources[i].MD5); ok {
					so.AudioSources[i].Path = p
				}
			}
			if so.AudioSources[i].MD5 == "" && so.AudioSources[i].Path != "" {
				if abs, err := s.store.SongAbsPath(so.AudioSources[i].Path); err == nil {
					if sum, err := ffmpeg.HashFile(abs); err == nil {
						so.AudioSources[i].MD5 = sum
						_ = s.store.UpsertFileIndex(sum, so.AudioSources[i].Path, 0)
					}
				}
			}
		}
	}
	so.OriginalTrack = req.OriginalTrack
	so.AccompanimentTrack = req.AccompanimentTrack
	if req.LRCPath != "" {
		so.LRCPath = req.LRCPath
	}
	if req.LRCText != "" {
		so.LRCText = req.LRCText
	}
	if req.BgVideoID != nil {
		so.BgVideoID = *req.BgVideoID
	}
	if err := s.store.SaveSong(&so); err != nil {
		fail(c, 500, err)
		return
	}
	so, _ = s.store.GetSong(id)
	s.ctrl.EnsurePrepared()
	s.ctrl.Sync()
	s.ctrl.BroadcastBgVideo()
	ok(c, so)
}

func (s *Server) deleteSong(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	if err := s.store.DeleteSong(id); err != nil {
		fail(c, 500, err)
		return
	}
	s.ctrl.EnsurePrepared()
	s.ctrl.Sync()
	ok(c, gin.H{"deleted": id})
}

type batchSongsRequest struct {
	IDs       []int64   `json:"ids"`
	ArtistIDs *[]int64  `json:"artist_ids"`
	Languages *[]string `json:"languages"`
}

func uniqueSongIDs(ids []int64) []int64 {
	seen := map[int64]bool{}
	out := []int64{}
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (s *Server) batchUpdateSongs(c *gin.Context) {
	var req batchSongsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	ids := uniqueSongIDs(req.IDs)
	if len(ids) == 0 {
		fail(c, 400, errors.New("请先选择歌曲"))
		return
	}
	if req.ArtistIDs == nil && req.Languages == nil {
		fail(c, 400, errors.New("没有需要修改的字段"))
		return
	}
	artistIDs := []int64{}
	if req.ArtistIDs != nil {
		list, err := s.store.ListArtists("")
		if err != nil {
			fail(c, 500, err)
			return
		}
		valid := map[int64]bool{}
		for _, a := range list {
			valid[a.ID] = true
		}
		seen := map[int64]bool{}
		for _, id := range *req.ArtistIDs {
			if !valid[id] {
				fail(c, 400, fmt.Errorf("歌手不存在: %d", id))
				return
			}
			if !seen[id] {
				seen[id] = true
				artistIDs = append(artistIDs, id)
			}
		}
	}
	langs := []string{}
	if req.Languages != nil {
		seen := map[string]bool{}
		for _, l := range *req.Languages {
			l = strings.TrimSpace(l)
			if l != "" && !seen[l] {
				seen[l] = true
				langs = append(langs, l)
			}
		}
	}
	n, err := s.store.BatchUpdateSongs(ids, artistIDs, langs, req.ArtistIDs != nil, req.Languages != nil)
	if err != nil {
		fail(c, 500, err)
		return
	}
	s.ctrl.EnsurePrepared()
	s.ctrl.Sync()
	s.ctrl.BroadcastBgVideo()
	ok(c, gin.H{"updated": n})
}

func (s *Server) batchDeleteSongs(c *gin.Context) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	ids := uniqueSongIDs(req.IDs)
	if len(ids) == 0 {
		fail(c, 400, errors.New("请先选择歌曲"))
		return
	}
	n, err := s.store.BatchDeleteSongs(ids)
	if err != nil {
		fail(c, 500, err)
		return
	}
	s.ctrl.EnsurePrepared()
	s.ctrl.Sync()
	ok(c, gin.H{"deleted": n})
}

func (s *Server) meta(c *gin.Context) {
	total, _ := s.store.CountSongs()
	unassigned, _ := s.store.CountUnassignedSongs()
	ok(c, gin.H{
		"languages":             []string{"国语", "粤语", "英语", "日语", "韩语", "闽南语", "其他"},
		"genders":               []string{"male", "female", "band", "group", "unknown"},
		"song_count":            total,
		"unassigned_song_count": unassigned,
		"prepare_count":         s.ctrl.PrepareCount(),
		"tv_online":             s.hub.Count("tv") > 0,
	})
}

// qrcode 生成手机扫码点歌二维码（指向局域网可访问的点歌页）
func (s *Server) qrcode(c *gin.Context) {
	png, err := qrcode.Encode(s.mobileURL(c.Request.Host), qrcode.Medium, 240)
	if err != nil {
		fail(c, 500, err)
		return
	}
	c.Header("Cache-Control", "no-cache")
	c.Data(http.StatusOK, "image/png", png)
}

func (s *Server) mobileURL(host string) string {
	h := strings.TrimSpace(host)
	isLocal := h == "" || strings.HasPrefix(h, "localhost") || strings.HasPrefix(h, "127.0.0.1") ||
		strings.HasPrefix(h, "[::1]") || strings.HasPrefix(h, "::1")
	if !isLocal {
		return "http://" + h + "/"
	}
	port := ""
	if _, p, err := net.SplitHostPort(h); err == nil {
		port = p
	}
	if port == "" {
		_, p, err := net.SplitHostPort(s.cfg.Addr)
		if err == nil {
			port = p
		}
	}
	ip := lanIPv4()
	if ip == "" {
		ip = "127.0.0.1"
	}
	if port != "" {
		h = net.JoinHostPort(ip, port)
	} else {
		h = ip
	}
	return "http://" + h + "/"
}

func lanIPv4() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipNet.IP.To4()
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			// 优先常见局域网地址段
			if ip[0] == 192 && ip[1] == 168 || ip[0] == 10 || (ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31) {
				return ip.String()
			}
		}
	}
	// 兜底取任意非回环 IPv4
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, addr := range addrs {
			if ipNet, ok := addr.(*net.IPNet); ok {
				if ip := ipNet.IP.To4(); ip != nil && !ip.IsLoopback() {
					return ip.String()
				}
			}
		}
	}
	return ""
}

// sanitizeSinger 清洗客户端自报的点歌人身份（不做认证，仅做长度与字符约束）
func sanitizeSinger(name, avatar string) (string, string) {
	name = strings.TrimSpace(name)
	runes := []rune(name)
	if len(runes) > 16 {
		name = string(runes[:16])
	}
	if name == "" {
		name = "手机点歌"
	}
	avatar = strings.TrimSpace(avatar)
	if len(avatar) > 24 {
		avatar = ""
	}
	for _, r := range avatar {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			avatar = ""
			break
		}
	}
	return name, avatar
}

type enqueueRequest struct {
	SongID        int64  `json:"song_id"`
	AddedBy       string `json:"added_by"`
	AddedByAvatar string `json:"added_by_avatar"`
}

func (s *Server) enqueue(c *gin.Context) {
	var req enqueueRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.SongID <= 0 {
		fail(c, 400, errors.New("无效歌曲 ID"))
		return
	}
	name, avatar := sanitizeSinger(req.AddedBy, req.AddedByAvatar)
	if err := s.ctrl.Enqueue(req.SongID, name, avatar); err != nil {
		if errors.Is(err, queue.ErrAlreadyQueued) {
			fail(c, 409, err)
			return
		}
		fail(c, 404, err)
		return
	}
	ok(c, s.ctrl.Snapshot())
}

func (s *Server) playNow(c *gin.Context) {
	var req enqueueRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.SongID <= 0 {
		fail(c, 400, errors.New("无效歌曲 ID"))
		return
	}
	name, avatar := sanitizeSinger(req.AddedBy, req.AddedByAvatar)
	if err := s.ctrl.PlayNow(req.SongID, name, avatar); err != nil {
		fail(c, 404, err)
		return
	}
	ok(c, s.ctrl.Snapshot())
}

func (s *Server) pin(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	if err := s.ctrl.Pin(id); err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, s.ctrl.Snapshot())
}

func (s *Server) playNext(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	if err := s.ctrl.PlayNext(id); err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, s.ctrl.Snapshot())
}

func (s *Server) deleteQueue(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	if err := s.ctrl.Delete(id); err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, s.ctrl.Snapshot())
}

func (s *Server) clearQueue(c *gin.Context) {
	if err := s.ctrl.Clear(); err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, s.ctrl.Snapshot())
}

// 历史已点仅保存在服务进程内存中，重启后自动清空
func (s *Server) listOrderHistory(c *gin.Context) {
	ok(c, s.ctrl.History().List())
}

func (s *Server) clearOrderHistory(c *gin.Context) {
	s.ctrl.History().Clear()
	ok(c, gin.H{"cleared": true})
}

func (s *Server) control(c *gin.Context) {
	var req struct {
		Action        string `json:"action"`
		Value         any    `json:"value"`
		AddedBy       string `json:"added_by"`
		AddedByAvatar string `json:"added_by_avatar"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	name, avatar := sanitizeSinger(req.AddedBy, req.AddedByAvatar)
	if err := s.ctrl.Command(req.Action, req.Value, name, avatar); err != nil {
		fail(c, 400, err)
		return
	}
	ok(c, s.ctrl.Snapshot())
}

// ---------- Ads ----------

func (s *Server) listAds(c *gin.Context) {
	list, err := s.store.ListAds(false)
	if err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, list)
}

func (s *Server) scanAds(c *gin.Context) {
	var req struct {
		RootID int64 `json:"root_id"`
	}
	_ = c.ShouldBindJSON(&req)
	res, err := s.ctrl.AdScanner().Scan(req.RootID)
	if err != nil {
		fail(c, 500, err)
		return
	}
	s.ctrl.OnAdsChanged()
	ok(c, res)
}

func (s *Server) updateAd(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	a, err := s.store.GetAd(id)
	if errors.Is(err, db.ErrNotFound) {
		fail(c, 404, err)
		return
	}
	if err != nil {
		fail(c, 500, err)
		return
	}
	var req struct {
		Title     *string `json:"title"`
		SortOrder *int    `json:"sort_order"`
		Enabled   *bool   `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	if req.Title != nil {
		a.Title = strings.TrimSpace(*req.Title)
	}
	if req.SortOrder != nil {
		a.SortOrder = *req.SortOrder
	}
	if req.Enabled != nil {
		a.Enabled = *req.Enabled
	}
	if err := s.store.SaveAd(&a); err != nil {
		fail(c, 500, err)
		return
	}
	s.ctrl.OnAdsChanged()
	ok(c, a)
}

func (s *Server) deleteAd(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	if err := s.store.DeleteAd(id); err != nil {
		fail(c, 500, err)
		return
	}
	s.ctrl.OnAdsChanged()
	ok(c, gin.H{"deleted": id})
}

// ---------- 顶部滚动文字广告 ----------

func (s *Server) listTickerAds(c *gin.Context) {
	list, err := s.store.ListTickerAds(false)
	if err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, gin.H{"items": list, "settings": s.ctrl.Ticker().Settings()})
}

func (s *Server) createTickerAd(c *gin.Context) {
	var req struct {
		Text      string `json:"text"`
		SortOrder *int   `json:"sort_order"`
		Enabled   *bool  `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		fail(c, 400, fmt.Errorf("广告文字不能为空"))
		return
	}
	a := model.TickerAd{Text: text, Enabled: true}
	if req.SortOrder != nil {
		a.SortOrder = *req.SortOrder
	}
	if req.Enabled != nil {
		a.Enabled = *req.Enabled
	}
	if err := s.store.CreateTickerAd(&a); err != nil {
		fail(c, 500, err)
		return
	}
	s.ctrl.Ticker().NotifyChanged()
	ok(c, a)
}

func (s *Server) updateTickerAd(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	a, err := s.store.GetTickerAd(id)
	if errors.Is(err, db.ErrNotFound) {
		fail(c, 404, err)
		return
	}
	if err != nil {
		fail(c, 500, err)
		return
	}
	var req struct {
		Text      *string `json:"text"`
		SortOrder *int    `json:"sort_order"`
		Enabled   *bool   `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	if req.Text != nil {
		t := strings.TrimSpace(*req.Text)
		if t == "" {
			fail(c, 400, fmt.Errorf("广告文字不能为空"))
			return
		}
		a.Text = t
	}
	if req.SortOrder != nil {
		a.SortOrder = *req.SortOrder
	}
	if req.Enabled != nil {
		a.Enabled = *req.Enabled
	}
	if err := s.store.SaveTickerAd(&a); err != nil {
		fail(c, 500, err)
		return
	}
	s.ctrl.Ticker().NotifyChanged()
	ok(c, a)
}

func (s *Server) reorderTickerAds(c *gin.Context) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	if len(req.IDs) == 0 {
		fail(c, 400, fmt.Errorf("缺少排序列表"))
		return
	}
	if err := s.store.ReorderTickerAds(req.IDs); err != nil {
		fail(c, 500, err)
		return
	}
	s.ctrl.Ticker().NotifyChanged()
	s.listTickerAds(c)
}

func (s *Server) deleteTickerAd(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	if err := s.store.DeleteTickerAd(id); err != nil {
		fail(c, 500, err)
		return
	}
	s.ctrl.Ticker().NotifyChanged()
	ok(c, gin.H{"deleted": id})
}

func (s *Server) updateTickerSettings(c *gin.Context) {
	var req queue.TickerSettings
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	ok(c, s.ctrl.Ticker().SetSettings(req))
}

func (s *Server) pushTickerAd(c *gin.Context) {
	var req struct {
		ID   int64  `json:"id"`
		Text string `json:"text"`
	}
	_ = c.ShouldBindJSON(&req)
	if text := strings.TrimSpace(req.Text); text != "" {
		if !s.ctrl.Ticker().PushText(text) {
			fail(c, 400, fmt.Errorf("推送内容不能为空"))
			return
		}
		ok(c, gin.H{"pushed": gin.H{"text": text, "temporary": true}, "settings": s.ctrl.Ticker().Settings()})
		return
	}
	ad, sent := s.ctrl.Ticker().PushNext(req.ID)
	if !sent {
		fail(c, 400, fmt.Errorf("没有可推送的广告"))
		return
	}
	ok(c, gin.H{"pushed": ad, "settings": s.ctrl.Ticker().Settings()})
}

// ---------- 互动按钮 ----------

type interactionRequest struct {
	Name      string  `json:"name"`
	Danmaku   string  `json:"danmaku"`
	AudioPath *string `json:"audio_path"`
	SortOrder *int    `json:"sort_order"`
	Enabled   *bool   `json:"enabled"`
}

func normalizeInteractionAudio(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", nil
	}
	if !strings.HasPrefix(path, "/uploads/") || strings.Contains(path, "..") || strings.ContainsAny(path, "\\ \t\r\n") {
		return "", fmt.Errorf("音效地址无效，请上传音频文件")
	}
	return path, nil
}

func (s *Server) listEnabledInteractions(c *gin.Context) {
	list, err := s.store.ListInteractions(true)
	if err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, list)
}

func (s *Server) listInteractions(c *gin.Context) {
	list, err := s.store.ListInteractions(false)
	if err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, list)
}

func (s *Server) createInteraction(c *gin.Context) {
	var req interactionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	name, danmaku := strings.TrimSpace(req.Name), strings.TrimSpace(req.Danmaku)
	if name == "" || danmaku == "" {
		fail(c, 400, fmt.Errorf("按钮名称与弹幕内容不能为空"))
		return
	}
	audio := ""
	if req.AudioPath != nil {
		var err error
		audio, err = normalizeInteractionAudio(*req.AudioPath)
		if err != nil {
			fail(c, 400, err)
			return
		}
	}
	a := model.Interaction{Name: name, Danmaku: danmaku, AudioPath: audio, Enabled: true}
	if req.SortOrder != nil {
		a.SortOrder = *req.SortOrder
	}
	if req.Enabled != nil {
		a.Enabled = *req.Enabled
	}
	if err := s.store.SaveInteraction(&a); err != nil {
		fail(c, 500, err)
		return
	}
	s.ctrl.Sync()
	ok(c, a)
}

func (s *Server) updateInteraction(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	a, err := s.store.GetInteraction(id)
	if errors.Is(err, db.ErrNotFound) {
		fail(c, 404, err)
		return
	}
	if err != nil {
		fail(c, 500, err)
		return
	}
	var req interactionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	if strings.TrimSpace(req.Name) != "" {
		a.Name = strings.TrimSpace(req.Name)
	}
	if strings.TrimSpace(req.Danmaku) != "" {
		a.Danmaku = strings.TrimSpace(req.Danmaku)
	}
	if req.AudioPath != nil {
		audio, err := normalizeInteractionAudio(*req.AudioPath)
		if err != nil {
			fail(c, 400, err)
			return
		}
		a.AudioPath = audio
	}
	if req.SortOrder != nil {
		a.SortOrder = *req.SortOrder
	}
	if req.Enabled != nil {
		a.Enabled = *req.Enabled
	}
	if err := s.store.SaveInteraction(&a); err != nil {
		fail(c, 500, err)
		return
	}
	s.ctrl.Sync()
	ok(c, a)
}

func (s *Server) deleteInteraction(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	if err := s.store.DeleteInteraction(id); err != nil {
		fail(c, 500, err)
		return
	}
	s.ctrl.Sync()
	ok(c, gin.H{"deleted": id})
}

// uploadInteractionAudio 上传互动音效（可选，支持常见音频格式，限制 10MB）
func (s *Server) uploadInteractionAudio(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 10<<20)
	f, err := c.FormFile("file")
	if err != nil {
		fail(c, 400, err)
		return
	}
	if f.Size > 10<<20 {
		fail(c, 400, fmt.Errorf("音效文件不能超过 10MB"))
		return
	}
	ext := strings.ToLower(filepath.Ext(f.Filename))
	switch ext {
	case ".mp3", ".wav", ".m4a", ".aac", ".ogg", ".oga", ".flac", ".webm":
	default:
		fail(c, 400, fmt.Errorf("仅支持 mp3/wav/m4a/aac/ogg/flac/webm 音频"))
		return
	}
	dir := filepath.Join(s.cfg.UploadDir(), uploadFXDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fail(c, 500, err)
		return
	}
	name := fmt.Sprintf("fx_%d_%d%s", os.Getpid(), time.Now().UnixNano(), ext)
	if err := c.SaveUploadedFile(f, filepath.Join(dir, name)); err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, gin.H{"url": "/uploads/" + uploadFXDir + "/" + name})
}

func (s *Server) triggerInteraction(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	var req struct {
		AddedBy       string `json:"added_by"`
		AddedByAvatar string `json:"added_by_avatar"`
	}
	_ = c.ShouldBindJSON(&req)
	name, avatar := sanitizeSinger(req.AddedBy, req.AddedByAvatar)
	wait, err := s.ctrl.TriggerInteraction(id, name, avatar)
	if errors.Is(err, queue.ErrInteractionCooldown) {
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error":       fmt.Sprintf("冷却中，%.1f 秒后再试", wait.Seconds()),
			"retry_after": wait.Seconds(),
		})
		return
	}
	if errors.Is(err, db.ErrNotFound) {
		fail(c, 404, err)
		return
	}
	if err != nil {
		fail(c, 400, err)
		return
	}
	ok(c, gin.H{"triggered": true})
}

// ---------- 自定义按钮 ----------

var customButtonClient = &http.Client{Timeout: 5 * time.Second}

var customButtonVarPattern = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_]+)\s*\}\}`)

type customButtonRequest struct {
	Name         string  `json:"name"`
	URL          string  `json:"url"`
	Method       string  `json:"method"`
	BodyTemplate *string `json:"body_template"`
	Cooldown     *int    `json:"cooldown"`
	SortOrder    *int    `json:"sort_order"`
	Enabled      *bool   `json:"enabled"`
}

func validateCustomButtonURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	probe := customButtonVarPattern.ReplaceAllString(raw, "VAR")
	u, err := url.Parse(probe)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("API 地址无效，仅支持 http/https")
	}
	return raw, nil
}

// renderCustomButtonTemplate 将 {{var}} 替换成系统实时变量；
// json 模式对普通字符串做 JSON 转义，_json 结尾的变量直接嵌入原始 JSON；
// url 模式对普通值做百分号编码，_json 结尾按 query 值编码。
func renderCustomButtonTemplate(tpl string, vars map[string]string, mode string) string {
	return customButtonVarPattern.ReplaceAllStringFunc(tpl, func(match string) string {
		sub := customButtonVarPattern.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		key := sub[1]
		val, ok := vars[key]
		if !ok {
			return ""
		}
		if strings.HasSuffix(key, "_json") {
			if mode == "url" {
				return url.QueryEscape(val)
			}
			return val
		}
		switch mode {
		case "json":
			q := strconv.Quote(val)
			return q[1 : len(q)-1]
		case "url":
			return url.PathEscape(val)
		default:
			return val
		}
	})
}

// validateCustomButtonBodyTemplate 校验模板语法：位于引号内的变量按字符串替换，
// 裸变量按数字替换（如 "progress":{{progress}}），_json 变量按 JSON 对象替换。
func validateCustomButtonBodyTemplate(tpl string) error {
	if strings.TrimSpace(tpl) == "" {
		return nil
	}
	probe := map[string]string{}
	for _, loc := range customButtonVarPattern.FindAllStringSubmatchIndex(tpl, -1) {
		key := tpl[loc[2]:loc[3]]
		if strings.HasSuffix(key, "_json") {
			probe[key] = "{}"
			continue
		}
		before := ""
		if loc[0] > 0 {
			before = strings.TrimRight(tpl[:loc[0]], " \t\r\n")
		}
		after := strings.TrimLeft(tpl[loc[1]:], " \t\r\n")
		if strings.HasSuffix(before, "\"") || strings.HasPrefix(after, "\"") {
			probe[key] = "示例"
		} else {
			probe[key] = "123"
		}
	}
	if !json.Valid([]byte(renderCustomButtonTemplate(tpl, probe, "json"))) {
		return fmt.Errorf("POST 请求体模板不是合法 JSON")
	}
	return nil
}

// customButtonVars 汇总当前可引用的系统变量；仅当确有歌曲在播放（或暂停）时填充歌曲变量，
// 空闲/广告模式下不返回最后一首歌的信息
func (s *Server) customButtonVars(b model.CustomButton, operatorName, operatorAvatar string) (map[string]string, *model.Song) {
	snap := s.ctrl.Snapshot()
	now := time.Now()
	// 队列为空、广告模式或未处于播放/暂停状态时，视为没有歌曲在播放
	songActive := !snap.AdMode && len(snap.Queue) > 0 && (snap.State.Playing || snap.State.Paused)
	vars := map[string]string{
		"button_id":            strconv.FormatInt(b.ID, 10),
		"button_name":          b.Name,
		"name":                 b.Name,
		"operator_name":        operatorName,
		"operator_avatar":      operatorAvatar,
		"added_by":             operatorName,
		"added_by_avatar":      operatorAvatar,
		"nickname":             operatorName,
		"avatar":               operatorAvatar,
		"timestamp":            model.Now(),
		"date":                 now.Format("2006-01-02"),
		"time":                 now.Format("15:04:05"),
		"queue_length":         strconv.Itoa(len(snap.Queue)),
		"ad_mode":              strconv.FormatBool(snap.AdMode),
		"progress":             "0",
		"progress_exact":       "0",
		"duration":             "0",
		"volume":               strconv.FormatFloat(snap.State.Volume, 'f', 2, 64),
		"role":                 snap.State.Role,
		"playing":              strconv.FormatBool(snap.State.Playing),
		"paused":               strconv.FormatBool(snap.State.Paused),
		"connected":            strconv.FormatBool(snap.State.Connected),
		"song_added_by":        "",
		"song_added_by_avatar": "",
	}
	if songActive {
		vars["progress"] = fmt.Sprintf("%.0f", snap.State.Progress)
		vars["progress_exact"] = strconv.FormatFloat(snap.State.Progress, 'f', -1, 64)
		vars["duration"] = fmt.Sprintf("%.0f", snap.State.Duration)
	}
	if snap.State.Volume > 0 {
		vars["volume_percent"] = strconv.Itoa(int(snap.State.Volume*100 + 0.5))
	} else {
		vars["volume_percent"] = "0"
	}
	if raw, err := json.Marshal(map[string]any{"name": operatorName, "avatar": operatorAvatar}); err == nil {
		vars["operator_json"] = string(raw)
	}
	if raw, err := json.Marshal(snap.State); err == nil {
		vars["state_json"] = string(raw)
	}

	var curItem, nextItem *model.QueueItem
	if songActive {
		for i := range snap.Queue {
			it := &snap.Queue[i]
			if (snap.State.CurrentSongID > 0 && it.SongID == snap.State.CurrentSongID) ||
				(snap.State.CurrentSongMD5 != "" && it.SongMD5 == snap.State.CurrentSongMD5) {
				curItem = it
				if i+1 < len(snap.Queue) {
					nextItem = &snap.Queue[i+1]
				}
				break
			}
		}
		if curItem == nil {
			curItem = &snap.Queue[0]
			if len(snap.Queue) > 1 {
				nextItem = &snap.Queue[1]
			}
		}
	}
	var curSong *model.Song
	if curItem != nil {
		vars["song_added_by"] = curItem.AddedBy
		vars["song_added_by_avatar"] = curItem.AddedByAvatar
		if curItem.Song != nil {
			curSong = curItem.Song
		}
	}
	if curSong != nil {
		artists := []string{}
		for _, a := range curSong.Artists {
			artists = append(artists, a.Name)
		}
		vars["song_id"] = strconv.FormatInt(curSong.ID, 10)
		vars["song_md5"] = curSong.MD5
		vars["song_title"] = curSong.Title
		vars["song_artist"] = strings.Join(artists, "、")
		vars["song_artists"] = strings.Join(artists, ",")
		vars["song_language"] = strings.Join(curSong.Languages, ",")
		vars["song_duration"] = fmt.Sprintf("%.0f", curSong.Duration)
		vars["song_file_name"] = curSong.FileName
		vars["song_file_path"] = curSong.FilePath
		vars["song_media_type"] = curSong.MediaType
		if snap.State.Duration <= 0 && curSong.Duration > 0 {
			vars["duration"] = fmt.Sprintf("%.0f", curSong.Duration)
		}
		if raw, err := json.Marshal(curSong); err == nil {
			vars["song_json"] = string(raw)
		}
	}
	if nextItem != nil && nextItem.Song != nil {
		vars["next_song_title"] = nextItem.Song.Title
		vars["next_song_added_by"] = nextItem.AddedBy
	}
	return vars, curSong
}

func (s *Server) invokeCustomButton(b model.CustomButton, operatorName, operatorAvatar string) (int, error) {
	vars, curSong := s.customButtonVars(b, operatorName, operatorAvatar)
	method := b.Method
	if method != "GET" {
		method = "POST"
	}
	target := renderCustomButtonTemplate(b.URL, vars, "url")
	var body io.Reader
	if method == "GET" {
		u, err := url.Parse(target)
		if err != nil {
			return 0, err
		}
		q := u.Query()
		defaults := map[string]string{
			"button_id": strconv.FormatInt(b.ID, 10),
			"name":      b.Name,
			"operator":  operatorName,
		}
		for _, k := range []string{"added_by", "song_title", "song_artist", "song_id", "song_md5", "song_added_by", "progress", "duration", "volume", "role", "timestamp"} {
			defaults[k] = vars[k]
		}
		for k, v := range defaults {
			if _, exists := q[k]; !exists {
				q.Set(k, v)
			}
		}
		u.RawQuery = q.Encode()
		target = u.String()
	} else {
		var raw []byte
		if strings.TrimSpace(b.BodyTemplate) != "" {
			raw = []byte(renderCustomButtonTemplate(b.BodyTemplate, vars, "json"))
			if !json.Valid(raw) {
				return 0, fmt.Errorf("请求体模板渲染后不是合法 JSON")
			}
		} else {
			payload := map[string]any{
				"event":     "custom_button",
				"button_id": b.ID,
				"name":      b.Name,
				"timestamp": vars["timestamp"],
				"context":   vars,
			}
			if operatorName != "" || operatorAvatar != "" {
				payload["operator"] = map[string]any{"name": operatorName, "avatar": operatorAvatar}
			}
			if curSong != nil {
				payload["song"] = curSong
			}
			raw, _ = json.Marshal(payload)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, target, body)
	if err != nil {
		return 0, err
	}
	if method == "POST" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-HomeKTV-Button", strconv.FormatInt(b.ID, 10))
	resp, err := customButtonClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	if resp.StatusCode >= 400 {
		return resp.StatusCode, fmt.Errorf("目标接口返回 %d", resp.StatusCode)
	}
	return resp.StatusCode, nil
}

func (s *Server) listCustomButtons(c *gin.Context) {
	list, err := s.store.ListCustomButtons(true)
	if err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, list)
}

func (s *Server) listAdminCustomButtons(c *gin.Context) {
	list, err := s.store.ListCustomButtons(false)
	if err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, list)
}

func (s *Server) createCustomButton(c *gin.Context) {
	var req customButtonRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	u, err := validateCustomButtonURL(req.URL)
	if err != nil || name == "" {
		fail(c, 400, fmt.Errorf("请填写按钮名称与有效的 API 地址"))
		return
	}
	b := model.CustomButton{Name: name, URL: u, Method: strings.ToUpper(strings.TrimSpace(req.Method)), Enabled: true}
	if b.Method != "GET" {
		b.Method = "POST"
	}
	if req.BodyTemplate != nil {
		b.BodyTemplate = strings.TrimSpace(*req.BodyTemplate)
		if err := validateCustomButtonBodyTemplate(b.BodyTemplate); err != nil {
			fail(c, 400, err)
			return
		}
	}
	if req.Cooldown != nil {
		b.Cooldown = *req.Cooldown
	}
	if req.SortOrder != nil {
		b.SortOrder = *req.SortOrder
	}
	if req.Enabled != nil {
		b.Enabled = *req.Enabled
	}
	if err := s.store.SaveCustomButton(&b); err != nil {
		fail(c, 500, err)
		return
	}
	s.ctrl.Sync()
	ok(c, b)
}

func (s *Server) updateCustomButton(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	b, err := s.store.GetCustomButton(id)
	if errors.Is(err, db.ErrNotFound) {
		fail(c, 404, err)
		return
	}
	if err != nil {
		fail(c, 500, err)
		return
	}
	var req customButtonRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	if strings.TrimSpace(req.Name) != "" {
		b.Name = strings.TrimSpace(req.Name)
	}
	if strings.TrimSpace(req.URL) != "" {
		u, err := validateCustomButtonURL(req.URL)
		if err != nil {
			fail(c, 400, err)
			return
		}
		b.URL = u
	}
	if strings.TrimSpace(req.Method) != "" {
		method := strings.ToUpper(strings.TrimSpace(req.Method))
		if method != "GET" {
			method = "POST"
		}
		b.Method = method
	}
	if req.BodyTemplate != nil {
		tpl := strings.TrimSpace(*req.BodyTemplate)
		if err := validateCustomButtonBodyTemplate(tpl); err != nil {
			fail(c, 400, err)
			return
		}
		b.BodyTemplate = tpl
	}
	if req.Cooldown != nil {
		b.Cooldown = *req.Cooldown
	}
	if req.SortOrder != nil {
		b.SortOrder = *req.SortOrder
	}
	if req.Enabled != nil {
		b.Enabled = *req.Enabled
	}
	if err := s.store.SaveCustomButton(&b); err != nil {
		fail(c, 500, err)
		return
	}
	s.ctrl.Sync()
	ok(c, b)
}

func (s *Server) deleteCustomButton(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	if err := s.store.DeleteCustomButton(id); err != nil {
		fail(c, 500, err)
		return
	}
	s.customCooldownMu.Lock()
	delete(s.customCooldown, id)
	s.customCooldownMu.Unlock()
	s.ctrl.Sync()
	ok(c, gin.H{"deleted": id})
}

func (s *Server) triggerCustomButton(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	b, err := s.store.GetCustomButton(id)
	if errors.Is(err, db.ErrNotFound) {
		fail(c, 404, err)
		return
	}
	if err != nil {
		fail(c, 500, err)
		return
	}
	if !b.Enabled {
		fail(c, 400, fmt.Errorf("该按钮已禁用"))
		return
	}
	// 特控按钮冷却校验（全局，与互动按钮一致）
	if b.Cooldown > 0 {
		s.customCooldownMu.Lock()
		now := time.Now()
		if until, ok := s.customCooldown[b.ID]; ok && now.Before(until) {
			wait := until.Sub(now)
			s.customCooldownMu.Unlock()
			c.JSON(http.StatusTooManyRequests, gin.H{
				"error":       fmt.Sprintf("冷却中，%.1f 秒后再试", wait.Seconds()),
				"retry_after": wait.Seconds(),
			})
			return
		}
		s.customCooldown[b.ID] = now.Add(time.Duration(b.Cooldown) * time.Second)
		s.customCooldownMu.Unlock()
	}
	var req struct {
		AddedBy       string `json:"added_by"`
		AddedByAvatar string `json:"added_by_avatar"`
	}
	_ = c.ShouldBindJSON(&req)
	name, avatar := sanitizeSinger(req.AddedBy, req.AddedByAvatar)
	if _, err := s.invokeCustomButton(b, name, avatar); err != nil {
		fail(c, 502, fmt.Errorf("触发失败：%v", err))
		return
	}
	ok(c, gin.H{"triggered": true, "button": b.Name})
}

func (s *Server) testCustomButton(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	b, err := s.store.GetCustomButton(id)
	if errors.Is(err, db.ErrNotFound) {
		fail(c, 404, err)
		return
	}
	if err != nil {
		fail(c, 500, err)
		return
	}
	if _, err := s.invokeCustomButton(b, "后台测试", ""); err != nil {
		fail(c, 502, fmt.Errorf("测试失败：%v", err))
		return
	}
	ok(c, gin.H{"tested": true, "button": b.Name})
}

// ---------- 多曲库 / 开屏广告扫描目录 ----------

type rootOps struct {
	list   func(bool) ([]model.MediaRoot, error)
	get    func(int64) (model.MediaRoot, error)
	save   func(*model.MediaRoot) error
	delete func(int64) error
}

func (s *Server) mediaRootOps() rootOps {
	return rootOps{
		list:   s.store.ListMediaRoots,
		get:    s.store.GetMediaRoot,
		save:   s.store.SaveMediaRoot,
		delete: s.store.DeleteMediaRoot,
	}
}

func (s *Server) adRootOps() rootOps {
	return rootOps{
		list:   s.store.ListAdRoots,
		get:    s.store.GetAdRoot,
		save:   s.store.SaveAdRoot,
		delete: s.store.DeleteAdRoot,
	}
}

func (s *Server) listRoots(c *gin.Context, ops rootOps) {
	list, err := ops.list(false)
	if err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, list)
}

func (s *Server) createRoot(c *gin.Context, ops rootOps) {
	var req struct {
		Path string `json:"path"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	path := strings.TrimSpace(req.Path)
	if path == "" {
		fail(c, 400, errors.New("请填写目录绝对路径"))
		return
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		fail(c, 400, err)
		return
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		fail(c, 400, errors.New("目录不存在或不可访问"))
		return
	}
	list, _ := ops.list(false)
	for _, r := range list {
		if r.Path == abs {
			fail(c, 409, errors.New("该目录已添加"))
			return
		}
	}
	r := model.MediaRoot{Path: abs, Enabled: true, SortOrder: len(list)}
	if err := ops.save(&r); err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, r)
}

func (s *Server) updateRoot(c *gin.Context, ops rootOps) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	r, err := ops.get(id)
	if errors.Is(err, db.ErrNotFound) {
		fail(c, 404, err)
		return
	}
	if err != nil {
		fail(c, 500, err)
		return
	}
	var req struct {
		Path      *string `json:"path"`
		Enabled   *bool   `json:"enabled"`
		SortOrder *int    `json:"sort_order"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	if req.Path != nil {
		abs, err := filepath.Abs(strings.TrimSpace(*req.Path))
		if err != nil {
			fail(c, 400, err)
			return
		}
		info, err := os.Stat(abs)
		if err != nil || !info.IsDir() {
			fail(c, 400, errors.New("目录不存在或不可访问"))
			return
		}
		list, _ := ops.list(false)
		for _, x := range list {
			if x.ID != id && x.Path == abs {
				fail(c, 409, errors.New("该目录已添加"))
				return
			}
		}
		r.Path = abs
	}
	if req.Enabled != nil {
		r.Enabled = *req.Enabled
	}
	if req.SortOrder != nil {
		r.SortOrder = *req.SortOrder
	}
	if err := ops.save(&r); err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, r)
}

func (s *Server) deleteRoot(c *gin.Context, ops rootOps) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	list, _ := ops.list(false)
	found := false
	for _, r := range list {
		if r.ID == id {
			found = true
			break
		}
	}
	if !found {
		fail(c, 404, errors.New("目录不存在"))
		return
	}
	if err := ops.delete(id); err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, gin.H{"deleted": id})
}

func (s *Server) listMediaRoots(c *gin.Context)  { s.listRoots(c, s.mediaRootOps()) }
func (s *Server) createMediaRoot(c *gin.Context) { s.createRoot(c, s.mediaRootOps()) }
func (s *Server) updateMediaRoot(c *gin.Context) { s.updateRoot(c, s.mediaRootOps()) }
func (s *Server) deleteMediaRoot(c *gin.Context) { s.deleteRoot(c, s.mediaRootOps()) }
func (s *Server) listAdRoots(c *gin.Context)     { s.listRoots(c, s.adRootOps()) }
func (s *Server) createAdRoot(c *gin.Context)    { s.createRoot(c, s.adRootOps()) }
func (s *Server) updateAdRoot(c *gin.Context)    { s.updateRoot(c, s.adRootOps()) }
func (s *Server) deleteAdRoot(c *gin.Context)    { s.deleteRoot(c, s.adRootOps()) }

// ---------- 纯音频背景视频素材库 ----------

func (s *Server) listBgVideos(c *gin.Context) {
	list, err := s.store.ListBgVideos(false)
	if err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, list)
}

func (s *Server) uploadBgVideo(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 300<<20)
	f, err := c.FormFile("file")
	if err != nil {
		fail(c, 400, err)
		return
	}
	if f.Size > 300<<20 {
		fail(c, 400, fmt.Errorf("背景视频不能超过 300MB"))
		return
	}
	ext := strings.ToLower(filepath.Ext(f.Filename))
	switch ext {
	case ".mp4", ".mov", ".mkv", ".webm", ".avi", ".m4v", ".ts":
	default:
		fail(c, 400, fmt.Errorf("仅支持 mp4/mov/mkv/webm/avi/m4v/ts 视频"))
		return
	}
	dir := filepath.Join(s.cfg.UploadDir(), uploadBgVideosDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fail(c, 500, err)
		return
	}
	name := fmt.Sprintf("bg_%d_%d%s", os.Getpid(), time.Now().UnixNano(), ext)
	abs := filepath.Join(dir, name)
	if err := c.SaveUploadedFile(f, abs); err != nil {
		fail(c, 500, err)
		return
	}
	probe, err := ffmpeg.Probe(s.cfg.FFprobeBin(), abs)
	if err != nil || probe.VideoStream == nil {
		_ = os.Remove(abs)
		fail(c, 400, fmt.Errorf("无法解析视频流，请确认上传的是有效视频文件"))
		return
	}
	displayName := strings.TrimSpace(c.PostForm("name"))
	if displayName == "" {
		displayName = strings.TrimSuffix(f.Filename, filepath.Ext(f.Filename))
	}
	if len(displayName) > 60 {
		displayName = displayName[:60]
	}
	list, _ := s.store.ListBgVideos(false)
	b := model.BgVideo{
		Name: displayName, FilePath: "uploads/bg-videos/" + name,
		Duration: probe.Duration, Width: probe.VideoStream.Width, Height: probe.VideoStream.Height,
		FileSize: f.Size, SortOrder: len(list), Enabled: true,
	}
	if err := s.store.SaveBgVideo(&b); err != nil {
		_ = os.Remove(abs)
		fail(c, 500, err)
		return
	}
	s.ctrl.Sync()
	s.ctrl.BroadcastBgVideo()
	ok(c, b)
}

func (s *Server) updateBgVideo(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	b, err := s.store.GetBgVideo(id)
	if errors.Is(err, db.ErrNotFound) {
		fail(c, 404, err)
		return
	}
	if err != nil {
		fail(c, 500, err)
		return
	}
	var req struct {
		Name      *string `json:"name"`
		SortOrder *int    `json:"sort_order"`
		Enabled   *bool   `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	if req.Name != nil {
		if n := strings.TrimSpace(*req.Name); n != "" {
			if len(n) > 60 {
				n = n[:60]
			}
			b.Name = n
		}
	}
	if req.SortOrder != nil {
		b.SortOrder = *req.SortOrder
	}
	if req.Enabled != nil {
		b.Enabled = *req.Enabled
	}
	if err := s.store.SaveBgVideo(&b); err != nil {
		fail(c, 500, err)
		return
	}
	s.ctrl.Sync()
	s.ctrl.BroadcastBgVideo()
	ok(c, b)
}

func (s *Server) deleteBgVideo(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	b, err := s.store.GetBgVideo(id)
	if errors.Is(err, db.ErrNotFound) {
		fail(c, 404, err)
		return
	}
	if err != nil {
		fail(c, 500, err)
		return
	}
	if err := s.store.DeleteBgVideo(id); err != nil {
		fail(c, 500, err)
		return
	}
	_ = os.Remove(filepath.Join(s.cfg.DataDir, b.FilePath))
	s.ctrl.Sync()
	s.ctrl.BroadcastBgVideo()
	ok(c, gin.H{"deleted": id})
}

func ok(c *gin.Context, data any) { c.JSON(200, data) }
func fail(c *gin.Context, code int, err error) {
	if strings.Contains(err.Error(), "准备中") {
		code = http.StatusConflict
	}
	c.JSON(code, gin.H{"error": err.Error()})
}
