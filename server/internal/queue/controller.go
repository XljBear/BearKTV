package queue

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"homektv/internal/config"
	"homektv/internal/db"
	"homektv/internal/media"
	"homektv/internal/model"
	"homektv/internal/prep"
	"homektv/internal/webhook"
	"homektv/internal/ws"
)

type AdPlayItem struct {
	ID        int64   `json:"id"`
	MD5       string  `json:"md5"`
	Title     string  `json:"title"`
	MasterURL string  `json:"master_url"`
	Duration  float64 `json:"duration"`
}

const InteractionCooldown = 5 * time.Second

var ErrInteractionCooldown = errors.New("互动冷却中")

type Controller struct {
	cfg                 *config.Config
	store               *db.Store
	hub                 *ws.Hub
	prep                *prep.Manager
	adPrep              *prep.Manager
	adScanner           *media.AdScanner
	ticker              *TickerScheduler
	mu                  sync.Mutex
	sentMD5             string
	upcomingSig         string // 已下发的「下一首预告」签名，避免重复推送
	adModeSent          bool
	adModeActive        atomic.Bool         // 大屏当前是否处于开屏广告模式
	adSentSig           string              // 已下发给大屏的广告列表签名，避免重复下发重启轮播
	primaryTV           string              // 主大屏：由其上报播放进度，其余大屏只接收同步指令
	interactionCooldown map[int64]time.Time // 每个互动按钮的全局冷却截止时间
	hooks               *webhook.Dispatcher // API 回调分发器
	history             *OrderHistory       // 历史已点（仅内存）
}

func (c *Controller) SetWebhook(d *webhook.Dispatcher) { c.hooks = d }

func New(cfg *config.Config, store *db.Store, hub *ws.Hub) *Controller {
	c := &Controller{cfg: cfg, store: store, hub: hub, interactionCooldown: map[int64]time.Time{}, history: &OrderHistory{}}
	c.prep = prep.NewManager(cfg, store, c.onPrepared)
	adCfg := *cfg
	adCfg.PrepareDir = filepath.Join(cfg.PrepareDir, "ads")
	c.adPrep = prep.NewManager(&adCfg, store, c.onAdPrepared)
	c.adPrep.URLPrefix = "/prepared/ads/"
	c.adPrep.PathResolver = store.AdAbsPath
	c.adScanner = media.NewAdScanner(cfg, store)
	c.ticker = newTickerScheduler(c)
	return c
}

func (c *Controller) Manager() *prep.Manager      { return c.prep }
func (c *Controller) AdManager() *prep.Manager    { return c.adPrep }
func (c *Controller) AdScanner() *media.AdScanner { return c.adScanner }
func (c *Controller) Ticker() *TickerScheduler    { return c.ticker }
func (c *Controller) History() *OrderHistory      { return c.history }

type Snapshot struct {
	Queue         []model.QueueItem        `json:"queue"`
	State         model.PlaybackState      `json:"state"`
	Prepared      map[string]prep.Prepared `json:"prepared"`
	Ads           []AdPlayItem             `json:"ads"`
	AdMode        bool                     `json:"ad_mode"`
	Interactions  []model.Interaction      `json:"interactions"`
	CustomButtons []model.CustomButton     `json:"custom_buttons"`
}

func (c *Controller) Snapshot() Snapshot {
	items, _ := c.store.ListQueue()
	state := c.loadState()
	state.Connected = c.hub.Count("tv") > 0
	prepared := map[string]prep.Prepared{}
	for i := range items {
		if p, ok := c.prep.Get(items[i].SongMD5); ok {
			prepared[items[i].SongMD5] = p
			items[i].Prepared = true
		}
	}
	ads := c.AdPlaylist()
	interactions, _ := c.store.ListInteractions(true)
	customButtons, _ := c.store.ListCustomButtons(true)
	// 已下发广告指令，或队列为空且已有就绪广告（大屏即将/正在轮播广告）均视为广告模式
	adMode := c.adModeActive.Load() || (len(items) == 0 && len(ads) > 0)
	return Snapshot{Queue: items, State: state, Prepared: prepared, Ads: ads, AdMode: adMode,
		Interactions: interactions, CustomButtons: customButtons}
}

// TriggerInteraction 校验按钮冷却并向所有大屏广播音效与弹幕，返回剩余冷却时长
func (c *Controller) TriggerInteraction(id int64, addedBy, addedByAvatar string) (time.Duration, error) {
	a, err := c.store.GetInteraction(id)
	if errors.Is(err, db.ErrNotFound) {
		return 0, err
	}
	if err != nil {
		return 0, err
	}
	if !a.Enabled {
		return 0, fmt.Errorf("该互动按钮已禁用")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if until, ok := c.interactionCooldown[id]; ok && now.Before(until) {
		return until.Sub(now), ErrInteractionCooldown
	}
	c.interactionCooldown[id] = now.Add(InteractionCooldown)
	c.hub.Broadcast(ws.Message{Type: "interaction", Payload: map[string]any{
		"id":              a.ID,
		"name":            a.Name,
		"danmaku":         a.Danmaku,
		"audio_url":       a.AudioPath,
		"added_by":        addedBy,
		"added_by_avatar": addedByAvatar,
		"at":              now.Unix(),
	}})
	// 互动点击同样通过「包厢控制事件」回调推送，便于外部系统联动
	c.emitControl("interaction", map[string]any{
		"id":        a.ID,
		"name":      a.Name,
		"danmaku":   a.Danmaku,
		"audio_url": a.AudioPath,
	}, addedBy, addedByAvatar)
	return 0, nil
}

func (c *Controller) inAdMode() bool {
	if c.adModeActive.Load() {
		return true
	}
	items, _ := c.store.ListQueue()
	return len(items) == 0 && len(c.AdPlaylist()) > 0
}

func (c *Controller) Sync() {
	c.hub.Broadcast(ws.Message{Type: "sync", Payload: c.Snapshot()})
}

// BroadcastBgVideo 背景素材变更时通知大屏立即换背景，不重载当前音频
func (c *Controller) BroadcastBgVideo() {
	st := c.loadState()
	bgURL := ""
	if st.CurrentSongID > 0 {
		if so, err := c.store.GetSong(st.CurrentSongID); err == nil && so.MediaType == "audio" {
			if bg, err := c.store.ResolveBgVideoForSong(so); err == nil && bg != nil {
				bgURL = "/" + strings.TrimPrefix(bg.FilePath, "/")
			}
		}
	}
	c.hub.SendToRole("tv", ws.Message{Type: "command", Payload: map[string]any{"action": "bg_video", "value": bgURL}})
}

func (c *Controller) loadState() model.PlaybackState {
	var st model.PlaybackState
	_ = json.Unmarshal([]byte(c.store.GetSetting("state")), &st)
	if st.Volume < 0 {
		st.Volume = 0.8
	}
	if st.Role == "" {
		st.Role = "original"
		if c.store.GetSetting("role") == "accompaniment" {
			st.Role = "accompaniment"
		}
	}
	if st.TrackIndex == 0 && st.Role == "accompaniment" {
		st.TrackIndex = 1
	}
	return st
}

func (c *Controller) saveState(st model.PlaybackState) {
	b, _ := json.Marshal(st)
	_ = c.store.SetSetting("state", string(b))
	_ = c.store.SetSetting("volume", fmt.Sprintf("%.2f", st.Volume))
	_ = c.store.SetSetting("role", st.Role)
}

// clearIdlePlaybackState 队列为空时清理残留的当前歌曲与播放进度，
// 避免进入广告/空闲模式后自定义按钮等接口仍拿到最后一首歌的信息
func (c *Controller) clearIdlePlaybackState() {
	items, _ := c.store.ListQueue()
	if len(items) > 0 {
		return
	}
	st := c.loadState()
	if !st.Playing && !st.Paused && !st.Ended && st.Progress == 0 && st.Duration == 0 &&
		st.CurrentSongID == 0 && st.CurrentSongMD5 == "" {
		return
	}
	st.Playing, st.Paused, st.Ended = false, false, false
	st.Progress, st.Duration = 0, 0
	st.CurrentSongID, st.CurrentSongMD5 = 0, ""
	st.UpdatedAt = model.Now()
	c.saveState(st)
}

// PrepareCount 返回后台可配置的提前准备曲目数（1~20）
func (c *Controller) PrepareCount() int {
	n, err := strconv.Atoi(strings.TrimSpace(c.store.GetSetting("prepare_count")))
	if err != nil || n < 1 {
		n = c.cfg.PrepareCount
	}
	if n < 1 {
		n = 1
	}
	if n > 20 {
		n = 20
	}
	return n
}

// SetPrepareCount 修改提前准备曲目数并立即按新数量补充预处理
func (c *Controller) SetPrepareCount(n int) (int, error) {
	if n < 1 || n > 20 {
		return 0, fmt.Errorf("准备曲目数量需在 1~20 之间")
	}
	if err := c.store.SetSetting("prepare_count", strconv.Itoa(n)); err != nil {
		return 0, err
	}
	c.EnsurePrepared()
	c.Sync()
	return n, nil
}

// EnsurePrepared 提前准备队列前 N 首，并清理已不在队列的本地缓存
func (c *Controller) EnsurePrepared() {
	items, _ := c.store.ListQueue()
	keep := map[string]bool{}
	limit := c.PrepareCount()
	for i, it := range items {
		// 当前曲目与下一首始终提前准备，避免配置较小或插队后出现播放空档
		if (i < limit || i < 2) && it.Song != nil {
			c.prep.Request(*it.Song)
		}
		keep[it.SongMD5] = true
	}
	st := c.loadState()
	if st.CurrentSongMD5 != "" {
		keep[st.CurrentSongMD5] = true
	}
	c.prep.Cleanup(keep)
}

func (c *Controller) onPrepared(md5 string) {
	c.Sync()
	c.maybeSendPlay()
}

// PrepareAds 预处理所有启用的开屏广告，并清理已禁用/删除的广告缓存
func (c *Controller) PrepareAds() {
	ads, _ := c.store.ListAds(true)
	keep := map[string]bool{}
	for _, a := range ads {
		keep[a.MD5] = true
		so := model.Song{
			MD5:       a.MD5,
			Title:     a.Title,
			MediaType: "video",
			FilePath:  a.FilePath,
			FileName:  a.FileName,
			Duration:  a.Duration,
		}
		c.adPrep.Request(so)
	}
	c.adPrep.Cleanup(keep)
}

func (c *Controller) AdPlaylist() []AdPlayItem {
	ads, _ := c.store.ListAds(true)
	out := []AdPlayItem{}
	for _, a := range ads {
		if p, ok := c.adPrep.Get(a.MD5); ok {
			out = append(out, AdPlayItem{
				ID: a.ID, MD5: a.MD5, Title: a.Title,
				MasterURL: p.MasterURL, Duration: a.Duration,
			})
		}
	}
	return out
}

func (c *Controller) onAdPrepared(md5 string) {
	c.Sync()
	c.mu.Lock()
	inAd := c.adModeSent
	c.mu.Unlock()
	if inAd || c.hub.Count("tv") > 0 {
		items, _ := c.store.ListQueue()
		if len(items) == 0 {
			c.sendAds()
		}
	}
}

// OnAdsChanged 广告扫描/排序/启停变更后立即刷新广告缓存与大屏播放
func (c *Controller) OnAdsChanged() {
	c.PrepareAds()
	c.mu.Lock()
	c.adModeSent = false
	c.adSentSig = ""
	c.mu.Unlock()
	c.Sync()
	items, _ := c.store.ListQueue()
	if len(items) == 0 && c.hub.Count("tv") > 0 {
		c.sendAds()
	}
}

// sendAds 向所有大屏下发循环播放开屏广告指令
func (c *Controller) sendAds() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sendAdsLocked()
}

// sendAdsLocked 调用方需持有 c.mu
func (c *Controller) sendAdsLocked() {
	if c.hub.Count("tv") == 0 {
		return
	}
	c.clearIdlePlaybackState()
	enabled, _ := c.store.ListAds(true)
	list := c.AdPlaylist()
	if len(list) == 0 {
		if len(enabled) > 0 {
			// 尚未有就绪广告：异步重建，不能在持锁期间同步调用 PrepareAds（会死锁）
			go c.PrepareAds()
			return
		}
		c.hub.SendToRole("tv", ws.Message{Type: "command", Payload: map[string]any{"action": "stop"}})
		c.adModeSent, c.adSentSig = false, ""
		c.adModeActive.Store(false)
		return
	}
	sig := make([]string, 0, len(list))
	for _, a := range list {
		sig = append(sig, a.MD5)
	}
	sigStr := strings.Join(sig, ",")
	if c.adModeSent && c.adSentSig == sigStr {
		return // 列表未变化，不重复下发，避免电视端重启广告轮播
	}
	c.hub.SendToRole("tv", ws.Message{Type: "play_ads", Payload: map[string]any{"ads": list}})
	c.adModeSent, c.adSentSig = true, sigStr
	c.adModeActive.Store(true)
}

// WaitAdsReady 启动时阻塞等待至少一个启用广告转码成功，返回就绪数、启用总数、是否成功
func (c *Controller) WaitAdsReady(timeout time.Duration) (int, int, bool) {
	enabled, _ := c.store.ListAds(true)
	if len(enabled) == 0 {
		return 0, 0, true
	}
	c.PrepareAds()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		ready := c.AdPlaylist()
		if len(ready) >= 1 {
			return len(ready), len(enabled), true
		}
		time.Sleep(500 * time.Millisecond)
	}
	return 0, len(enabled), false
}

func (c *Controller) OnClientConnect(role string, client *ws.Client) {
	if role == "tv" {
		c.mu.Lock()
		if c.primaryTV == "" {
			c.primaryTV = client.ID
		}
		c.mu.Unlock()
		c.Sync()
		// 每次大屏接入/刷新都按当前队列或广告与实时进度同步，
		// 不能走 maybeSendPlay 的 sentMD5 去重，否则刷新后不会恢复播放
		c.syncTV(client)
		return
	}
	c.Sync()
}

func (c *Controller) OnClientDisconnect(role string, client *ws.Client) {
	if role != "tv" {
		return
	}
	c.mu.Lock()
	wasPrimary := c.primaryTV == client.ID
	if wasPrimary {
		tvs := c.hub.RoleClients("tv")
		if len(tvs) > 0 {
			c.primaryTV = tvs[0].ID
		} else {
			c.primaryTV = ""
			c.sentMD5 = ""
		}
	}
	c.mu.Unlock()
	if wasPrimary {
		tvs := c.hub.RoleClients("tv")
		if len(tvs) > 0 {
			c.syncTV(tvs[0])
		}
		c.Sync()
	}
}

func (c *Controller) buildPlayPayload(head model.QueueItem, p prep.Prepared, st model.PlaybackState) map[string]any {
	role := st.Role
	if role != "accompaniment" {
		role = "original"
	}
	// 纯音频的背景视频只下发地址，由大屏独立循环播放，不参与服务端转码
	bgURL := ""
	if head.Song != nil && head.Song.MediaType == "audio" {
		if bg, err := c.store.ResolveBgVideoForSong(*head.Song); err == nil && bg != nil {
			bgURL = "/" + strings.TrimPrefix(bg.FilePath, "/")
		}
	}
	return map[string]any{
		"queue_id":        head.ID,
		"song_id":         head.SongID,
		"song_md5":        head.SongMD5,
		"title":           head.Song.Title,
		"artists":         head.Song.Artists,
		"media_type":      head.Song.MediaType,
		"bg_video_url":    bgURL,
		"added_by":        head.AddedBy,
		"added_by_avatar": head.AddedByAvatar,
		"master_url":      p.MasterURL,
		"tracks":          p.Tracks,
		"role":            role,
		"volume":          st.Volume,
		"duration":        head.Song.Duration,
		"lrc":             head.Song.LRCText,
		"progress":        st.Progress,
		"paused":          st.Paused,
	}
}

// ---------- API 回调事件 ----------

func (c *Controller) emitEnqueue(it model.QueueItem) {
	if c.hooks == nil || !c.hooks.Enabled() {
		return
	}
	items, _ := c.store.ListQueue()
	c.hooks.Emit(webhook.EventSongEnqueue, map[string]any{
		"queue_id":        it.ID,
		"song":            it.Song,
		"added_by":        it.AddedBy,
		"added_by_avatar": it.AddedByAvatar,
		"queue_length":    len(items),
		"created_at":      it.CreatedAt,
	})
}

func (c *Controller) songPlayPayload() (bool, map[string]any) {
	st := c.loadState()
	if !st.Playing || st.Paused || st.Ended || st.CurrentSongMD5 == "" {
		return false, nil
	}
	items, _ := c.store.ListQueue()
	if len(items) == 0 || items[0].SongMD5 != st.CurrentSongMD5 {
		return false, nil
	}
	head := items[0]
	return true, map[string]any{
		"queue_id":        head.ID,
		"song":            head.Song,
		"added_by":        head.AddedBy,
		"added_by_avatar": head.AddedByAvatar,
		"progress":        st.Progress, // 当前播放秒数
		"duration":        st.Duration,
		"volume":          st.Volume,
		"role":            st.Role,
		"paused":          st.Paused,
	}
}

// StartWebhookPlayTicker 歌曲播放期间每秒推送一次播放进度回调
func (c *Controller) StartWebhookPlayTicker() {
	go func() {
		t := time.NewTicker(time.Second)
		for range t.C {
			if c.hooks == nil || !c.hooks.Enabled() {
				continue
			}
			if ok, payload := c.songPlayPayload(); ok {
				c.hooks.Emit(webhook.EventSongPlay, payload)
			}
		}
	}()
}

func (c *Controller) emitControl(action string, value any, operator ...string) {
	if c.hooks == nil || !c.hooks.Enabled() {
		return
	}
	st := c.loadState()
	items, _ := c.store.ListQueue()
	var head *model.QueueItem
	if len(items) > 0 {
		head = &items[0]
	}
	op := map[string]any{}
	if len(operator) > 0 && operator[0] != "" {
		op["name"] = operator[0]
	}
	if len(operator) > 1 && operator[1] != "" {
		op["avatar"] = operator[1]
	}
	c.hooks.Emit(webhook.EventControl, map[string]any{
		"action":       action,
		"value":        value,
		"operator":     op,
		"current_song": head,
		"state": map[string]any{
			"playing":  st.Playing,
			"paused":   st.Paused,
			"volume":   st.Volume,
			"role":     st.Role,
			"progress": st.Progress,
		},
	})
}

// sendAdsToClient 向单个新接入大屏单独下发广告列表，不受全局签名去重影响
func (c *Controller) sendAdsToClient(client *ws.Client) {
	if client == nil {
		return
	}
	list := c.AdPlaylist()
	if len(list) == 0 {
		enabled, _ := c.store.ListAds(true)
		if len(enabled) > 0 {
			go c.PrepareAds()
		} else {
			c.hub.SendToClient(client, ws.Message{Type: "command", Payload: map[string]any{"action": "stop"}})
		}
		return
	}
	c.hub.SendToClient(client, ws.Message{Type: "play_ads", Payload: map[string]any{"ads": list}})
	c.adModeActive.Store(true)
}

// syncTV 向单个大屏下发当前曲目与实时进度（不改动全局播放状态）
func (c *Controller) syncTV(client *ws.Client) {
	if client == nil {
		return
	}
	items, _ := c.store.ListQueue()
	if len(items) == 0 {
		c.sendAdsToClient(client)
		return
	}
	head := items[0]
	if head.Song == nil {
		return
	}
	p, ok := c.prep.Get(head.SongMD5)
	if !ok {
		return
	}
	st := c.loadState()
	// 只有同一曲目时沿用进度，避免切歌后沿用上一首的进度
	if st.CurrentSongMD5 != head.SongMD5 {
		st.Progress, st.Paused = 0, false
	}
	c.hub.SendToClient(client, ws.Message{Type: "play", Payload: c.buildPlayPayload(head, p, st)})
	c.mu.Lock()
	c.sentMD5 = head.SongMD5
	c.mu.Unlock()
}

// maybeSendPlay 若队首已准备就绪且 TV 在线，则向所有大屏下发播放指令
func (c *Controller) maybeSendPlay() {
	c.mu.Lock()
	defer c.mu.Unlock()
	items, _ := c.store.ListQueue()
	if len(items) == 0 {
		c.sentMD5 = ""
		c.clearIdlePlaybackState()
		c.sendAdsLocked()
		return
	}
	if c.hub.Count("tv") == 0 {
		return
	}
	head := items[0]
	if head.Song == nil {
		return
	}
	p, ok := c.prep.Get(head.SongMD5)
	if !ok || c.sentMD5 == head.SongMD5 {
		return
	}
	c.adModeSent = false
	c.adModeActive.Store(false)
	c.upcomingSig = ""
	st := c.loadState()
	role := st.Role
	if role != "accompaniment" {
		role = "original"
	}
	st.Progress, st.Paused, st.Ended = 0, false, false
	payload := c.buildPlayPayload(head, p, st)
	c.hub.SendToRole("tv", ws.Message{Type: "play", Payload: payload})
	c.sentMD5 = head.SongMD5
	st.CurrentSongID, st.CurrentSongMD5 = head.SongID, head.SongMD5
	st.Playing = true
	st.Role, st.TrackIndex = role, map[string]int{"original": 0, "accompaniment": 1}[role]
	c.saveState(st)
	c.Sync()
}

// Advance 播放结束或切歌：移除队首，触发缓存清理与下一首播放
func (c *Controller) Advance() error {
	c.mu.Lock()
	items, _ := c.store.ListQueue()
	// 队列还有后续曲目时，未准备就绪不允许切歌；只剩最后一首时允许直接切掉并恢复广告
	if len(items) > 1 {
		if _, ok := c.prep.Get(items[0].SongMD5); !ok {
			c.mu.Unlock()
			return fmt.Errorf("当前曲目准备中，暂不能切歌")
		}
	}
	head, ok, err := c.store.PopQueueHead()
	if err != nil {
		c.mu.Unlock()
		return err
	}
	if ok {
		_, _ = c.store.Exec("UPDATE songs SET play_count=play_count+1 WHERE id=?", head.SongID)
	}
	c.sentMD5 = ""
	st := c.loadState()
	st.CurrentSongID, st.CurrentSongMD5, st.Playing, st.Paused, st.Ended, st.Progress = 0, "", false, false, false, 0
	c.saveState(st)
	c.mu.Unlock()

	c.EnsurePrepared()
	c.maybeSendPlay()
	c.Sync()
	return nil
}

var ErrAlreadyQueued = errors.New("该歌曲已在点歌列表中")

func (c *Controller) Enqueue(songID int64, addedBy, addedByAvatar string) error {
	items, _ := c.store.ListQueue()
	for _, it := range items {
		if it.SongID == songID {
			return ErrAlreadyQueued
		}
	}
	it, err := c.store.Enqueue(songID, addedBy, addedByAvatar)
	if err != nil {
		return err
	}
	title, artists := "", ""
	if it.Song != nil {
		title = it.Song.Title
		for i, a := range it.Song.Artists {
			if i > 0 {
				artists += " / "
			}
			artists += a.Name
		}
	}
	c.history.Record(it.SongID, title, artists, addedBy, addedByAvatar)
	c.emitEnqueue(it)
	c.EnsurePrepared()
	c.maybeSendPlay()
	c.Sync()
	return nil
}

func (c *Controller) PlayNow(songID int64, addedBy, addedByAvatar string) error {
	it, err := c.store.Enqueue(songID, addedBy, addedByAvatar)
	if err != nil {
		return err
	}
	c.emitEnqueue(it)
	if err := c.store.PinQueueItem(it.ID); err != nil {
		return err
	}
	return c.Advance()
}

func (c *Controller) Pin(id int64) error {
	items, _ := c.store.ListQueue()
	for _, it := range items {
		if it.ID == id {
			if _, ok := c.prep.Get(it.SongMD5); !ok {
				return fmt.Errorf("曲目准备中，暂不能置顶")
			}
		}
	}
	if err := c.store.PinQueueItem(id); err != nil {
		return err
	}
	c.EnsurePrepared()
	c.Sync()
	return nil
}

// PlayNext 插队：把曲目移到当前播放曲目之后，不打断当前播放；
// 插队后若新位置有未就绪曲目，立刻触发预处理，不等下一轮调度
func (c *Controller) PlayNext(id int64) error {
	if err := c.store.PlayNextQueueItem(id); err != nil {
		return err
	}
	c.EnsurePrepared()
	c.Sync()
	return nil
}

func (c *Controller) Delete(id int64) error {
	if err := c.store.DeleteQueueItem(id); err != nil {
		return err
	}
	c.EnsurePrepared()
	c.maybeSendPlay()
	c.Sync()
	return nil
}

func (c *Controller) Clear() error {
	if err := c.store.ClearQueue(); err != nil {
		return err
	}
	c.mu.Lock()
	c.sentMD5 = ""
	c.mu.Unlock()
	c.EnsurePrepared()
	c.maybeSendPlay()
	c.Sync()
	return nil
}

// Command 处理手机端下发的播放控制（operator 为可选的操作人昵称与形象）
func (c *Controller) Command(action string, value any, operator ...string) error {
	// 开屏广告播放期间，不允许暂停/播放/原唱伴奏/重唱，仅允许音量、静音与切到下一广告
	switch action {
	case "pause", "resume", "toggle_play", "role", "seek":
		if c.inAdMode() {
			return fmt.Errorf("开屏广告播放中，暂不支持此操作")
		}
	}
	st := c.loadState()
	switch action {
	case "pause":
		st.Playing, st.Paused = false, true
	case "resume":
		st.Playing, st.Paused = true, false
	case "toggle_play":
		if st.Paused || !st.Playing {
			st.Playing, st.Paused = true, false
		} else {
			st.Playing, st.Paused = false, true
		}
	case "skip":
		items, _ := c.store.ListQueue()
		if len(items) == 0 {
			// 广告模式下切到下一广告
			c.hub.SendToRole("tv", ws.Message{Type: "command", Payload: map[string]any{"action": "skip"}})
			c.emitControl(action, value, operator...)
			return nil
		}
		return c.Advance()
	case "volume":
		v, ok := toFloat(value)
		if !ok {
			return fmt.Errorf("invalid volume")
		}
		if v < 0 {
			v = 0
		}
		if v > 1 {
			v = 1
		}
		st.Volume = v
	case "mute":
		b, _ := value.(bool)
		if b {
			st.Volume = 0
		} else if st.Volume <= 0 {
			st.Volume = 0.8
		}
	case "role":
		role, _ := value.(string)
		if role != "original" && role != "accompaniment" {
			return fmt.Errorf("invalid role")
		}
		st.Role = role
		if role == "original" {
			st.TrackIndex = 0
		} else {
			st.TrackIndex = 1
		}
	case "seek":
		v, ok := toFloat(value)
		if !ok {
			return fmt.Errorf("invalid seek")
		}
		st.Progress = v
	default:
		return fmt.Errorf("unknown action: %s", action)
	}
	c.saveState(st)
	c.hub.SendToRole("tv", ws.Message{Type: "command", Payload: map[string]any{"action": action, "value": value}})
	c.emitControl(action, value, operator...)
	c.Sync()
	return nil
}

func (c *Controller) OnMessage(role string, client *ws.Client, data []byte) {
	if role != "tv" {
		return
	}
	var msg struct {
		Type    string         `json:"type"`
		Payload map[string]any `json:"payload"`
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		return
	}
	if msg.Type == "upcoming_request" && msg.Payload != nil {
		// 大屏按自身实际视频时长/进度请求预告，避免 HLS 时长与曲库时长偏差导致漏发
		st := c.loadState()
		if v, ok := toFloat(msg.Payload["progress"]); ok {
			st.Progress = v
		}
		if v, ok := toFloat(msg.Payload["duration"]); ok {
			st.Duration = v
		}
		if v, ok := msg.Payload["song_md5"].(string); ok {
			st.CurrentSongMD5 = v
		}
		st.Ended, st.Paused, st.Playing = false, false, true
		c.maybeSendUpcoming(st)
		return
	}
	if msg.Type == "state" && msg.Payload != nil {
		if ad, _ := msg.Payload["ad"].(bool); ad {
			c.clearIdlePlaybackState()
			return // 广告播放状态不覆盖歌曲播放状态
		}
		c.mu.Lock()
		if c.primaryTV == "" {
			c.primaryTV = client.ID
		}
		isPrimary := c.primaryTV == client.ID
		c.mu.Unlock()
		// 多个大屏同时在线时，仅主大屏的状态作为全局状态，避免互相覆盖
		if isPrimary {
			c.OnTVState(msg.Payload)
		}
	}
}

// OnTVState 接收主 TV 播放器实时上报的状态
func (c *Controller) OnTVState(payload map[string]any) {
	st := c.loadState()
	if v, ok := payload["playing"].(bool); ok {
		st.Playing = v
	}
	if v, ok := payload["paused"].(bool); ok {
		st.Paused = v
	}
	if v, ok := payload["ended"].(bool); ok {
		st.Ended = v
	}
	if v, ok := toFloat(payload["progress"]); ok {
		st.Progress = v
	}
	if v, ok := toFloat(payload["duration"]); ok {
		st.Duration = v
	}
	if v, ok := toFloat(payload["volume"]); ok {
		st.Volume = v
	}
	if v, ok := toFloat(payload["track_index"]); ok {
		st.TrackIndex = int(v)
	}
	if v, ok := payload["role"].(string); ok && (v == "original" || v == "accompaniment") {
		st.Role = v
	}
	if v, ok := payload["song_id"].(float64); ok {
		st.CurrentSongID = int64(v)
	}
	if v, ok := payload["song_md5"].(string); ok {
		st.CurrentSongMD5 = v
	}
	st.UpdatedAt = model.Now()
	c.saveState(st)
	c.clearIdlePlaybackState()
	ended := st.Ended
	c.Sync()
	c.maybeSendUpcoming(st)
	if ended {
		// 防止旧曲目重复上报 ended 造成误切歌
		items, _ := c.store.ListQueue()
		if len(items) > 0 && st.CurrentSongMD5 != "" && items[0].SongMD5 == st.CurrentSongMD5 {
			st.Ended = false
			c.saveState(st)
			_ = c.Advance()
		}
	}
}

// maybeSendUpcoming 歌曲临近结束（剩余 25 秒内）时预告下一首；无下一首时下发提醒
func (c *Controller) maybeSendUpcoming(st model.PlaybackState) {
	if st.Ended || st.Paused || !st.Playing || st.CurrentSongMD5 == "" {
		return
	}
	if st.Duration <= 0 || st.Progress < 0 {
		return
	}
	remain := st.Duration - st.Progress
	if remain <= 0 || remain > 25 {
		return
	}
	items, _ := c.store.ListQueue()
	if len(items) == 0 || items[0].SongMD5 != st.CurrentSongMD5 {
		return
	}
	nextID := int64(0)
	if len(items) > 1 {
		nextID = items[1].ID
	}
	sig := fmt.Sprintf("%s|%d", st.CurrentSongMD5, nextID)
	c.mu.Lock()
	if c.upcomingSig == sig {
		c.mu.Unlock()
		return
	}
	c.upcomingSig = sig
	c.mu.Unlock()
	payload := map[string]any{"has_next": false}
	if len(items) > 1 && items[1].Song != nil {
		so := items[1].Song
		next := items[1]
		payload = map[string]any{
			"has_next":        true,
			"title":           so.Title,
			"artists":         so.Artists,
			"duration":        so.Duration,
			"added_by":        next.AddedBy,
			"added_by_avatar": next.AddedByAvatar,
		}
	}
	c.hub.SendToRole("tv", ws.Message{Type: "upcoming", Payload: payload})
}

// WatchAds 定期补建缺失的广告缓存，避免偶发转码失败后长期不播放广告
func (c *Controller) WatchAds() {
	ticker := time.NewTicker(10 * time.Second)
	for range ticker.C {
		items, _ := c.store.ListQueue()
		if len(items) > 0 {
			continue
		}
		enabled, _ := c.store.ListAds(true)
		if len(enabled) == 0 {
			continue
		}
		if len(c.AdPlaylist()) < len(enabled) {
			c.PrepareAds()
			c.sendAds()
		}
	}
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}
