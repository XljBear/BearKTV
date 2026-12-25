package queue

import (
	"sync"
	"time"
)

// HistoryLimit 内存中最多保留的「历史已点」歌曲数（按 song_id 去重）
const HistoryLimit = 200

// HistoryEntry 历史已点记录（仅保存在进程内存，不落库）
type HistoryEntry struct {
	SongID        int64  `json:"song_id"`
	Title         string `json:"title"`
	Artists       string `json:"artists"`
	AddedBy       string `json:"added_by"`
	AddedByAvatar string `json:"added_by_avatar"`
	OrderedAt     string `json:"ordered_at"`
	Count         int    `json:"count"`
}

// OrderHistory 按最近点歌顺序保存历史已点歌曲，便于再次点歌
type OrderHistory struct {
	mu    sync.Mutex
	items []HistoryEntry
}

func (h *OrderHistory) Record(songID int64, title, artists, addedBy, avatar string) {
	if songID <= 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now().Format("2006-01-02 15:04")
	for i := range h.items {
		if h.items[i].SongID == songID {
			e := h.items[i]
			e.Count++
			e.Title = title
			e.Artists = artists
			e.AddedBy = addedBy
			e.AddedByAvatar = avatar
			e.OrderedAt = now
			h.items = append(h.items[:i], h.items[i+1:]...)
			h.items = append([]HistoryEntry{e}, h.items...)
			return
		}
	}
	h.items = append([]HistoryEntry{{
		SongID:        songID,
		Title:         title,
		Artists:       artists,
		AddedBy:       addedBy,
		AddedByAvatar: avatar,
		OrderedAt:     now,
		Count:         1,
	}}, h.items...)
	if len(h.items) > HistoryLimit {
		h.items = h.items[:HistoryLimit]
	}
}

func (h *OrderHistory) List() []HistoryEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]HistoryEntry, len(h.items))
	copy(out, h.items)
	return out
}

func (h *OrderHistory) Clear() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.items = nil
}
