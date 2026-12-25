package media

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"homektv/internal/config"
	"homektv/internal/db"
	"homektv/internal/ffmpeg"
	"homektv/internal/model"
)

type AdScanner struct {
	cfg   *config.Config
	store *db.Store
}

func NewAdScanner(cfg *config.Config, store *db.Store) *AdScanner {
	return &AdScanner{cfg: cfg, store: store}
}

type AdScanResult struct {
	Scanned   int `json:"scanned"`
	Added     int `json:"added"`
	Updated   int `json:"updated"`
	Unchanged int `json:"unchanged"`
	Errors    int `json:"errors"`
}

// Scan 扫描后台自行添加的广告目录，按 MD5 关联，保留排序与启用状态。
// rootID > 0 时仅扫描该目录（即使该目录当前禁用），否则扫描所有启用目录。
func (s *AdScanner) Scan(rootID int64) (AdScanResult, error) {
	var res AdScanResult
	var roots []model.AdRoot
	if rootID > 0 {
		r, err := s.store.GetAdRoot(rootID)
		if err != nil {
			return res, err
		}
		roots = []model.AdRoot{r}
	} else {
		var err error
		roots, err = s.store.ListAdRoots(true)
		if err != nil {
			return res, err
		}
	}
	seenMD5 := map[string]bool{}
	for _, rt := range roots {
		root, err := filepath.Abs(rt.Path)
		if err != nil {
			res.Errors++
			continue
		}
		if _, err := os.Stat(root); err != nil {
			res.Errors++
			continue
		}
		prefix := strconv.FormatInt(rt.ID, 10) + "/"
		files := []string{}
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			name := d.Name()
			if strings.HasPrefix(name, ".") {
				return nil
			}
			if ffmpeg.MediaType(strings.ToLower(filepath.Ext(name))) != "video" {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			files = append(files, filepath.ToSlash(rel))
			return nil
		})

		for _, rel := range files {
			res.Scanned++
			abs := filepath.Join(root, filepath.FromSlash(rel))
			if _, err := os.Stat(abs); err != nil {
				res.Errors++
				continue
			}
			sum, err := ffmpeg.HashFile(abs)
			if err != nil {
				res.Errors++
				continue
			}
			// 多个目录中添加了同一视频时，只按目录顺序处理第一次出现的
			if seenMD5[sum] {
				continue
			}
			seenMD5[sum] = true
			probe, err := ffmpeg.Probe(s.cfg.FFprobeBin(), abs)
			if err != nil {
				res.Errors++
				continue
			}
			fileName := filepath.Base(rel)
			title := strings.TrimSuffix(fileName, filepath.Ext(fileName))
			dbPath := prefix + rel
			existing, err := s.store.GetAdByMD5(sum)
			if err == nil {
				changed := existing.FilePath != dbPath || existing.FileName != fileName
				existing.FilePath, existing.FileName = dbPath, fileName
				if probe.Duration > 0 && existing.Duration == 0 {
					existing.Duration = probe.Duration
					changed = true
				}
				if changed {
					if err := s.store.SaveAd(&existing); err != nil {
						res.Errors++
						continue
					}
					res.Updated++
				} else {
					res.Unchanged++
				}
				continue
			}
			ads, err := s.store.ListAds(false)
			if err != nil {
				res.Errors++
				continue
			}
			maxOrder := 0
			for _, a := range ads {
				if a.SortOrder > maxOrder {
					maxOrder = a.SortOrder
				}
			}
			ad := model.Ad{
				MD5:       sum,
				Title:     title,
				FilePath:  dbPath,
				FileName:  fileName,
				Duration:  probe.Duration,
				SortOrder: maxOrder + 1,
				Enabled:   true,
			}
			if err := s.store.SaveAd(&ad); err != nil {
				res.Errors++
				continue
			}
			res.Added++
		}
	}
	return res, nil
}
