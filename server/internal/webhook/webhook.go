package webhook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"homektv/internal/db"
	"homektv/internal/model"
)

const (
	EventSongEnqueue = "song_enqueue" // 歌曲点播
	EventSongPlay    = "song_play"    // 歌曲播放（每秒一次，带当前播放秒数）
	EventControl     = "control"      // 包厢控制

	settingKey = "webhooks"
)

var EventNames = []string{EventSongEnqueue, EventSongPlay, EventControl}

type Config struct {
	Enabled bool                `json:"enabled"`
	URLs    map[string][]string `json:"urls"`
}

func defaultConfig() Config {
	return Config{
		Enabled: false,
		URLs: map[string][]string{
			EventSongEnqueue: {},
			EventSongPlay:    {},
			EventControl:     {},
		},
	}
}

type Dispatcher struct {
	store  *db.Store
	client *http.Client
	mu     sync.RWMutex
	cfg    Config
	sem    chan struct{}
}

func New(store *db.Store) *Dispatcher {
	d := &Dispatcher{
		store:  store,
		client: &http.Client{Timeout: 3 * time.Second},
		cfg:    defaultConfig(),
		sem:    make(chan struct{}, 16),
	}
	if raw := strings.TrimSpace(store.GetSetting(settingKey)); raw != "" {
		var cfg Config
		if err := json.Unmarshal([]byte(raw), &cfg); err == nil {
			if cfg.URLs == nil {
				cfg.URLs = defaultConfig().URLs
			}
			d.cfg = cfg
		}
	}
	return d
}

func (d *Dispatcher) Enabled() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.cfg.Enabled
}

func (d *Dispatcher) Config() Config {
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := Config{Enabled: d.cfg.Enabled, URLs: map[string][]string{}}
	for _, ev := range EventNames {
		list := append([]string{}, d.cfg.URLs[ev]...)
		out.URLs[ev] = list
	}
	return out
}

// Save 校验并保存回调配置，立即生效
func (d *Dispatcher) Save(cfg Config) (Config, error) {
	clean := Config{Enabled: cfg.Enabled, URLs: map[string][]string{}}
	for _, ev := range EventNames {
		seen := map[string]bool{}
		list := []string{}
		for _, raw := range cfg.URLs[ev] {
			u := strings.TrimSpace(raw)
			if u == "" {
				continue
			}
			pu, err := url.Parse(u)
			if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
				return Config{}, fmt.Errorf("回调地址无效: %s（仅支持 http/https）", u)
			}
			if seen[u] {
				continue
			}
			seen[u] = true
			list = append(list, u)
		}
		if len(list) > 10 {
			return Config{}, fmt.Errorf("每种事件最多配置 10 个回调地址")
		}
		clean.URLs[ev] = list
	}
	b, err := json.Marshal(clean)
	if err != nil {
		return Config{}, err
	}
	if err := d.store.SetSetting(settingKey, string(b)); err != nil {
		return Config{}, err
	}
	d.mu.Lock()
	d.cfg = clean
	d.mu.Unlock()
	return d.Config(), nil
}

type envelope struct {
	Event     string `json:"event"`
	Timestamp string `json:"timestamp"`
	Data      any    `json:"data"`
}

// Emit 异步分发事件，任何网络异常都不影响播放与主流程
func (d *Dispatcher) Emit(event string, data any) {
	d.mu.RLock()
	if !d.cfg.Enabled {
		d.mu.RUnlock()
		return
	}
	targets := append([]string{}, d.cfg.URLs[event]...)
	d.mu.RUnlock()
	if len(targets) == 0 {
		return
	}
	body, err := json.Marshal(envelope{Event: event, Timestamp: model.Now(), Data: data})
	if err != nil {
		return
	}
	for _, target := range targets {
		url := target
		go func() {
			select {
			case d.sem <- struct{}{}:
				defer func() { <-d.sem }()
			default:
				return // 并发过高时丢弃，避免堆积
			}
			req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
			if err != nil {
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-HomeKTV-Event", event)
			resp, err := d.client.Do(req)
			if err != nil {
				fmt.Printf("[webhook] %s -> %s failed: %v\n", event, url, err)
				return
			}
			defer resp.Body.Close()
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
			if resp.StatusCode >= 400 {
				fmt.Printf("[webhook] %s -> %s status %d\n", event, url, resp.StatusCode)
			}
		}()
	}
}
