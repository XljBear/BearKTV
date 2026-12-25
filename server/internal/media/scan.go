package media

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"homektv/internal/config"
	"homektv/internal/db"
	"homektv/internal/ffmpeg"
	"homektv/internal/model"
)

type ScanStatus struct {
	Running     bool   `json:"running"`
	Scanned     int    `json:"scanned"`
	Added       int    `json:"added"`
	Updated     int    `json:"updated"`
	Unchanged   int    `json:"unchanged"`
	Errors      int    `json:"errors"`
	CurrentPath string `json:"current_path"`
	StartedAt   string `json:"started_at"`
	FinishedAt  string `json:"finished_at"`
	RootID      int64  `json:"root_id"`
	RootPath    string `json:"root_path"`
}

type Scanner struct {
	cfg          *config.Config
	store        *db.Store
	mu           sync.Mutex
	stat         ScanStatus
	targetRootID int64
}

func NewScanner(cfg *config.Config, store *db.Store) *Scanner {
	return &Scanner{cfg: cfg, store: store}
}

func (s *Scanner) Status() ScanStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stat
}

// Start 后台扫描只读曲库目录；rootID > 0 时只扫描指定目录，否则扫描全部启用目录
func (s *Scanner) Start(rootID int64) bool {
	s.mu.Lock()
	if s.stat.Running {
		s.mu.Unlock()
		return false
	}
	s.targetRootID = rootID
	st := ScanStatus{Running: true, StartedAt: model.Now(), RootID: rootID}
	if rootID > 0 {
		if all, err := s.store.ListMediaRoots(false); err == nil {
			for _, rt := range all {
				if rt.ID == rootID {
					st.RootPath = rt.Path
					break
				}
			}
		}
	}
	s.stat = st
	s.mu.Unlock()
	go s.run()
	return true
}

func (s *Scanner) run() {
	defer func() {
		s.mu.Lock()
		s.stat.Running = false
		s.stat.FinishedAt = model.Now()
		s.stat.CurrentPath = ""
		s.mu.Unlock()
	}()

	var roots []model.MediaRoot
	var err error
	if s.targetRootID > 0 {
		all, e := s.store.ListMediaRoots(false)
		if e != nil {
			s.incError()
			return
		}
		for _, rt := range all {
			if rt.ID == s.targetRootID {
				roots = append(roots, rt)
				break
			}
		}
		if len(roots) == 0 {
			s.mu.Lock()
			s.stat.RootPath = ""
			s.mu.Unlock()
			s.incError()
			return
		}
	} else {
		roots, err = s.store.ListMediaRoots(true)
		if err != nil {
			return
		}
	}
	for _, rt := range roots {
		s.scanRoot(rt)
	}
}

func (s *Scanner) scanRoot(rt model.MediaRoot) {
	root, err := filepath.Abs(rt.Path)
	if err != nil {
		s.incError()
		return
	}
	if _, err := os.Stat(root); err != nil {
		s.incError()
		return
	}
	prefix := strconv.FormatInt(rt.ID, 10)

	// 先收集 .lrc 与媒体文件，路径统一带 "<rootID>/" 前缀以区分不同根目录
	lrcByBase := map[string]string{}
	mediaFiles := []string{}
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		prefixed := prefix + "/" + rel
		ext := strings.ToLower(filepath.Ext(name))
		if ext == ".lrc" {
			if b, err := os.ReadFile(path); err == nil {
				lrcByBase[baseKey(prefixed)] = string(b)
			}
			return nil
		}
		if ffmpeg.IsMedia(ext) {
			mediaFiles = append(mediaFiles, prefixed)
		}
		return nil
	})

	// 先筛出本次新发现的媒体文件（按 MD5 判定），再整批推断歌手与歌名
	md5ByRel := map[string]string{}
	newFiles := []pendingFile{}
	for _, rel := range mediaFiles {
		s.mu.Lock()
		s.stat.CurrentPath = rt.Path + "/" + strings.TrimPrefix(rel, prefix+"/")
		s.mu.Unlock()
		abs, err := s.store.SongAbsPath(rel)
		if err != nil {
			continue
		}
		info, err := os.Stat(abs)
		if err != nil {
			continue
		}
		sum, err := ffmpeg.HashFile(abs)
		if err != nil {
			continue
		}
		md5ByRel[rel] = sum
		if _, err := s.store.GetSongByMD5(sum); err == nil {
			continue
		}
		newFiles = append(newFiles, pendingFile{rel: rel, md5: sum, size: info.Size()})
	}
	plans, err := s.planNewFiles(newFiles)
	if err != nil {
		plans = map[string]ImportMeta{}
	}

	for _, rel := range mediaFiles {
		s.mu.Lock()
		s.stat.Scanned++
		s.stat.CurrentPath = rt.Path + "/" + strings.TrimPrefix(rel, prefix+"/")
		s.mu.Unlock()
		meta := plans[rel]
		if meta.MD5 == "" {
			meta.MD5 = md5ByRel[rel]
		}
		if _, err := s.ImportFileWithMeta(rel, lrcByBase, &meta); err != nil {
			s.incError()
		}
	}
}

func (s *Scanner) incError() {
	s.mu.Lock()
	s.stat.Errors++
	s.mu.Unlock()
}

func baseKey(rel string) string {
	return strings.TrimSuffix(strings.ToLower(rel), filepath.Ext(rel))
}

// ImportFile 通过 MD5 导入/更新单个媒体文件；新文件自动按目录/文件名/计数规则推断歌名与歌手
func (s *Scanner) ImportFile(rel string, lrcByBase map[string]string) (model.Song, error) {
	return s.ImportFileWithMeta(rel, lrcByBase, nil)
}

// ImportFileWithMeta 导入媒体文件；meta 非空时采用预先推断的歌名与歌手（扫描批处理），否则按单文件规则推断
func (s *Scanner) ImportFileWithMeta(rel string, lrcByBase map[string]string, meta *ImportMeta) (model.Song, error) {
	abs, err := s.store.SongAbsPath(rel)
	if err != nil {
		return model.Song{}, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return model.Song{}, err
	}
	sum := ""
	if meta != nil {
		sum = meta.MD5
	}
	if sum == "" {
		sum, err = ffmpeg.HashFile(abs)
		if err != nil {
			return model.Song{}, err
		}
	}
	if err := s.store.UpsertFileIndex(sum, rel, info.Size()); err != nil {
		return model.Song{}, err
	}
	probe, err := ffmpeg.Probe(s.cfg.FFprobeBin(), abs)
	if err != nil {
		return model.Song{}, err
	}
	ext := strings.ToLower(filepath.Ext(rel))
	mediaType := ffmpeg.MediaType(ext)
	fileName := filepath.Base(rel)
	title := strings.TrimSuffix(fileName, filepath.Ext(fileName))
	lrcPath, lrcText := "", ""
	if lrcByBase != nil {
		if txt, ok := lrcByBase[baseKey(rel)]; ok {
			lrcPath = strings.TrimSuffix(rel, filepath.Ext(rel)) + ".lrc"
			lrcText = txt
		}
	} else {
		lrcPath, lrcText = s.findLRC(rel)
	}

	existing, err := s.store.GetSongByMD5(sum)
	if err == nil {
		// 源文件改名/移动：以 MD5 关联，更新文件位置但保留歌曲信息
		changed := existing.FilePath != rel || existing.FileName != fileName
		existing.FilePath, existing.FileName, existing.FileExt, existing.FileSize = rel, fileName, ext, info.Size()
		if existing.Duration == 0 && probe.Duration > 0 {
			existing.Duration = probe.Duration
		}
		if existing.LRCPath == "" && lrcPath != "" {
			existing.LRCPath, existing.LRCText = lrcPath, lrcText
			changed = true
		}
		if existing.MediaType == "video" && len(existing.AudioTracks) == 0 && len(probe.AudioStream) > 0 {
			existing.AudioTracks = ffmpeg.DefaultAudioTracks(probe.AudioStream)
			existing.OriginalTrack, existing.AccompanimentTrack = ffmpeg.RolesFromTracks(existing.AudioTracks)
			changed = true
		}
		if changed {
			if err := s.store.SaveSong(&existing); err != nil {
				return existing, err
			}
			s.bump("updated")
		} else {
			s.bump("unchanged")
		}
		return existing, nil
	}

	auto := meta
	if auto == nil {
		plans, err := s.planNewFiles([]pendingFile{{rel: rel, md5: sum, size: info.Size()}})
		if err != nil {
			return model.Song{}, err
		}
		p := plans[rel]
		auto = &p
	}
	inferredTitle := auto.Title
	if inferredTitle == "" {
		inferredTitle = title
	}
	so := model.Song{
		MD5:       sum,
		Title:     inferredTitle,
		ArtistIDs: auto.ArtistIDs,
		Languages: auto.Languages,
		MediaType: mediaType,
		FilePath:  rel,
		FileName:  fileName,
		FileExt:   ext,
		FileSize:  info.Size(),
		Duration:  probe.Duration,
		LRCPath:   lrcPath,
		LRCText:   lrcText,
	}
	if mediaType == "video" {
		so.AudioTracks = ffmpeg.DefaultAudioTracks(probe.AudioStream)
		so.OriginalTrack, so.AccompanimentTrack = ffmpeg.RolesFromTracks(so.AudioTracks)
	} else {
		so.AudioSources = s.findAudioSources(rel, sum)
		so.OriginalTrack, so.AccompanimentTrack = ffmpeg.RolesFromSources(so.AudioSources)
	}
	if err := s.store.SaveSong(&so); err != nil {
		return so, err
	}
	s.bump("added")
	return so, nil
}

func (s *Scanner) bump(field string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch field {
	case "added":
		s.stat.Added++
	case "updated":
		s.stat.Updated++
	case "unchanged":
		s.stat.Unchanged++
	}
}

func (s *Scanner) findLRC(rel string) (string, string) {
	lrcRel := strings.TrimSuffix(rel, filepath.Ext(rel)) + ".lrc"
	abs, err := s.store.SongAbsPath(lrcRel)
	if err != nil {
		return "", ""
	}
	b, err := os.ReadFile(abs)
	if err != nil {
		return "", ""
	}
	return lrcRel, string(b)
}

// findAudioSources 为纯音频歌曲自动匹配同目录下同前缀的 原唱/伴奏 文件（按 MD5 关联）
func (s *Scanner) findAudioSources(rel, mainMD5 string) []model.AudioSource {
	abs, err := s.store.SongAbsPath(rel)
	if err != nil {
		return nil
	}
	dir := filepath.Dir(abs)
	base := strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	sources := []model.AudioSource{{MD5: mainMD5, Path: rel, Label: "音频文件", Role: "original"}}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ffmpeg.MediaType(ext) != "audio" {
			continue
		}
		name := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		if name == base {
			continue
		}
		if !strings.HasPrefix(strings.ToLower(name), strings.ToLower(base)) {
			continue
		}
		suffix := strings.ToLower(strings.TrimPrefix(strings.ToLower(name), strings.ToLower(base)))
		role := ""
		for _, kw := range []string{"伴奏", "accompan", "minus", "karaoke", "backing", "inst"} {
			if strings.Contains(suffix, kw) {
				role = "accompaniment"
				break
			}
		}
		if role == "" {
			for _, kw := range []string{"原唱", "original", "vocal"} {
				if strings.Contains(suffix, kw) {
					role = "original"
					break
				}
			}
		}
		if role == "" {
			continue
		}
		candRel := filepath.ToSlash(filepath.Join(filepath.Dir(rel), e.Name()))
		candAbs := filepath.Join(dir, e.Name())
		st, err := os.Stat(candAbs)
		if err != nil {
			continue
		}
		sum, err := ffmpeg.HashFile(candAbs)
		if err != nil {
			continue
		}
		_ = s.store.UpsertFileIndex(sum, candRel, st.Size())
		if role == "original" {
			sources[0].Role = "none"
			sources[0].Label = "原文件"
		}
		sources = append(sources, model.AudioSource{MD5: sum, Path: candRel, Label: name, Role: role})
	}
	return sources
}

// ListFiles 只读浏览曲库目录，供后台手动添加时选文件
func (s *Scanner) ListFiles(dir string) ([]map[string]any, error) {
	rel := strings.TrimPrefix(filepath.ToSlash(filepath.Clean("/"+dir)), "/")
	if rel == "" {
		// 根目录列表：用户先选扫描目录，再浏览其内部文件
		roots, err := s.store.ListMediaRoots(false)
		if err != nil {
			return nil, err
		}
		out := []map[string]any{}
		for _, r := range roots {
			out = append(out, map[string]any{
				"name": r.Path, "path": strconv.FormatInt(r.ID, 10),
				"dir": true, "root": true, "enabled": r.Enabled,
			})
		}
		return out, nil
	}
	abs, err := s.store.SongAbsPath(rel)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		child := name
		if rel != "" {
			child = rel + "/" + name
		}
		if e.IsDir() {
			out = append(out, map[string]any{"name": name, "path": child, "dir": true})
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		if ffmpeg.IsMedia(ext) || ext == ".lrc" {
			info, err := e.Info()
			size := int64(0)
			if err == nil {
				size = info.Size()
			}
			out = append(out, map[string]any{
				"name": name, "path": child, "dir": false, "size": size,
				"type": ffmpeg.MediaType(ext),
			})
		}
	}
	return out, nil
}
