package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"homektv/internal/config"
	"homektv/internal/model"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

type Store struct {
	*sql.DB
	cfg      *config.Config
	artistMu sync.Mutex
}

func Open(cfg *config.Config) (*Store, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.UploadDir(), 0o755); err != nil {
		return nil, err
	}
	for _, sub := range []string{"artists", "images", "fx", "bg-videos"} {
		if err := os.MkdirAll(filepath.Join(cfg.UploadDir(), sub), 0o755); err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(cfg.PrepareDir, 0o755); err != nil {
		return nil, err
	}
	d, err := sql.Open("sqlite", cfg.DBPath())
	if err != nil {
		return nil, err
	}
	d.SetMaxOpenConns(1) // SQLite: single writer avoids SQLITE_BUSY
	if _, err := d.Exec("PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000;"); err != nil {
		return nil, err
	}
	s := &Store{DB: d, cfg: cfg}
	if err := s.migrate(); err != nil {
		return nil, err
	}
	if err := s.cleanupOrphanArtists(); err != nil {
		return nil, err
	}
	if err := s.ensureAdmin(cfg.AdminUser, cfg.AdminPassword); err != nil {
		return nil, err
	}
	if err := s.initSettings(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS users (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  display_name TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS artists (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL,
  photo TEXT NOT NULL DEFAULT '',
  gender TEXT NOT NULL DEFAULT 'unknown',
  nationality TEXT NOT NULL DEFAULT '',
  initial TEXT NOT NULL DEFAULT '#',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS file_index (
  md5 TEXT PRIMARY KEY,
  path TEXT NOT NULL,
  size INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS media_roots (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  path TEXT NOT NULL UNIQUE,
  enabled INTEGER NOT NULL DEFAULT 1,
  sort_order INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS ad_roots (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  path TEXT NOT NULL UNIQUE,
  enabled INTEGER NOT NULL DEFAULT 1,
  sort_order INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS songs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  md5 TEXT NOT NULL UNIQUE,
  title TEXT NOT NULL,
  initial TEXT NOT NULL DEFAULT '#',
  artist_ids TEXT NOT NULL DEFAULT '[]',
  languages TEXT NOT NULL DEFAULT '[]',
  media_type TEXT NOT NULL DEFAULT 'video',
  file_path TEXT NOT NULL,
  file_name TEXT NOT NULL,
  file_ext TEXT NOT NULL DEFAULT '',
  file_size INTEGER NOT NULL DEFAULT 0,
  duration REAL NOT NULL DEFAULT 0,
  audio_tracks TEXT NOT NULL DEFAULT '[]',
  audio_sources TEXT NOT NULL DEFAULT '[]',
  original_track INTEGER,
  accompaniment_track INTEGER,
  lrc_path TEXT NOT NULL DEFAULT '',
  lrc_text TEXT NOT NULL DEFAULT '',
  bg_video_id INTEGER NOT NULL DEFAULT 0,
  play_count INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_songs_path ON songs(file_path);
CREATE INDEX IF NOT EXISTS idx_songs_initial ON songs(initial);
CREATE TABLE IF NOT EXISTS queue (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  song_id INTEGER NOT NULL,
  song_md5 TEXT NOT NULL,
  added_by TEXT NOT NULL DEFAULT '',
  pinned INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_queue_order ON queue(pinned DESC, id ASC);
CREATE TABLE IF NOT EXISTS settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS ads (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  md5 TEXT NOT NULL UNIQUE,
  title TEXT NOT NULL,
  file_path TEXT NOT NULL,
  file_name TEXT NOT NULL,
  duration REAL NOT NULL DEFAULT 0,
  sort_order INTEGER NOT NULL DEFAULT 0,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS ticker_ads (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  text TEXT NOT NULL,
  sort_order INTEGER NOT NULL DEFAULT 0,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS interactions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL,
  danmaku TEXT NOT NULL,
  audio_path TEXT NOT NULL DEFAULT '',
  sort_order INTEGER NOT NULL DEFAULT 0,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS bg_videos (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL,
  file_path TEXT NOT NULL,
  duration REAL NOT NULL DEFAULT 0,
  width INTEGER NOT NULL DEFAULT 0,
  height INTEGER NOT NULL DEFAULT 0,
  file_size INTEGER NOT NULL DEFAULT 0,
  sort_order INTEGER NOT NULL DEFAULT 0,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS custom_buttons (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL,
  url TEXT NOT NULL,
  method TEXT NOT NULL DEFAULT 'POST',
  body_template TEXT NOT NULL DEFAULT '',
  cooldown INTEGER NOT NULL DEFAULT 0,
  sort_order INTEGER NOT NULL DEFAULT 0,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
`
	_, err := s.Exec(schema)
	if err != nil {
		return err
	}
	// 旧库升级：队列增加点歌人形象字段（昵称字段 added_by 早已存在）
	rows, err := s.Query("PRAGMA table_info(queue)")
	if err != nil {
		return err
	}
	hasAvatar := false
	for rows.Next() {
		var cid, notNull, pk int
		var name, colType string
		var dflt any
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		if name == "added_by_avatar" {
			hasAvatar = true
		}
	}
	rows.Close()
	if !hasAvatar {
		if _, err = s.Exec("ALTER TABLE queue ADD COLUMN added_by_avatar TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	// 旧库升级：特控按钮增加请求体模板与冷却秒数字段
	rows, err = s.Query("PRAGMA table_info(custom_buttons)")
	if err != nil {
		return err
	}
	hasBodyTemplate, hasCooldown := false, false
	for rows.Next() {
		var cid, notNull, pk int
		var name, colType string
		var dflt any
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		if name == "body_template" {
			hasBodyTemplate = true
		}
		if name == "cooldown" {
			hasCooldown = true
		}
	}
	rows.Close()
	if !hasBodyTemplate {
		if _, err = s.Exec("ALTER TABLE custom_buttons ADD COLUMN body_template TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	if !hasCooldown {
		if _, err = s.Exec("ALTER TABLE custom_buttons ADD COLUMN cooldown INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
	}
	// 旧库升级：歌曲增加背景视频绑定字段
	rows, err = s.Query("PRAGMA table_info(songs)")
	if err != nil {
		return err
	}
	hasBgVideoID := false
	for rows.Next() {
		var cid, notNull, pk int
		var name, colType string
		var dflt any
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		if name == "bg_video_id" {
			hasBgVideoID = true
		}
	}
	rows.Close()
	if !hasBgVideoID {
		if _, err = s.Exec("ALTER TABLE songs ADD COLUMN bg_video_id INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
	}
	if err := s.migrateLegacyAdRoots(); err != nil {
		return err
	}
	return s.normalizeTickerOrder()
}

// migrateLegacyAdRoots 旧版广告依赖固定 AD_DIR 且 file_path 为相对该目录的路径；
// 改为后台自定义目录后，将旧目录登记为一个广告目录，并给已有广告补上 "<rootID>/" 前缀，
// 使历史广告在不再配置 AD_DIR 的情况下仍可正常播放。
func (s *Store) migrateLegacyAdRoots() error {
	var count int
	if err := s.QueryRow("SELECT COUNT(*) FROM ad_roots").Scan(&count); err != nil || count > 0 {
		return err
	}
	rows, err := s.Query("SELECT id,file_path FROM ads")
	if err != nil {
		return err
	}
	type legacyAd struct {
		id   int64
		path string
	}
	var list []legacyAd
	for rows.Next() {
		var a legacyAd
		if err := rows.Scan(&a.id, &a.path); err != nil {
			rows.Close()
			return err
		}
		list = append(list, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(list) == 0 {
		return err
	}
	legacyDir := strings.TrimSpace(os.Getenv("AD_DIR"))
	if legacyDir == "" {
		if config.InContainer() {
			legacyDir = "/ads"
		} else {
			legacyDir = "./ads"
		}
	}
	abs, err := filepath.Abs(legacyDir)
	if err != nil {
		return err
	}
	root := model.AdRoot{Path: abs, Enabled: true}
	if err := s.SaveAdRoot(&root); err != nil {
		return err
	}
	prefix := strconv.FormatInt(root.ID, 10) + "/"
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	for _, a := range list {
		if strings.HasPrefix(a.path, prefix) {
			continue
		}
		if _, err := tx.Exec("UPDATE ads SET file_path=? WHERE id=?", prefix+strings.TrimPrefix(a.path, "/"), a.id); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// normalizeTickerOrder 旧数据排序值重复（例如全部为 0）时，按原顺序重新编号为 1..n
func (s *Store) normalizeTickerOrder() error {
	var total, distinct int
	if err := s.QueryRow("SELECT COUNT(*), COUNT(DISTINCT sort_order) FROM ticker_ads").Scan(&total, &distinct); err != nil {
		return err
	}
	if total <= 1 || total == distinct {
		return nil
	}
	rows, err := s.Query("SELECT id FROM ticker_ads ORDER BY sort_order ASC, id ASC")
	if err != nil {
		return err
	}
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	return s.ReorderTickerAds(ids)
}

func (s *Store) cleanupOrphanArtists() error {
	rows, err := s.Query("SELECT id FROM artists")
	if err != nil {
		return err
	}
	valid := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		valid[id] = true
	}
	rows.Close()

	srows, err := s.Query("SELECT id, artist_ids FROM songs")
	if err != nil {
		return err
	}
	type upd struct {
		id  int64
		ids []int64
	}
	var list []upd
	for srows.Next() {
		var id int64
		var raw string
		if err := srows.Scan(&id, &raw); err != nil {
			srows.Close()
			return err
		}
		var ids []int64
		_ = json.Unmarshal([]byte(raw), &ids)
		kept := ids[:0]
		changed := false
		for _, v := range ids {
			if valid[v] {
				kept = append(kept, v)
			} else {
				changed = true
			}
		}
		if changed {
			list = append(list, upd{id: id, ids: kept})
		}
	}
	srows.Close()
	for _, u := range list {
		b, _ := json.Marshal(u.ids)
		if _, err := s.Exec("UPDATE songs SET artist_ids=? WHERE id=?", string(b), u.id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ensureAdmin(username, password string) error {
	var count int
	if err := s.QueryRow("SELECT COUNT(*) FROM users").Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	_, err = s.Exec("INSERT INTO users(username,password_hash,display_name,created_at) VALUES(?,?,?,?)",
		username, hash, "管理员", model.Now())
	return err
}

func (s *Store) initSettings() error {
	_, err := s.Exec(`INSERT OR IGNORE INTO settings(key,value) VALUES
	  ('volume','0.8'),('role','original'),('state','{"volume":0.8}'),
	  ('ticker_min_interval','45'),('ticker_max_interval','120'),('ticker_duration','30')`)
	if err != nil {
		return err
	}
	// 预处理数量：首次以环境变量/默认值为准写入，之后由后台设置维护
	_, err = s.Exec(`INSERT OR IGNORE INTO settings(key,value) VALUES('prepare_count',?)`, strconv.Itoa(s.cfg.PrepareCount))
	if err != nil {
		return err
	}
	// 旧默认 18 秒升级为更舒缓的 30 秒，不覆盖用户自定义值
	_, err = s.Exec(`UPDATE settings SET value='30' WHERE key='ticker_duration' AND value='18'`)
	return err
}

func (s *Store) GetSetting(key string) string {
	var v string
	if err := s.QueryRow("SELECT value FROM settings WHERE key=?", key).Scan(&v); err != nil {
		return ""
	}
	return v
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.Exec("INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, value)
	return err
}

// ---------- Artists ----------

func (s *Store) ListArtists(keyword string, gender ...string) ([]model.Artist, error) {
	q := `SELECT id,name,photo,gender,nationality,initial,created_at,updated_at
		FROM artists WHERE (name LIKE ? OR initial LIKE ?)`
	args := []any{"%" + keyword + "%", "%" + strings.ToUpper(keyword) + "%"}
	if len(gender) > 0 {
		switch gender[0] {
		case "male", "female":
			q += " AND gender=?"
			args = append(args, gender[0])
		case "group":
			q += " AND gender IN ('band','group')"
		case "unknown":
			q += " AND (gender='unknown' OR gender='')"
		}
	}
	q += " ORDER BY initial, name"
	rows, err := s.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Artist{}
	for rows.Next() {
		var a model.Artist
		if err := rows.Scan(&a.ID, &a.Name, &a.Photo, &a.Gender, &a.Nationality, &a.Initial, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// 统计每位歌手已关联的曲目数（供曲库二级菜单展示）
	srows, err := s.Query("SELECT artist_ids FROM songs")
	if err != nil {
		return nil, err
	}
	defer srows.Close()
	counts := map[int64]int{}
	for srows.Next() {
		var raw string
		if err := srows.Scan(&raw); err != nil {
			return nil, err
		}
		var ids []int64
		_ = json.Unmarshal([]byte(raw), &ids)
		for _, id := range ids {
			counts[id]++
		}
	}
	for i := range out {
		out[i].SongCount = counts[out[i].ID]
	}
	return out, nil
}

func (s *Store) CountUnassignedSongs() (int, error) {
	var n int
	err := s.QueryRow("SELECT COUNT(*) FROM songs WHERE artist_ids IN ('[]','null','')").Scan(&n)
	return n, err
}

func (s *Store) GetArtist(id int64) (model.Artist, error) {
	var a model.Artist
	err := s.QueryRow(`SELECT id,name,photo,gender,nationality,initial,created_at,updated_at FROM artists WHERE id=?`, id).
		Scan(&a.ID, &a.Name, &a.Photo, &a.Gender, &a.Nationality, &a.Initial, &a.CreatedAt, &a.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

// GetOrCreateArtist 按名称查找艺人，不存在则创建（供扫描自动推断使用）
func (s *Store) GetOrCreateArtist(name string) (model.Artist, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return model.Artist{}, ErrNotFound
	}
	s.artistMu.Lock()
	defer s.artistMu.Unlock()
	rows, err := s.Query("SELECT id,name,photo,gender,nationality,initial,created_at,updated_at FROM artists")
	if err != nil {
		return model.Artist{}, err
	}
	key := model.NormalizeArtist(name)
	var found *model.Artist
	for rows.Next() {
		var a model.Artist
		if err := rows.Scan(&a.ID, &a.Name, &a.Photo, &a.Gender, &a.Nationality, &a.Initial, &a.CreatedAt, &a.UpdatedAt); err != nil {
			rows.Close()
			return model.Artist{}, err
		}
		if model.NormalizeArtist(a.Name) == key {
			cp := a
			found = &cp
			break
		}
	}
	rows.Close()
	if found != nil {
		return *found, nil
	}
	a := model.Artist{Name: name, Gender: "unknown"}
	if model.IsAllChinese(name) {
		a.Nationality = "中国"
	}
	if err := s.SaveArtist(&a); err != nil {
		return a, err
	}
	return a, nil
}

func (s *Store) SaveArtist(a *model.Artist) error {
	a.Initial = model.Initial(a.Name)
	now := model.Now()
	if a.ID == 0 {
		a.CreatedAt, a.UpdatedAt = now, now
		res, err := s.Exec(`INSERT INTO artists(name,photo,gender,nationality,initial,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?)`, a.Name, a.Photo, a.Gender, a.Nationality, a.Initial, now, now)
		if err != nil {
			return err
		}
		a.ID, _ = res.LastInsertId()
		return nil
	}
	a.UpdatedAt = now
	_, err := s.Exec(`UPDATE artists SET name=?,photo=?,gender=?,nationality=?,initial=?,updated_at=? WHERE id=?`,
		a.Name, a.Photo, a.Gender, a.Nationality, a.Initial, now, a.ID)
	return err
}

// ListArtistsWithoutPhoto 列出尚未设置头像的艺人；ids 非空时只在这些 ID 内筛选
func (s *Store) ListArtistsWithoutPhoto(ids []int64) ([]model.Artist, error) {
	q := `SELECT id,name,photo,gender,nationality,initial,created_at,updated_at
		FROM artists WHERE (photo IS NULL OR photo='')`
	args := []any{}
	if len(ids) > 0 {
		q += " AND id IN (" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")"
		for _, id := range ids {
			args = append(args, id)
		}
	}
	q += " ORDER BY id"
	rows, err := s.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Artist{}
	for rows.Next() {
		var a model.Artist
		if err := rows.Scan(&a.ID, &a.Name, &a.Photo, &a.Gender, &a.Nationality, &a.Initial, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SetArtistPhotoIfEmpty 仅在仍未设置头像时写入本地路径，避免覆盖人工设置的头像
func (s *Store) SetArtistPhotoIfEmpty(id int64, photo string) (bool, error) {
	res, err := s.Exec(`UPDATE artists SET photo=?, updated_at=? WHERE id=? AND (photo IS NULL OR photo='')`, photo, model.Now(), id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *Store) DeleteArtist(id int64) error {
	// 先从所有歌曲的 artist_ids 中移除该歌手，避免孤儿关联导致歌曲在二级菜单中消失
	rows, err := s.Query("SELECT id, artist_ids FROM songs")
	if err != nil {
		return err
	}
	type pair struct {
		id  int64
		raw string
		ids []int64
	}
	var updates []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.id, &p.raw); err != nil {
			rows.Close()
			return err
		}
		_ = json.Unmarshal([]byte(p.raw), &p.ids)
		kept := p.ids[:0]
		changed := false
		for _, old := range p.ids {
			if old == id {
				changed = true
			} else {
				kept = append(kept, old)
			}
		}
		if changed {
			p.ids = kept
			updates = append(updates, p)
		}
	}
	rows.Close()
	for _, p := range updates {
		b, _ := json.Marshal(p.ids)
		if _, err := s.Exec("UPDATE songs SET artist_ids=?, updated_at=? WHERE id=?", string(b), model.Now(), p.id); err != nil {
			return err
		}
	}
	_, err = s.Exec("DELETE FROM artists WHERE id=?", id)
	return err
}

// ---------- File index ----------

func (s *Store) UpsertFileIndex(md5, relPath string, size int64) error {
	_, err := s.Exec(`INSERT INTO file_index(md5,path,size,updated_at) VALUES(?,?,?,?)
		ON CONFLICT(md5) DO UPDATE SET path=excluded.path,size=excluded.size,updated_at=excluded.updated_at`,
		md5, relPath, size, model.Now())
	return err
}

func (s *Store) ResolvePathByMD5(md5 string) (string, bool) {
	var p string
	err := s.QueryRow("SELECT path FROM file_index WHERE md5=?", md5).Scan(&p)
	return p, err == nil
}

// ---------- Songs ----------

const songColumns = `id,md5,title,initial,artist_ids,languages,media_type,file_path,file_name,file_ext,
	file_size,duration,audio_tracks,audio_sources,original_track,accompaniment_track,lrc_path,lrc_text,
	bg_video_id,play_count,created_at,updated_at`

func scanSong(scanner interface{ Scan(...any) error }) (model.Song, error) {
	var s model.Song
	var artistsJSON, langsJSON, tracksJSON, sourcesJSON string
	var orig, accomp sql.NullInt64
	err := scanner.Scan(&s.ID, &s.MD5, &s.Title, &s.Initial, &artistsJSON, &langsJSON, &s.MediaType,
		&s.FilePath, &s.FileName, &s.FileExt, &s.FileSize, &s.Duration, &tracksJSON, &sourcesJSON,
		&orig, &accomp, &s.LRCPath, &s.LRCText, &s.BgVideoID, &s.PlayCount, &s.CreatedAt, &s.UpdatedAt)
	if err != nil {
		return s, err
	}
	_ = json.Unmarshal([]byte(artistsJSON), &s.ArtistIDs)
	_ = json.Unmarshal([]byte(langsJSON), &s.Languages)
	_ = json.Unmarshal([]byte(tracksJSON), &s.AudioTracks)
	_ = json.Unmarshal([]byte(sourcesJSON), &s.AudioSources)
	if orig.Valid {
		v := int(orig.Int64)
		s.OriginalTrack = &v
	}
	if accomp.Valid {
		v := int(accomp.Int64)
		s.AccompanimentTrack = &v
	}
	if s.ArtistIDs == nil {
		s.ArtistIDs = []int64{}
	}
	if s.Languages == nil {
		s.Languages = []string{}
	}
	if s.AudioTracks == nil {
		s.AudioTracks = []model.AudioTrack{}
	}
	if s.AudioSources == nil {
		s.AudioSources = []model.AudioSource{}
	}
	return s, nil
}

func (s *Store) expandArtists(songs []model.Song) ([]model.Song, error) {
	if len(songs) == 0 {
		return songs, nil
	}
	rows, err := s.Query("SELECT id,name,photo,gender,nationality,initial,created_at,updated_at FROM artists")
	if err != nil {
		return songs, err
	}
	defer rows.Close()
	byID := map[int64]model.Artist{}
	for rows.Next() {
		var a model.Artist
		if err := rows.Scan(&a.ID, &a.Name, &a.Photo, &a.Gender, &a.Nationality, &a.Initial, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return songs, err
		}
		byID[a.ID] = a
	}
	for i := range songs {
		songs[i].Artists = []model.Artist{}
		for _, id := range songs[i].ArtistIDs {
			if a, ok := byID[id]; ok {
				songs[i].Artists = append(songs[i].Artists, a)
			}
		}
		// 根据 MD5 刷新音频伴奏文件路径（源文件改名/移动后仍有效）
		for j := range songs[i].AudioSources {
			if p, ok := s.ResolvePathByMD5(songs[i].AudioSources[j].MD5); ok {
				songs[i].AudioSources[j].Path = p
			}
		}
	}
	return songs, rows.Err()
}

type SongFilter struct {
	Keyword    string
	Initial    string
	ArtistID   int64
	Unassigned bool
	Language   string
	MediaType  string
	Sort       string // hot: 点播最多; new: 最近添加; 默认按首字母
	Page       int
	PageSize   int
}

func (s *Store) ListSongs(f SongFilter) ([]model.Song, int, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.Keyword != "" {
		where = append(where, "(title LIKE ? OR initial LIKE ? OR file_name LIKE ?)")
		kw := "%" + f.Keyword + "%"
		args = append(args, kw, kw, kw)
	}
	if f.Initial != "" {
		where = append(where, "initial LIKE ?")
		args = append(args, strings.ToUpper(f.Initial)+"%")
	}
	if f.MediaType != "" {
		where = append(where, "media_type=?")
		args = append(args, f.MediaType)
	}
	if f.Unassigned {
		where = append(where, "artist_ids IN ('[]','null','')")
	}
	if f.ArtistID > 0 {
		where = append(where, "EXISTS (SELECT 1 FROM json_each(CASE WHEN json_valid(artist_ids) THEN artist_ids ELSE '[]' END) WHERE value = ?)")
		args = append(args, f.ArtistID)
	}
	if f.Language != "" {
		where = append(where, "EXISTS (SELECT 1 FROM json_each(CASE WHEN json_valid(languages) THEN languages ELSE '[]' END) WHERE value = ?)")
		args = append(args, f.Language)
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.QueryRow("SELECT COUNT(*) FROM songs WHERE "+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 || f.PageSize > 200 {
		f.PageSize = 30
	}
	order := "initial, title, id"
	switch f.Sort {
	case "hot":
		order = "play_count DESC, id ASC"
	case "new":
		order = "id DESC"
	}
	q := "SELECT " + songColumns + " FROM songs WHERE " + clause + " ORDER BY " + order + " LIMIT ? OFFSET ?"
	rows, err := s.Query(q, append(args, f.PageSize, (f.Page-1)*f.PageSize)...)
	if err != nil {
		return nil, 0, err
	}
	songs := []model.Song{}
	for rows.Next() {
		so, err := scanSong(rows)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		songs = append(songs, so)
	}
	rows.Close()
	songs, err = s.expandArtists(songs)
	if err != nil {
		return nil, 0, err
	}
	return songs, total, nil
}

func (s *Store) GetSong(id int64) (model.Song, error) {
	so, err := scanSong(s.QueryRow("SELECT "+songColumns+" FROM songs WHERE id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return so, ErrNotFound
	}
	if err != nil {
		return so, err
	}
	out, err := s.expandArtists([]model.Song{so})
	if err != nil {
		return so, err
	}
	return out[0], nil
}

func (s *Store) GetSongByMD5(md5 string) (model.Song, error) {
	so, err := scanSong(s.QueryRow("SELECT "+songColumns+" FROM songs WHERE md5=?", md5))
	if errors.Is(err, sql.ErrNoRows) {
		return so, ErrNotFound
	}
	if err != nil {
		return so, err
	}
	out, err := s.expandArtists([]model.Song{so})
	if err != nil {
		return so, err
	}
	return out[0], nil
}

func (s *Store) SaveSong(so *model.Song) error {
	so.Initial = model.Initial(so.Title)
	artistIDs, _ := json.Marshal(so.ArtistIDs)
	langs, _ := json.Marshal(so.Languages)
	tracks, _ := json.Marshal(so.AudioTracks)
	sources, _ := json.Marshal(so.AudioSources)
	now := model.Now()
	if so.ID == 0 {
		so.CreatedAt, so.UpdatedAt = now, now
		res, err := s.Exec(`INSERT INTO songs(md5,title,initial,artist_ids,languages,media_type,file_path,file_name,
			file_ext,file_size,duration,audio_tracks,audio_sources,original_track,accompaniment_track,lrc_path,lrc_text,
			bg_video_id,play_count,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			so.MD5, so.Title, so.Initial, string(artistIDs), string(langs), so.MediaType, so.FilePath, so.FileName,
			so.FileExt, so.FileSize, so.Duration, string(tracks), string(sources), nullInt(so.OriginalTrack),
			nullInt(so.AccompanimentTrack), so.LRCPath, so.LRCText, so.BgVideoID, so.PlayCount, now, now)
		if err != nil {
			return err
		}
		so.ID, _ = res.LastInsertId()
		return nil
	}
	so.UpdatedAt = now
	_, err := s.Exec(`UPDATE songs SET title=?,initial=?,artist_ids=?,languages=?,media_type=?,file_path=?,
		file_name=?,file_ext=?,file_size=?,duration=?,audio_tracks=?,audio_sources=?,original_track=?,
		accompaniment_track=?,lrc_path=?,lrc_text=?,bg_video_id=?,updated_at=? WHERE id=?`,
		so.Title, so.Initial, string(artistIDs), string(langs), so.MediaType, so.FilePath, so.FileName,
		so.FileExt, so.FileSize, so.Duration, string(tracks), string(sources), nullInt(so.OriginalTrack),
		nullInt(so.AccompanimentTrack), so.LRCPath, so.LRCText, so.BgVideoID, now, so.ID)
	return err
}

func nullInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func (s *Store) DeleteSong(id int64) error {
	if _, err := s.Exec("DELETE FROM queue WHERE song_id=?", id); err != nil {
		return err
	}
	_, err := s.Exec("DELETE FROM songs WHERE id=?", id)
	return err
}

// BatchUpdateSongs 批量更新选中歌曲的歌手/语种，仅更新显式指定的字段
func (s *Store) BatchUpdateSongs(ids []int64, artistIDs []int64, languages []string, setArtists, setLangs bool) (int, error) {
	if len(ids) == 0 || (!setArtists && !setLangs) {
		return 0, nil
	}
	var aArg, lArg any
	if setArtists {
		b, _ := json.Marshal(artistIDs)
		aArg = string(b)
	}
	if setLangs {
		b, _ := json.Marshal(languages)
		lArg = string(b)
	}
	tx, err := s.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := model.Now()
	updated := 0
	for _, id := range ids {
		res, err := tx.Exec(`UPDATE songs SET artist_ids=COALESCE(?,artist_ids), languages=COALESCE(?,languages), updated_at=? WHERE id=?`,
			aArg, lArg, now, id)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		updated += int(n)
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return updated, nil
}

// BatchDeleteSongs 批量移除歌曲（同时清理播放队列引用），不删除源文件
func (s *Store) BatchDeleteSongs(ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	tx, err := s.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	deleted := 0
	for _, id := range ids {
		if _, err := tx.Exec("DELETE FROM queue WHERE song_id=?", id); err != nil {
			return 0, err
		}
		res, err := tx.Exec("DELETE FROM songs WHERE id=?", id)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		deleted += int(n)
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return deleted, nil
}

func (s *Store) CountSongs() (int, error) {
	var n int
	err := s.QueryRow("SELECT COUNT(*) FROM songs").Scan(&n)
	return n, err
}

// ---------- Queue ----------

const queueColumns = "id,song_id,song_md5,added_by,added_by_avatar,pinned,created_at"

func scanQueueItem(scanner interface{ Scan(...any) error }) (model.QueueItem, error) {
	var it model.QueueItem
	var pin int
	err := scanner.Scan(&it.ID, &it.SongID, &it.SongMD5, &it.AddedBy, &it.AddedByAvatar, &pin, &it.CreatedAt)
	it.Pinned = pin != 0
	return it, err
}

func (s *Store) ListQueue() ([]model.QueueItem, error) {
	rows, err := s.Query("SELECT " + queueColumns + " FROM queue ORDER BY pinned DESC,id ASC")
	if err != nil {
		return nil, err
	}
	items := []model.QueueItem{}
	for rows.Next() {
		it, err := scanQueueItem(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, it)
	}
	rows.Close()
	for i := range items {
		if so, err := s.GetSong(items[i].SongID); err == nil {
			items[i].Song = &so
		}
	}
	return items, nil
}

func (s *Store) Enqueue(songID int64, addedBy, addedByAvatar string) (model.QueueItem, error) {
	var it model.QueueItem
	so, err := s.GetSong(songID)
	if err != nil {
		return it, err
	}
	now := model.Now()
	res, err := s.Exec("INSERT INTO queue(song_id,song_md5,added_by,added_by_avatar,pinned,created_at) VALUES(?,?,?,?,0,?)",
		songID, so.MD5, addedBy, addedByAvatar, now)
	if err != nil {
		return it, err
	}
	it.ID, _ = res.LastInsertId()
	it.SongID, it.SongMD5, it.AddedBy, it.AddedByAvatar, it.CreatedAt, it.Song = songID, so.MD5, addedBy, addedByAvatar, now, &so
	return it, nil
}

func (s *Store) DeleteQueueItem(id int64) error {
	_, err := s.Exec("DELETE FROM queue WHERE id=?", id)
	return err
}

func (s *Store) PinQueueItem(id int64) error {
	_, err := s.Exec("UPDATE queue SET pinned=(SELECT COALESCE(MAX(pinned),0)+1 FROM queue) WHERE id=?", id)
	return err
}

// PlayNextQueueItem 把指定曲目插到当前播放曲目之后（队列第 2 位），不改变当前播放曲目
func (s *Store) PlayNextQueueItem(id int64) error {
	items, err := s.ListQueue()
	if err != nil {
		return err
	}
	if len(items) < 2 {
		return nil
	}
	idx := -1
	for i, it := range items {
		if it.ID == id {
			idx = i
			break
		}
	}
	if idx <= 0 {
		// 不存在或已是当前播放曲目，不做改动
		return nil
	}
	order := make([]model.QueueItem, 0, len(items))
	order = append(order, items[0], items[idx])
	for i, it := range items {
		if i != 0 && i != idx {
			order = append(order, it)
		}
	}
	for i, it := range order {
		if _, err := s.Exec("UPDATE queue SET pinned=? WHERE id=?", len(order)-i, it.ID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) PopQueueHead() (model.QueueItem, bool, error) {
	it, err := scanQueueItem(s.QueryRow("SELECT " + queueColumns + " FROM queue ORDER BY pinned DESC,id ASC LIMIT 1"))
	if errors.Is(err, sql.ErrNoRows) {
		return it, false, nil
	}
	if err != nil {
		return it, false, err
	}
	_, err = s.Exec("DELETE FROM queue WHERE id=?", it.ID)
	return it, true, err
}

func (s *Store) ClearQueue() error {
	_, err := s.Exec("DELETE FROM queue")
	return err
}

// ---------- Auth ----------

func (s *Store) Authenticate(username, password string) (bool, error) {
	var hash string
	err := s.QueryRow("SELECT password_hash FROM users WHERE username=?", username).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return checkPassword(hash, password), nil
}

func (s *Store) ChangePassword(username, oldPass, newPass string) error {
	ok, err := s.Authenticate(username, oldPass)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("原密码错误")
	}
	hash, err := hashPassword(newPass)
	if err != nil {
		return err
	}
	_, err = s.Exec("UPDATE users SET password_hash=? WHERE username=?", hash, username)
	return err
}

// ---------- Ads ----------

func (s *Store) ListAds(onlyEnabled bool) ([]model.Ad, error) {
	q := "SELECT id,md5,title,file_path,file_name,duration,sort_order,enabled,created_at,updated_at FROM ads"
	if onlyEnabled {
		q += " WHERE enabled=1"
	}
	q += " ORDER BY sort_order ASC, id ASC"
	rows, err := s.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Ad{}
	for rows.Next() {
		var a model.Ad
		var en int
		if err := rows.Scan(&a.ID, &a.MD5, &a.Title, &a.FilePath, &a.FileName, &a.Duration, &a.SortOrder, &en, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		a.Enabled = en != 0
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) GetAd(id int64) (model.Ad, error) {
	var a model.Ad
	var en int
	err := s.QueryRow("SELECT id,md5,title,file_path,file_name,duration,sort_order,enabled,created_at,updated_at FROM ads WHERE id=?", id).
		Scan(&a.ID, &a.MD5, &a.Title, &a.FilePath, &a.FileName, &a.Duration, &a.SortOrder, &en, &a.CreatedAt, &a.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	a.Enabled = en != 0
	return a, err
}

func (s *Store) GetAdByMD5(md5 string) (model.Ad, error) {
	var a model.Ad
	var en int
	err := s.QueryRow("SELECT id,md5,title,file_path,file_name,duration,sort_order,enabled,created_at,updated_at FROM ads WHERE md5=?", md5).
		Scan(&a.ID, &a.MD5, &a.Title, &a.FilePath, &a.FileName, &a.Duration, &a.SortOrder, &en, &a.CreatedAt, &a.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	a.Enabled = en != 0
	return a, err
}

func (s *Store) SaveAd(a *model.Ad) error {
	now := model.Now()
	en := 0
	if a.Enabled {
		en = 1
	}
	if a.ID == 0 {
		a.CreatedAt, a.UpdatedAt = now, now
		res, err := s.Exec(`INSERT INTO ads(md5,title,file_path,file_name,duration,sort_order,enabled,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?)`, a.MD5, a.Title, a.FilePath, a.FileName, a.Duration, a.SortOrder, en, now, now)
		if err != nil {
			return err
		}
		a.ID, _ = res.LastInsertId()
		return nil
	}
	a.UpdatedAt = now
	_, err := s.Exec(`UPDATE ads SET title=?,file_path=?,file_name=?,duration=?,sort_order=?,enabled=?,updated_at=? WHERE id=?`,
		a.Title, a.FilePath, a.FileName, a.Duration, a.SortOrder, en, now, a.ID)
	return err
}

func (s *Store) DeleteAd(id int64) error {
	_, err := s.Exec("DELETE FROM ads WHERE id=?", id)
	return err
}

// AdAbsPath 将 "<adRootID>/<相对路径>" 解析为广告目录内的绝对路径，阻止越界访问
func (s *Store) AdAbsPath(rel string) (string, error) {
	rootStr := ""
	sub := rel
	if i := strings.IndexByte(rel, '/'); i > 0 {
		if id, err := strconv.ParseInt(rel[:i], 10, 64); err == nil && id > 0 {
			if r, err := s.GetAdRoot(id); err == nil {
				rootStr = r.Path
				sub = rel[i+1:]
			}
		}
	}
	if rootStr == "" {
		return "", fmt.Errorf("请先到后台「开屏广告」添加广告目录")
	}
	root, err := filepath.Abs(rootStr)
	if err != nil {
		return "", err
	}
	clean := filepath.Clean("/" + filepath.ToSlash(sub))
	abs := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(clean, "/")))
	if abs != root && !strings.HasPrefix(abs, root+string(filepath.Separator)) {
		return "", fmt.Errorf("invalid ad path")
	}
	return abs, nil
}

// SongAbsPath 将相对路径解析为绝对文件路径，阻止越界访问
// SongAbsPath 解析曲库相对路径：必须带 "<rootID>/<相对路径>" 前缀定位到后台配置的曲库目录；
// 单独传入 "<rootID>" 返回该根目录本身。
func (s *Store) SongAbsPath(rel string) (string, error) {
	rootStr := ""
	sub := rel
	if i := strings.IndexByte(rel, '/'); i > 0 {
		if id, err := strconv.ParseInt(rel[:i], 10, 64); err == nil && id > 0 {
			if r, err := s.GetMediaRoot(id); err == nil {
				rootStr = r.Path
				sub = rel[i+1:]
			}
		}
	} else if id, err := strconv.ParseInt(rel, 10, 64); err == nil && id > 0 {
		if r, err := s.GetMediaRoot(id); err == nil {
			return filepath.Abs(r.Path)
		}
	}
	if rootStr == "" {
		return "", fmt.Errorf("请先到后台「目录扫描」添加曲库目录")
	}
	root, err := filepath.Abs(rootStr)
	if err != nil {
		return "", err
	}
	clean := filepath.Clean("/" + filepath.ToSlash(sub))
	abs := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(clean, "/")))
	if abs != root && !strings.HasPrefix(abs, root+string(filepath.Separator)) {
		return "", fmt.Errorf("invalid path")
	}
	return abs, nil
}

// ---------- TickerAds ----------

func (s *Store) ListTickerAds(onlyEnabled bool) ([]model.TickerAd, error) {
	q := "SELECT id,text,sort_order,enabled,created_at,updated_at FROM ticker_ads"
	if onlyEnabled {
		q += " WHERE enabled=1"
	}
	q += " ORDER BY sort_order ASC, id ASC"
	rows, err := s.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.TickerAd{}
	for rows.Next() {
		var a model.TickerAd
		var en int
		if err := rows.Scan(&a.ID, &a.Text, &a.SortOrder, &en, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		a.Enabled = en != 0
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) GetTickerAd(id int64) (model.TickerAd, error) {
	var a model.TickerAd
	var en int
	err := s.QueryRow("SELECT id,text,sort_order,enabled,created_at,updated_at FROM ticker_ads WHERE id=?", id).
		Scan(&a.ID, &a.Text, &a.SortOrder, &en, &a.CreatedAt, &a.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	a.Enabled = en != 0
	return a, err
}

func (s *Store) CreateTickerAd(a *model.TickerAd) error {
	now := model.Now()
	// 未指定排序时默认追加到列表末尾，避免新数据与旧数据排序值相同导致无法调整顺序
	if a.SortOrder <= 0 {
		var maxOrder int
		if err := s.QueryRow("SELECT COALESCE(MAX(sort_order),0) FROM ticker_ads").Scan(&maxOrder); err == nil {
			a.SortOrder = maxOrder + 1
		}
	}
	a.CreatedAt, a.UpdatedAt = now, now
	en := 0
	if a.Enabled {
		en = 1
	}
	res, err := s.Exec("INSERT INTO ticker_ads(text,sort_order,enabled,created_at,updated_at) VALUES(?,?,?,?,?)",
		a.Text, a.SortOrder, en, a.CreatedAt, a.UpdatedAt)
	if err != nil {
		return err
	}
	a.ID, _ = res.LastInsertId()
	return nil
}

func (s *Store) SaveTickerAd(a *model.TickerAd) error {
	a.UpdatedAt = model.Now()
	en := 0
	if a.Enabled {
		en = 1
	}
	_, err := s.Exec("UPDATE ticker_ads SET text=?,sort_order=?,enabled=?,updated_at=? WHERE id=?",
		a.Text, a.SortOrder, en, a.UpdatedAt, a.ID)
	return err
}

func (s *Store) DeleteTickerAd(id int64) error {
	_, err := s.Exec("DELETE FROM ticker_ads WHERE id=?", id)
	return err
}

// ReorderTickerAds 按给定 id 顺序把滚动广告排序值重写为 1..n
func (s *Store) ReorderTickerAds(ids []int64) error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := model.Now()
	for i, id := range ids {
		if _, err := tx.Exec("UPDATE ticker_ads SET sort_order=?, updated_at=? WHERE id=?", i+1, now, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ---------- Interactions ----------

const interactionColumns = "id,name,danmaku,audio_path,sort_order,enabled,created_at,updated_at"

func scanInteraction(scanner interface{ Scan(...any) error }) (model.Interaction, error) {
	var a model.Interaction
	var en int
	err := scanner.Scan(&a.ID, &a.Name, &a.Danmaku, &a.AudioPath, &a.SortOrder, &en, &a.CreatedAt, &a.UpdatedAt)
	a.Enabled = en != 0
	return a, err
}

func (s *Store) ListInteractions(onlyEnabled bool) ([]model.Interaction, error) {
	q := "SELECT " + interactionColumns + " FROM interactions"
	if onlyEnabled {
		q += " WHERE enabled=1"
	}
	q += " ORDER BY sort_order ASC, id ASC"
	rows, err := s.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Interaction{}
	for rows.Next() {
		a, err := scanInteraction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) GetInteraction(id int64) (model.Interaction, error) {
	a, err := scanInteraction(s.QueryRow("SELECT "+interactionColumns+" FROM interactions WHERE id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

func (s *Store) SaveInteraction(a *model.Interaction) error {
	now := model.Now()
	en := 0
	if a.Enabled {
		en = 1
	}
	if a.ID == 0 {
		a.CreatedAt, a.UpdatedAt = now, now
		res, err := s.Exec(`INSERT INTO interactions(name,danmaku,audio_path,sort_order,enabled,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?)`, a.Name, a.Danmaku, a.AudioPath, a.SortOrder, en, now, now)
		if err != nil {
			return err
		}
		a.ID, _ = res.LastInsertId()
		return nil
	}
	a.UpdatedAt = now
	_, err := s.Exec(`UPDATE interactions SET name=?,danmaku=?,audio_path=?,sort_order=?,enabled=?,updated_at=? WHERE id=?`,
		a.Name, a.Danmaku, a.AudioPath, a.SortOrder, en, now, a.ID)
	return err
}

func (s *Store) DeleteInteraction(id int64) error {
	_, err := s.Exec("DELETE FROM interactions WHERE id=?", id)
	return err
}

// ---------- CustomButtons ----------

const customButtonColumns = "id,name,url,method,body_template,cooldown,sort_order,enabled,created_at,updated_at"

func scanCustomButton(scanner interface{ Scan(...any) error }) (model.CustomButton, error) {
	var b model.CustomButton
	var en int
	err := scanner.Scan(&b.ID, &b.Name, &b.URL, &b.Method, &b.BodyTemplate, &b.Cooldown, &b.SortOrder, &en, &b.CreatedAt, &b.UpdatedAt)
	b.Enabled = en != 0
	return b, err
}

func (s *Store) ListCustomButtons(onlyEnabled bool) ([]model.CustomButton, error) {
	q := "SELECT " + customButtonColumns + " FROM custom_buttons"
	if onlyEnabled {
		q += " WHERE enabled=1"
	}
	q += " ORDER BY sort_order ASC, id ASC"
	rows, err := s.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.CustomButton{}
	for rows.Next() {
		b, err := scanCustomButton(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) GetCustomButton(id int64) (model.CustomButton, error) {
	b, err := scanCustomButton(s.QueryRow("SELECT "+customButtonColumns+" FROM custom_buttons WHERE id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, err
}

func (s *Store) SaveCustomButton(b *model.CustomButton) error {
	now := model.Now()
	en := 0
	if b.Enabled {
		en = 1
	}
	if b.Method != "GET" {
		b.Method = "POST"
	}
	if b.Cooldown < 0 {
		b.Cooldown = 0
	}
	if b.Cooldown > 3600 {
		b.Cooldown = 3600
	}
	if b.ID == 0 {
		b.CreatedAt, b.UpdatedAt = now, now
		res, err := s.Exec(`INSERT INTO custom_buttons(name,url,method,body_template,cooldown,sort_order,enabled,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?)`, b.Name, b.URL, b.Method, b.BodyTemplate, b.Cooldown, b.SortOrder, en, now, now)
		if err != nil {
			return err
		}
		b.ID, _ = res.LastInsertId()
		return nil
	}
	b.UpdatedAt = now
	_, err := s.Exec(`UPDATE custom_buttons SET name=?,url=?,method=?,body_template=?,cooldown=?,sort_order=?,enabled=?,updated_at=? WHERE id=?`,
		b.Name, b.URL, b.Method, b.BodyTemplate, b.Cooldown, b.SortOrder, en, now, b.ID)
	return err
}

func (s *Store) DeleteCustomButton(id int64) error {
	_, err := s.Exec("DELETE FROM custom_buttons WHERE id=?", id)
	return err
}

// ---------- BgVideos ----------

const bgVideoColumns = "id,name,file_path,duration,width,height,file_size,sort_order,enabled,created_at,updated_at"

func scanBgVideo(scanner interface{ Scan(...any) error }) (model.BgVideo, error) {
	var b model.BgVideo
	var en int
	err := scanner.Scan(&b.ID, &b.Name, &b.FilePath, &b.Duration, &b.Width, &b.Height,
		&b.FileSize, &b.SortOrder, &en, &b.CreatedAt, &b.UpdatedAt)
	b.Enabled = en != 0
	return b, err
}

func (s *Store) ListBgVideos(onlyEnabled bool) ([]model.BgVideo, error) {
	q := "SELECT " + bgVideoColumns + " FROM bg_videos"
	if onlyEnabled {
		q += " WHERE enabled=1"
	}
	q += " ORDER BY sort_order ASC, id ASC"
	rows, err := s.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.BgVideo{}
	for rows.Next() {
		b, err := scanBgVideo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) GetBgVideo(id int64) (model.BgVideo, error) {
	b, err := scanBgVideo(s.QueryRow("SELECT "+bgVideoColumns+" FROM bg_videos WHERE id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, err
}

func (s *Store) SaveBgVideo(b *model.BgVideo) error {
	now := model.Now()
	en := 0
	if b.Enabled {
		en = 1
	}
	if b.ID == 0 {
		b.CreatedAt, b.UpdatedAt = now, now
		res, err := s.Exec(`INSERT INTO bg_videos(name,file_path,duration,width,height,file_size,sort_order,enabled,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?)`, b.Name, b.FilePath, b.Duration, b.Width, b.Height, b.FileSize, b.SortOrder, en, now, now)
		if err != nil {
			return err
		}
		b.ID, _ = res.LastInsertId()
		return nil
	}
	b.UpdatedAt = now
	_, err := s.Exec(`UPDATE bg_videos SET name=?,file_path=?,duration=?,width=?,height=?,file_size=?,sort_order=?,enabled=?,updated_at=? WHERE id=?`,
		b.Name, b.FilePath, b.Duration, b.Width, b.Height, b.FileSize, b.SortOrder, en, now, b.ID)
	return err
}

func (s *Store) DeleteBgVideo(id int64) error {
	if _, err := s.Exec("UPDATE songs SET bg_video_id=0 WHERE bg_video_id=?", id); err != nil {
		return err
	}
	_, err := s.Exec("DELETE FROM bg_videos WHERE id=?", id)
	return err
}

// ---------- MediaRoots & AdRoots ----------

const (
	rootColumns  = "id,path,enabled,sort_order,created_at,updated_at"
	mediaRootTbl = "media_roots"
	adRootTbl    = "ad_roots"
)

func scanRoot(scanner interface{ Scan(...any) error }) (model.MediaRoot, error) {
	var r model.MediaRoot
	var en int
	err := scanner.Scan(&r.ID, &r.Path, &en, &r.SortOrder, &r.CreatedAt, &r.UpdatedAt)
	r.Enabled = en != 0
	return r, err
}

func (s *Store) listRoots(tbl string, onlyEnabled bool) ([]model.MediaRoot, error) {
	q := "SELECT " + rootColumns + " FROM " + tbl
	if onlyEnabled {
		q += " WHERE enabled=1"
	}
	q += " ORDER BY sort_order ASC, id ASC"
	rows, err := s.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.MediaRoot{}
	for rows.Next() {
		r, err := scanRoot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) getRoot(tbl string, id int64) (model.MediaRoot, error) {
	r, err := scanRoot(s.QueryRow("SELECT "+rootColumns+" FROM "+tbl+" WHERE id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

func (s *Store) saveRoot(tbl string, r *model.MediaRoot) error {
	now := model.Now()
	en := 0
	if r.Enabled {
		en = 1
	}
	if r.ID == 0 {
		r.CreatedAt, r.UpdatedAt = now, now
		res, err := s.Exec(`INSERT INTO `+tbl+`(path,enabled,sort_order,created_at,updated_at) VALUES(?,?,?,?,?)`,
			r.Path, en, r.SortOrder, now, now)
		if err != nil {
			return err
		}
		r.ID, _ = res.LastInsertId()
		return nil
	}
	r.UpdatedAt = now
	_, err := s.Exec(`UPDATE `+tbl+` SET path=?,enabled=?,sort_order=?,updated_at=? WHERE id=?`,
		r.Path, en, r.SortOrder, now, r.ID)
	return err
}

func (s *Store) deleteRoot(tbl string, id int64) error {
	_, err := s.Exec("DELETE FROM "+tbl+" WHERE id=?", id)
	return err
}

func (s *Store) ListMediaRoots(onlyEnabled bool) ([]model.MediaRoot, error) {
	return s.listRoots(mediaRootTbl, onlyEnabled)
}

func (s *Store) GetMediaRoot(id int64) (model.MediaRoot, error) {
	return s.getRoot(mediaRootTbl, id)
}

func (s *Store) SaveMediaRoot(r *model.MediaRoot) error {
	return s.saveRoot(mediaRootTbl, r)
}

func (s *Store) DeleteMediaRoot(id int64) error {
	return s.deleteRoot(mediaRootTbl, id)
}

func (s *Store) ListAdRoots(onlyEnabled bool) ([]model.AdRoot, error) {
	return s.listRoots(adRootTbl, onlyEnabled)
}

func (s *Store) GetAdRoot(id int64) (model.AdRoot, error) {
	return s.getRoot(adRootTbl, id)
}

func (s *Store) SaveAdRoot(r *model.AdRoot) error {
	return s.saveRoot(adRootTbl, r)
}

func (s *Store) DeleteAdRoot(id int64) error {
	return s.deleteRoot(adRootTbl, id)
}

// ResolveBgVideoForSong 纯音频歌曲的背景视频：指定素材优先，未指定则按歌曲 ID 在启用素材中稳定分配
func (s *Store) ResolveBgVideoForSong(song model.Song) (*model.BgVideo, error) {
	list, err := s.ListBgVideos(true)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	if song.BgVideoID > 0 {
		for i := range list {
			if list[i].ID == song.BgVideoID {
				return &list[i], nil
			}
		}
	}
	idx := 0
	if song.ID > 0 {
		idx = int(song.ID % int64(len(list)))
	}
	return &list[idx], nil
}
