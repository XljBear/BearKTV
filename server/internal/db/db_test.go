package db

import (
	"fmt"
	"path/filepath"
	"testing"

	"homektv/internal/config"
	"homektv/internal/model"
)

// 按歌手/语种筛选时，COUNT 与分页必须都基于筛选结果，不能先按全库分页再内存过滤
func TestListSongsFilterPagination(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		MediaRoot:     filepath.Join(dir, "media"),
		DataDir:       filepath.Join(dir, "data"),
		PrepareDir:    filepath.Join(dir, "prepare"),
		AdminUser:     "admin",
		AdminPassword: "pass",
		JWTSecret:     "test-secret",
	}
	store, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	for _, name := range []string{"王菲", "李亮"} {
		a := model.Artist{Name: name}
		if err := store.SaveArtist(&a); err != nil {
			t.Fatal(err)
		}
	}
	artists, err := store.ListArtists("")
	if err != nil {
		t.Fatal(err)
	}
	wangfei, liang := artists[0].ID, artists[1].ID

	// 30 首歌，其中 5 首属于王菲（分散在末尾，跨 25 条分页边界），2 首国语
	for i := 1; i <= 30; i++ {
		ids, langs := "[]", "[]"
		if i >= 26 && i <= 30 {
			ids = fmt.Sprintf("[%d]", wangfei)
		}
		if i == 7 {
			ids = fmt.Sprintf("[%d]", liang)
		}
		if i == 3 || i == 28 {
			langs = `["国语"]`
		}
		_, err := store.Exec(`INSERT INTO songs
			(md5,title,initial,artist_ids,languages,media_type,file_path,file_name,created_at,updated_at)
			VALUES (?,?,?,?,?,'video',?,?,?,?)`,
			fmt.Sprintf("md5-%02d", i), fmt.Sprintf("歌%02d", i), "G", ids, langs,
			fmt.Sprintf("1/歌%02d.mkv", i), fmt.Sprintf("歌%02d.mkv", i), model.Now(), model.Now())
		if err != nil {
			t.Fatal(err)
		}
	}

	// 全库 30 首，每页 25 → 2 页
	items, total, err := store.ListSongs(SongFilter{Page: 1, PageSize: 25})
	if err != nil {
		t.Fatal(err)
	}
	if total != 30 || len(items) != 25 {
		t.Fatalf("全库第一页: total=%d len=%d, want 30/25", total, len(items))
	}

	// 筛王菲：5 首都应出现在第 1 页，total=5（不再出现 2+3 分页错乱）
	items, total, err = store.ListSongs(SongFilter{ArtistID: wangfei, Page: 1, PageSize: 25})
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 || len(items) != 5 {
		t.Fatalf("王菲第 1 页: total=%d len=%d, want 5/5", total, len(items))
	}
	items, total, err = store.ListSongs(SongFilter{ArtistID: wangfei, Page: 2, PageSize: 3})
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 || len(items) != 2 {
		t.Fatalf("王菲第 2 页(size=3): total=%d len=%d, want 5/2", total, len(items))
	}

	// 语种筛选同样生效
	items, total, err = store.ListSongs(SongFilter{Language: "国语", Page: 1, PageSize: 25})
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("国语筛选: total=%d len=%d, want 2/2", total, len(items))
	}
}
