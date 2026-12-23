package queue

import (
	"math/rand"
	"strconv"
	"sync"
	"time"

	"homektv/internal/model"
	"homektv/internal/ws"
)

type TickerSettings struct {
	MinInterval int `json:"min_interval"` // 随机间隔下限（秒）
	MaxInterval int `json:"max_interval"` // 随机间隔上限（秒）
	Duration    int `json:"duration"`     // 单条滚动时长（秒）
}

type TickerScheduler struct {
	ctrl   *Controller
	mu     sync.Mutex
	cursor int
	wake   chan struct{}
}

func newTickerScheduler(c *Controller) *TickerScheduler {
	return &TickerScheduler{ctrl: c, wake: make(chan struct{}, 1)}
}

func (s *TickerScheduler) Settings() TickerSettings {
	st := TickerSettings{
		MinInterval: parseIntSetting(s.ctrl.store.GetSetting("ticker_min_interval"), 45),
		MaxInterval: parseIntSetting(s.ctrl.store.GetSetting("ticker_max_interval"), 120),
		Duration:    parseIntSetting(s.ctrl.store.GetSetting("ticker_duration"), 30),
	}
	if st.MinInterval < 3 {
		st.MinInterval = 3
	}
	if st.MaxInterval < st.MinInterval {
		st.MaxInterval = st.MinInterval
	}
	if st.Duration < 10 {
		st.Duration = 10
	}
	return st
}

func (s *TickerScheduler) SetSettings(in TickerSettings) TickerSettings {
	minV := in.MinInterval
	if minV < 3 {
		minV = 3
	}
	maxV := in.MaxInterval
	if maxV < minV {
		maxV = minV
	}
	dur := in.Duration
	if dur < 10 {
		dur = 10
	}
	_ = s.ctrl.store.SetSetting("ticker_min_interval", strconv.Itoa(minV))
	_ = s.ctrl.store.SetSetting("ticker_max_interval", strconv.Itoa(maxV))
	_ = s.ctrl.store.SetSetting("ticker_duration", strconv.Itoa(dur))
	s.NotifyChanged()
	return TickerSettings{MinInterval: minV, MaxInterval: maxV, Duration: dur}
}

// NotifyChanged 广告列表或间隔设置变更后重置等待计时
func (s *TickerScheduler) NotifyChanged() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Start 常驻调度：每次随机等待后按启用顺序推送下一条滚动广告
func (s *TickerScheduler) Start() {
	for {
		st := s.Settings()
		wait := st.MinInterval
		if st.MaxInterval > st.MinInterval {
			wait += rand.Intn(st.MaxInterval - st.MinInterval + 1)
		}
		timer := time.NewTimer(time.Duration(wait) * time.Second)
		select {
		case <-timer.C:
			if s.ctrl.hub.Count("tv") > 0 {
				s.PushNext(0)
			}
		case <-s.wake:
			timer.Stop()
		}
	}
}

// broadcast 向所有大屏广播一条滚动文字
func (s *TickerScheduler) broadcast(id int64, text string) {
	if s.ctrl.hub.Count("tv") == 0 {
		return
	}
	s.ctrl.hub.SendToRole("tv", ws.Message{
		Type: "ticker_ad",
		Payload: map[string]any{
			"id":       id,
			"text":     text,
			"duration": s.Settings().Duration,
		},
	})
}

// PushNext 立即推送下一条启用广告；id>0 时推送指定广告（包括已禁用项）
func (s *TickerScheduler) PushNext(id int64) (model.TickerAd, bool) {
	if id > 0 {
		all, _ := s.ctrl.store.ListTickerAds(false)
		for _, a := range all {
			if a.ID == id {
				s.broadcast(a.ID, a.Text)
				return a, true
			}
		}
		return model.TickerAd{}, false
	}
	ads, _ := s.ctrl.store.ListTickerAds(true)
	if len(ads) == 0 {
		return model.TickerAd{}, false
	}
	s.mu.Lock()
	idx := s.cursor % len(ads)
	s.cursor++
	s.mu.Unlock()
	chosen := ads[idx]
	s.broadcast(chosen.ID, chosen.Text)
	return chosen, true
}

// PushText 推送一条临时文字（不入库、不影响轮播顺序）
func (s *TickerScheduler) PushText(text string) bool {
	if text == "" {
		return false
	}
	s.broadcast(0, text)
	return true
}

func parseIntSetting(v string, def int) int {
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}
