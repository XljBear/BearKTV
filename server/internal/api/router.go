package api

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/skip2/go-qrcode"

	"homektv/internal/auth"
	"homektv/internal/config"
	"homektv/internal/db"
	"homektv/internal/ffmpeg"
	"homektv/internal/media"
	"homektv/internal/model"
	"homektv/internal/queue"
	"homektv/internal/ws"
)

type Server struct {
	cfg   *config.Config
	store *db.Store
	auth  *auth.Manager
	scan  *media.Scanner
	ctrl  *queue.Controller
	hub   *ws.Hub
}

func New(cfg *config.Config, store *db.Store, authMgr *auth.Manager, scanner *media.Scanner, ctrl *queue.Controller, hub *ws.Hub) *Server {
	return &Server{cfg: cfg, store: store, auth: authMgr, scan: scanner, ctrl: ctrl, hub: hub}
}

func (s *Server) Router() *gin.Engine {
	r := gin.Default()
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
		api.POST("/control", s.control)
		api.GET("/interactions", s.listEnabledInteractions)
		api.POST("/interactions/:id/trigger", s.triggerInteraction)
		api.GET("/ws", s.hub.ServeWS(s.ctrl.OnClientConnect, s.ctrl.OnMessage, s.ctrl.OnClientDisconnect))

		// 后台管理（需登录）
		admin := api.Group("/admin", s.auth.Middleware())
		{
			admin.POST("/artists", s.createArtist)
			admin.PUT("/artists/:id", s.updateArtist)
			admin.DELETE("/artists/:id", s.deleteArtist)
			admin.POST("/upload", s.upload)
			admin.GET("/files", s.listFiles)
			admin.GET("/lrc", s.readLRC)
			admin.POST("/probe", s.probe)
			admin.POST("/scan/start", s.startScan)
			admin.GET("/scan/status", func(c *gin.Context) { c.JSON(200, s.scan.Status()) })
			admin.GET("/settings", s.adminSettings)
			admin.PUT("/settings", s.updateAdminSettings)
			admin.POST("/songs", s.manualAddSong)
			admin.PUT("/songs/:id", s.updateSong)
			admin.DELETE("/songs/:id", s.deleteSong)
			admin.GET("/ads", s.listAds)
			admin.POST("/ads/scan", s.scanAds)
			admin.PUT("/ads/:id", s.updateAd)
			admin.DELETE("/ads/:id", s.deleteAd)
			admin.GET("/ticker-ads", s.listTickerAds)
			admin.POST("/ticker-ads", s.createTickerAd)
			admin.POST("/ticker-ads/push", s.pushTickerAd)
			admin.PUT("/ticker-ads/settings", s.updateTickerSettings)
			admin.PUT("/ticker-ads/:id", s.updateTickerAd)
			admin.DELETE("/ticker-ads/:id", s.deleteTickerAd)
			admin.GET("/interactions", s.listInteractions)
			admin.POST("/interactions", s.createInteraction)
			admin.POST("/interactions/upload-audio", s.uploadInteractionAudio)
			admin.PUT("/interactions/:id", s.updateInteraction)
			admin.DELETE("/interactions/:id", s.deleteInteraction)
		}
	}

	// 前端三端页面（入口 HTML 禁用缓存，确保刷新总能拿到最新资源 hash）
	dist := s.cfg.WebDistDir()
	servePage := func(c *gin.Context, name string) {
		c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
		c.Header("Pragma", "no-cache")
		c.File(filepath.Join(dist, name))
	}
	r.Static("/assets", filepath.Join(dist, "assets"))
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
	list, err := s.store.ListArtists(c.Query("keyword"))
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
	if err := s.store.DeleteArtist(id); err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, gin.H{"deleted": id})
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
	name := fmt.Sprintf("photo_%d_%d%s", os.Getpid(), time.Now().UnixNano(), ext)
	dst := filepath.Join(s.cfg.UploadDir(), name)
	if err := c.SaveUploadedFile(f, dst); err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, gin.H{"url": "/uploads/" + name})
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
	p, err := ffmpeg.Probe(s.cfg.FFprobe, abs)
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
	if !s.scan.Start() {
		c.JSON(200, gin.H{"started": false, "message": "扫描正在进行中", "status": s.scan.Status()})
		return
	}
	c.JSON(200, gin.H{"started": true, "status": s.scan.Status()})
}

func (s *Server) adminSettings(c *gin.Context) {
	ok(c, gin.H{"prepare_count": s.ctrl.PrepareCount()})
}

func (s *Server) updateAdminSettings(c *gin.Context) {
	var req struct {
		PrepareCount *int `json:"prepare_count"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.PrepareCount == nil {
		fail(c, 400, errors.New("缺少 prepare_count"))
		return
	}
	n, err := s.ctrl.SetPrepareCount(*req.PrepareCount)
	if err != nil {
		fail(c, 400, err)
		return
	}
	ok(c, gin.H{"prepare_count": n})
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
	if err := s.store.SaveSong(&so); err != nil {
		fail(c, 500, err)
		return
	}
	so, _ = s.store.GetSong(id)
	s.ctrl.Sync()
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

func (s *Server) meta(c *gin.Context) {
	total, _ := s.store.CountSongs()
	unassigned, _ := s.store.CountUnassignedSongs()
	ok(c, gin.H{
		"languages":             []string{"国语", "粤语", "英语", "日语", "韩语", "闽南语", "其他"},
		"genders":               []string{"male", "female", "band", "group", "unknown"},
		"song_count":            total,
		"unassigned_song_count": unassigned,
		"media_root":            s.cfg.MediaRoot,
		"prepare_count":         s.ctrl.PrepareCount(),
		"tv_online":             s.hub.Count("tv") > 0,
		"ad_dir":                s.cfg.AdDir,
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

func (s *Server) control(c *gin.Context) {
	var req struct {
		Action string `json:"action"`
		Value  any    `json:"value"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, err)
		return
	}
	if err := s.ctrl.Command(req.Action, req.Value); err != nil {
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
	res, err := s.ctrl.AdScanner().Scan()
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
	Name      string `json:"name"`
	Danmaku   string `json:"danmaku"`
	AudioPath string `json:"audio_path"`
	SortOrder *int   `json:"sort_order"`
	Enabled   *bool  `json:"enabled"`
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
	audio, err := normalizeInteractionAudio(req.AudioPath)
	if err != nil {
		fail(c, 400, err)
		return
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
	audio, err := normalizeInteractionAudio(req.AudioPath)
	if err != nil {
		fail(c, 400, err)
		return
	}
	a.AudioPath = audio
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
	name := fmt.Sprintf("fx_%d_%d%s", os.Getpid(), time.Now().UnixNano(), ext)
	if err := c.SaveUploadedFile(f, filepath.Join(s.cfg.UploadDir(), name)); err != nil {
		fail(c, 500, err)
		return
	}
	ok(c, gin.H{"url": "/uploads/" + name})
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

func ok(c *gin.Context, data any) { c.JSON(200, data) }
func fail(c *gin.Context, code int, err error) {
	if strings.Contains(err.Error(), "准备中") {
		code = http.StatusConflict
	}
	c.JSON(code, gin.H{"error": err.Error()})
}
