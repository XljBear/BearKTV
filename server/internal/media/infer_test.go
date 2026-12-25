package media

import (
	"path/filepath"
	"testing"

	"homektv/internal/config"
	"homektv/internal/db"
	"homektv/internal/model"
)

func newTestScanner(t *testing.T) *Scanner {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{
		MediaRoot:     filepath.Join(dir, "media"),
		DataDir:       filepath.Join(dir, "data"),
		PrepareDir:    filepath.Join(dir, "prepare"),
		AdminUser:     "admin",
		AdminPassword: "pass",
		JWTSecret:     "test-secret",
	}
	store, err := db.Open(cfg)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return NewScanner(cfg, store)
}

func artistNames(t *testing.T, s *Scanner) map[int64]string {
	t.Helper()
	list, err := s.store.ListArtists("")
	if err != nil {
		t.Fatalf("list artists: %v", err)
	}
	out := map[int64]string{}
	for _, a := range list {
		out[a.ID] = a.Name
	}
	return out
}

func namesOfIDs(byID map[int64]string, ids []int64) []string {
	out := []string{}
	for _, id := range ids {
		out = append(out, byID[id])
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func assertPlans(t *testing.T, s *Scanner, plans map[string]ImportMeta, want map[string]struct {
	title   string
	artists []string
}) {
	t.Helper()
	byID := artistNames(t, s)
	for rel, exp := range want {
		got, ok := plans[rel]
		if !ok {
			t.Fatalf("缺少 %s 的推断结果", rel)
		}
		if got.Title != exp.title {
			t.Errorf("%s 歌名: got %q, want %q", rel, got.Title, exp.title)
		}
		if gotNames := namesOfIDs(byID, got.ArtistIDs); !equalStrings(gotNames, exp.artists) {
			t.Errorf("%s 歌手: got %v, want %v", rel, gotNames, exp.artists)
		}
	}
}

// 规则 3：按精确片段计数，张弛与张池是两个人，各出现 1 次时不创建艺人
func TestPlanNewFilesCounting(t *testing.T) {
	s := newTestScanner(t)
	files := []pendingFile{
		{rel: "1/王菲 - 雨夜.mkv", md5: "1"},
		{rel: "1/王菲 - 天亮了.mkv", md5: "2"},
		{rel: "1/快乐你我 - 王菲.mkv", md5: "3"},
		{rel: "1/张池 - 你的心愿.mkv", md5: "4"},
		{rel: "1/张弛 梦中情歌.mkv", md5: "5"},
		{rel: "1/李亮 - 太挑剔.mkv", md5: "6"},
	}
	plans, err := s.planNewFiles(files)
	if err != nil {
		t.Fatalf("planNewFiles: %v", err)
	}
	byID := artistNames(t, s)
	if len(byID) != 1 {
		t.Fatalf("期望只创建艺人王菲，实际 %v", byID)
	}
	assertPlans(t, s, plans, map[string]struct {
		title   string
		artists []string
	}{
		"1/王菲 - 雨夜.mkv":   {title: "雨夜", artists: []string{"王菲"}},
		"1/王菲 - 天亮了.mkv":  {title: "天亮了", artists: []string{"王菲"}},
		"1/快乐你我 - 王菲.mkv": {title: "快乐你我", artists: []string{"王菲"}},
		"1/张池 - 你的心愿.mkv": {title: "张池 - 你的心愿", artists: []string{}},
		"1/张弛 梦中情歌.mkv":   {title: "张弛 梦中情歌", artists: []string{}},
		"1/李亮 - 太挑剔.mkv":  {title: "李亮 - 太挑剔", artists: []string{}},
	})
}

// 用户示例修正笔误后：同一名字出现 2 次及以上即创建艺人并剔除歌手片段
func TestPlanNewFilesCountingWithRepeatedName(t *testing.T) {
	s := newTestScanner(t)
	files := []pendingFile{
		{rel: "1/王菲 - 雨夜.mkv", md5: "1"},
		{rel: "1/王菲 - 天亮了.mkv", md5: "2"},
		{rel: "1/快乐你我 - 王菲.mkv", md5: "3"},
		{rel: "1/张弛 - 你的心愿.mkv", md5: "4"},
		{rel: "1/张弛 梦中情歌.mkv", md5: "5"},
		{rel: "1/李亮 - 太挑剔.mkv", md5: "6"},
	}
	plans, err := s.planNewFiles(files)
	if err != nil {
		t.Fatalf("planNewFiles: %v", err)
	}
	byID := artistNames(t, s)
	if len(byID) != 2 {
		t.Fatalf("期望创建艺人王菲、张弛，实际 %v", byID)
	}
	assertPlans(t, s, plans, map[string]struct {
		title   string
		artists []string
	}{
		"1/王菲 - 雨夜.mkv":   {title: "雨夜", artists: []string{"王菲"}},
		"1/王菲 - 天亮了.mkv":  {title: "天亮了", artists: []string{"王菲"}},
		"1/快乐你我 - 王菲.mkv": {title: "快乐你我", artists: []string{"王菲"}},
		"1/张弛 - 你的心愿.mkv": {title: "你的心愿", artists: []string{"张弛"}},
		"1/张弛 梦中情歌.mkv":   {title: "梦中情歌", artists: []string{"张弛"}},
		"1/李亮 - 太挑剔.mkv":  {title: "李亮 - 太挑剔", artists: []string{}},
	})
}

// 张池与张弛各自出现 >= 2 次时必须生成两位独立艺人，绝不合并
func TestPlanNewFilesDistinctSimilarNames(t *testing.T) {
	s := newTestScanner(t)
	files := []pendingFile{
		{rel: "1/张池 - 你的心愿.mkv", md5: "1"},
		{rel: "1/张池 - 快乐你我.mkv", md5: "2"},
		{rel: "1/张弛 梦中情歌.mkv", md5: "3"},
		{rel: "1/张弛 - 天亮了.mkv", md5: "4"},
	}
	plans, err := s.planNewFiles(files)
	if err != nil {
		t.Fatalf("planNewFiles: %v", err)
	}
	byID := artistNames(t, s)
	if len(byID) != 2 {
		t.Fatalf("期望创建两位独立艺人张池、张弛，实际 %v", byID)
	}
	assertPlans(t, s, plans, map[string]struct {
		title   string
		artists []string
	}{
		"1/张池 - 你的心愿.mkv": {title: "你的心愿", artists: []string{"张池"}},
		"1/张池 - 快乐你我.mkv": {title: "快乐你我", artists: []string{"张池"}},
		"1/张弛 梦中情歌.mkv":   {title: "梦中情歌", artists: []string{"张弛"}},
		"1/张弛 - 天亮了.mkv":  {title: "天亮了", artists: []string{"张弛"}},
	})
}

// 规则 1：上级目录名匹配已存在歌手
func TestPlanNewFilesDirArtist(t *testing.T) {
	s := newTestScanner(t)
	for _, name := range []string{"周杰伦", "SHE", "王菲", "费玉清"} {
		a := model.Artist{Name: name}
		if err := s.store.SaveArtist(&a); err != nil {
			t.Fatal(err)
		}
	}
	files := []pendingFile{
		{rel: "1/周杰伦/周杰伦－明明就.MKV", md5: "1"},
		{rel: "1/周杰伦/青花瓷.mkv", md5: "2"},
		{rel: "1/she/S.H.E-中国话.mkv", md5: "3"},
		{rel: "1/王菲/王菲雨夜.mkv", md5: "4"},
		{rel: "1/周杰伦/周杰伦 费玉清-千里之外.mkv", md5: "5"},
	}
	plans, err := s.planNewFiles(files)
	if err != nil {
		t.Fatalf("planNewFiles: %v", err)
	}
	assertPlans(t, s, plans, map[string]struct {
		title   string
		artists []string
	}{
		"1/周杰伦/周杰伦－明明就.MKV":      {title: "明明就", artists: []string{"周杰伦"}},
		"1/周杰伦/青花瓷.mkv":          {title: "青花瓷", artists: []string{"周杰伦"}},
		"1/she/S.H.E-中国话.mkv":    {title: "中国话", artists: []string{"SHE"}},
		"1/王菲/王菲雨夜.mkv":          {title: "雨夜", artists: []string{"王菲"}},
		"1/周杰伦/周杰伦 费玉清-千里之外.mkv": {title: "千里之外", artists: []string{"周杰伦", "费玉清"}},
	})
	if len(artistNames(t, s)) != 4 {
		t.Errorf("不应创建新艺人，实际艺人表: %v", artistNames(t, s))
	}
}

// 规则 2：文件名拆分匹配已存在歌手
func TestPlanNewFilesNameArtist(t *testing.T) {
	s := newTestScanner(t)
	a := model.Artist{Name: "王菲"}
	if err := s.store.SaveArtist(&a); err != nil {
		t.Fatal(err)
	}
	files := []pendingFile{
		{rel: "1/快乐你我 - 王菲.mkv", md5: "1"},
		{rel: "1/王菲－雨夜.mkv", md5: "2"},
		{rel: "1/李亮 - 太挑剔.mkv", md5: "3"},
	}
	plans, err := s.planNewFiles(files)
	if err != nil {
		t.Fatalf("planNewFiles: %v", err)
	}
	assertPlans(t, s, plans, map[string]struct {
		title   string
		artists []string
	}{
		"1/快乐你我 - 王菲.mkv": {title: "快乐你我", artists: []string{"王菲"}},
		"1/王菲－雨夜.mkv":     {title: "雨夜", artists: []string{"王菲"}},
		"1/李亮 - 太挑剔.mkv":  {title: "李亮 - 太挑剔", artists: []string{}},
	})
	if len(artistNames(t, s)) != 1 {
		t.Errorf("单文件计数不应创建新艺人，实际: %v", artistNames(t, s))
	}
}
