package media

import (
	"io/fs"
	"os"
	"path/filepath"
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

// Scan 扫描独立只读广告目录，按 MD5 关联，保留排序与启用状态
func (s *AdScanner) Scan() (AdScanResult, error) {
	var res AdScanResult
	root, err := filepath.Abs(s.cfg.AdDir)
	if err != nil {
		return res, err
	}
	if _, err := os.Stat(root); err != nil {
		return res, nil // 广告目录未挂载时视为无广告
	}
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
		probe, err := ffmpeg.Probe(s.cfg.FFprobeBin(), abs)
		if err != nil {
			res.Errors++
			continue
		}
		fileName := filepath.Base(rel)
		title := strings.TrimSuffix(fileName, filepath.Ext(fileName))
		existing, err := s.store.GetAdByMD5(sum)
		if err == nil {
			changed := existing.FilePath != rel || existing.FileName != fileName
			existing.FilePath, existing.FileName = rel, fileName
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
			FilePath:  rel,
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
	return res, nil
}
