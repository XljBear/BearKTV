package media

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"homektv/internal/model"
)

// RepairAmpArtists 修复历史数据中「A&B」被当成一个歌手或整串未关联的问题：
// 按文件名开头的 & 歌手组拆成独立歌手、修正歌名与语种，并清理不再被引用的旧组合歌手。
// 幂等：处理完成后再次执行不会改动任何数据。
func (s *Scanner) RepairAmpArtists() error {
	artists, err := s.store.ListArtists("")
	if err != nil {
		return err
	}
	idx := newArtistIndex(artists)

	// 一次性按 id 读入全部歌曲后再更新：修复会改 title，若边分页边改会打乱排序游标导致漏行
	type songRow struct {
		id        int64
		title     string
		artistIDs []int64
		languages []string
		fileName  string
	}
	rows, err := s.store.Query("SELECT id,title,artist_ids,languages,file_name FROM songs ORDER BY id")
	if err != nil {
		return err
	}
	list := []songRow{}
	for rows.Next() {
		var r songRow
		var idsRaw, langsRaw string
		if err := rows.Scan(&r.id, &r.title, &idsRaw, &langsRaw, &r.fileName); err != nil {
			rows.Close()
			return err
		}
		_ = json.Unmarshal([]byte(idsRaw), &r.artistIDs)
		_ = json.Unmarshal([]byte(langsRaw), &r.languages)
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for _, so := range list {
		stem := strings.TrimSuffix(so.fileName, filepath.Ext(so.fileName))
		parts := splitTitleParts(stem)
		chunks := titleChunks(parts)
		amp := []nameChunk{}
		for _, c := range chunks {
			if c.ampGroup > 0 {
				amp = append(amp, c)
			}
		}
		if len(amp) == 0 {
			continue
		}
		remove := map[int]bool{}
		ids := []int64{}
		seen := map[int64]bool{}
		allChinese := true
		for _, c := range amp {
			if !validInferToken(c.text) {
				continue
			}
			a, ok := idx.lookup(c.text)
			if !ok {
				created, e := s.store.GetOrCreateArtist(c.text)
				if e != nil {
					continue
				}
				a = created
				idx.exact[c.text] = a
				if key := model.NormalizeArtist(c.text); key != "" {
					idx.norm[key] = a
				}
			}
			remove[c.index] = true
			if !seen[a.ID] {
				seen[a.ID] = true
				ids = append(ids, a.ID)
				if !model.IsAllChinese(a.Name) {
					allChinese = false
				}
			}
		}
		if len(ids) == 0 {
			continue
		}
		title := stripChunks(parts, remove)
		if title == "" {
			title = stem
		}
		langs := so.languages
		changed := false
		if !equalIDSet(so.artistIDs, ids) {
			changed = true
		}
		if title != so.title {
			changed = true
		}
		if allChinese && len(langs) == 0 {
			langs = []string{"国语"}
			changed = true
		}
		if !changed {
			continue
		}
		idsJSON, _ := json.Marshal(ids)
		langsJSON, _ := json.Marshal(langs)
		if _, err := s.store.Exec(
			"UPDATE songs SET title=?, initial=?, artist_ids=?, languages=?, updated_at=? WHERE id=?",
			title, model.Initial(title), string(idsJSON), string(langsJSON), model.Now(), so.id,
		); err != nil {
			return err
		}
	}

	// 清理已被拆分、且不再被任何歌曲引用、无头像的旧「A&B」组合歌手
	artists, err = s.store.ListArtists("")
	if err != nil {
		return err
	}
	for _, a := range artists {
		if !strings.Contains(a.Name, "&") && !strings.Contains(a.Name, "＆") {
			continue
		}
		if a.Photo != "" {
			continue
		}
		inUse, err := s.artistInUse(a.ID)
		if err != nil {
			return err
		}
		if inUse {
			continue
		}
		if err := s.store.DeleteArtist(a.ID); err != nil {
			return err
		}
	}
	return nil
}

func equalIDSet(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[int64]bool{}
	for _, id := range a {
		seen[id] = true
	}
	for _, id := range b {
		if !seen[id] {
			return false
		}
	}
	return true
}

func (s *Scanner) artistInUse(id int64) (bool, error) {
	rows, err := s.store.Query("SELECT artist_ids FROM songs")
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return false, err
		}
		var ids []int64
		if err := json.Unmarshal([]byte(raw), &ids); err != nil {
			continue
		}
		for _, x := range ids {
			if x == id {
				return true, nil
			}
		}
	}
	return false, rows.Err()
}
