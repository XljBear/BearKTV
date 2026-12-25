package media

import (
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"homektv/internal/model"
)

// 常见文件名分隔符：半角/全角连字符、破折号、空格、全角空格、下划线、波浪号及常见中英文标点
var titleSepRe = regexp.MustCompile(`[\s\x{3000}\-－–—_~、，,;；|/＋+]+`)
var titleEdgeTrim = " \t\u3000-－–—_~、，,;；|/＋+"

// ImportMeta 扫描导入新文件时自动推断出的元数据（MD5 可选，用于避免重复计算）
type ImportMeta struct {
	Title     string
	ArtistIDs []int64
	MD5       string
}

type pendingFile struct {
	rel  string
	md5  string
	size int64
}

type titlePart struct {
	text  string
	isSep bool
}

type nameChunk struct {
	text  string
	index int // 在 titlePart 切片中的下标
}

type artistIndex struct {
	exact map[string]model.Artist
	norm  map[string]model.Artist
}

func newArtistIndex(list []model.Artist) *artistIndex {
	idx := &artistIndex{exact: map[string]model.Artist{}, norm: map[string]model.Artist{}}
	for _, a := range list {
		if name := strings.TrimSpace(a.Name); name != "" {
			idx.exact[name] = a
		}
		if key := model.NormalizeArtist(a.Name); key != "" {
			idx.norm[key] = a
		}
	}
	return idx
}

func (idx *artistIndex) lookup(name string) (model.Artist, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return model.Artist{}, false
	}
	if a, ok := idx.exact[name]; ok {
		return a, true
	}
	if key := model.NormalizeArtist(name); key != "" {
		if a, ok := idx.norm[key]; ok {
			return a, true
		}
	}
	return model.Artist{}, false
}

func splitTitleParts(title string) []titlePart {
	locs := titleSepRe.FindAllStringIndex(title, -1)
	parts := []titlePart{}
	pos := 0
	for _, loc := range locs {
		if loc[0] > pos {
			parts = append(parts, titlePart{text: title[pos:loc[0]]})
		}
		parts = append(parts, titlePart{text: title[loc[0]:loc[1]], isSep: true})
		pos = loc[1]
	}
	if pos < len(title) {
		parts = append(parts, titlePart{text: title[pos:]})
	}
	return parts
}

func titleChunks(parts []titlePart) []nameChunk {
	out := []nameChunk{}
	for i, p := range parts {
		if !p.isSep && p.text != "" {
			out = append(out, nameChunk{text: p.text, index: i})
		}
	}
	return out
}

// stripChunks 从文件名中剔除命中的歌手片段及其紧邻的一个分隔符，保留剩余部分的原始排版
func stripChunks(parts []titlePart, remove map[int]bool) string {
	del := make([]bool, len(parts))
	for idx := range remove {
		if idx < 0 || idx >= len(parts) || parts[idx].isSep {
			continue
		}
		del[idx] = true
		if idx+1 < len(parts) && parts[idx+1].isSep {
			del[idx+1] = true
		} else if idx-1 >= 0 && parts[idx-1].isSep {
			del[idx-1] = true
		}
	}
	var b strings.Builder
	for i, p := range parts {
		if !del[i] {
			b.WriteString(p.text)
		}
	}
	return strings.Trim(b.String(), titleEdgeTrim)
}

// stripArtistSubstring 目录名已确定为歌手但文件名未按分隔符独立出现歌手名时，剔除首次出现的歌手子串
func stripArtistSubstring(title, artistName string) (string, bool) {
	if len([]rune(artistName)) < 2 {
		return title, false
	}
	if i := strings.Index(title, artistName); i >= 0 {
		out := strings.Trim(title[:i]+title[i+len(artistName):], titleEdgeTrim)
		if out != "" {
			return out, true
		}
	}
	return title, false
}

// validInferToken 过滤明显不适合作为新歌手名的片段（单字、纯数字、过长片段等）
func validInferToken(s string) bool {
	rs := []rune(s)
	if len(rs) < 2 || len(rs) > 12 {
		return false
	}
	for _, r := range rs {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

type inferCandidate struct {
	rel    string
	stem   string
	parts  []titlePart
	chunks []nameChunk
	md5    string
}

// planNewFiles 按三级规则为本次新发现的媒体文件推断歌名与歌手：
// 1. 上级目录名是已存在歌手 → 目录内全部关联，并剔除文件名中的歌手与分隔符
// 2. 文件名按常见分隔符拆分后存在已存在歌手 → 关联并剔除歌手与分隔符
// 3. 以上都找不到时，对本批次未命中文件的各片段做精确计数，出现 >= 2 次的片段作为新歌手创建
func (s *Scanner) planNewFiles(files []pendingFile) (map[string]ImportMeta, error) {
	plans := map[string]ImportMeta{}
	if len(files) == 0 {
		return plans, nil
	}
	artists, err := s.store.ListArtists("")
	if err != nil {
		return plans, err
	}
	idx := newArtistIndex(artists)

	unresolved := []*inferCandidate{}

	for _, f := range files {
		stem := strings.TrimSuffix(filepath.Base(f.rel), filepath.Ext(f.rel))
		dirName := filepath.Base(filepath.Dir(f.rel))
		meta := ImportMeta{MD5: f.md5, Title: stem}
		ids := []int64{}
		seen := map[int64]bool{}
		addArtist := func(id int64) {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}

		// 规则 1：上级目录名匹配已存在歌手
		if dirArtist, ok := idx.lookup(dirName); ok {
			addArtist(dirArtist.ID)
			parts := splitTitleParts(stem)
			chunks := titleChunks(parts)
			remove := map[int]bool{}
			matched := false
			for _, c := range chunks {
				if a, ok := idx.lookup(c.text); ok {
					addArtist(a.ID)
					remove[c.index] = true
					if a.ID == dirArtist.ID {
						matched = true
					}
				}
			}
			if !matched {
				if stripped, ok := stripArtistSubstring(stem, dirArtist.Name); ok {
					stem = stripped
					parts = splitTitleParts(stem)
					chunks = titleChunks(parts)
					remove = map[int]bool{}
					for _, c := range chunks {
						if a, ok := idx.lookup(c.text); ok {
							addArtist(a.ID)
							remove[c.index] = true
						}
					}
				}
			}
			title := stripChunks(parts, remove)
			if title == "" {
				title = stem
			}
			if title == "" {
				title = strings.TrimSuffix(filepath.Base(f.rel), filepath.Ext(f.rel))
			}
			meta.Title, meta.ArtistIDs = title, ids
			plans[f.rel] = meta
			continue
		}

		// 规则 2：按分隔符拆分后匹配已存在歌手
		parts := splitTitleParts(stem)
		chunks := titleChunks(parts)
		remove := map[int]bool{}
		for _, c := range chunks {
			if a, ok := idx.lookup(c.text); ok {
				addArtist(a.ID)
				remove[c.index] = true
			}
		}
		if len(ids) > 0 {
			title := stripChunks(parts, remove)
			if title == "" {
				title = stem
			}
			meta.Title, meta.ArtistIDs = title, ids
			plans[f.rel] = meta
			continue
		}

		// 规则 3 候选：等待整批计数后再判断
		unresolved = append(unresolved, &inferCandidate{
			rel: f.rel, stem: stem, parts: parts, chunks: chunks, md5: f.md5,
		})
	}

	if len(unresolved) > 0 {
		idsByRel := s.inferNewArtists(unresolved)
		for _, c := range unresolved {
			ids := idsByRel[c.rel]
			if ids == nil {
				ids = []int64{}
			}
			plans[c.rel] = ImportMeta{MD5: c.md5, Title: c.stem, ArtistIDs: ids}
		}
	}
	return plans, nil
}

// inferNewArtists 执行规则 3 的精确计数：只把出现 >= 2 次的片段创建新艺人，不做近似/错字合并
func (s *Scanner) inferNewArtists(items []*inferCandidate) map[string][]int64 {
	counts := map[string]int{}
	for _, it := range items {
		for _, c := range it.chunks {
			if validInferToken(c.text) {
				counts[c.text]++
			}
		}
	}
	canonicalSet := map[string]bool{}
	for text, n := range counts {
		if n >= 2 {
			canonicalSet[text] = true
		}
	}
	if len(canonicalSet) == 0 {
		return map[string][]int64{}
	}
	artistIDs := map[string]int64{}
	for name := range canonicalSet {
		a, err := s.store.GetOrCreateArtist(name)
		if err != nil {
			continue
		}
		artistIDs[name] = a.ID
	}

	idsByRel := map[string][]int64{}
	for _, it := range items {
		remove := map[int]bool{}
		ids := []int64{}
		seen := map[int64]bool{}
		for _, c := range it.chunks {
			id, ok := artistIDs[c.text]
			if !ok {
				continue
			}
			remove[c.index] = true
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			idsByRel[it.rel] = []int64{}
			continue
		}
		idsByRel[it.rel] = ids
		if title := stripChunks(it.parts, remove); title != "" {
			it.stem = title
		}
	}
	return idsByRel
}
