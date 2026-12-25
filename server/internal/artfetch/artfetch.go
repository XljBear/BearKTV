// Package artfetch 通过网易云音乐公开 Web 搜索接口按艺人姓名查找头像，并下载到本地 uploads 目录。
package artfetch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const defaultSearchBase = "https://music.163.com"

var (
	ErrNotFound = errors.New("未找到完全匹配的艺人")
	ErrNoPhoto  = errors.New("匹配的艺人没有头像")
	ErrBadURL   = errors.New("仅允许下载网易云图片地址")
	ErrBadImage = errors.New("下载内容不是有效图片")
)

type Candidate struct {
	ID     int64    `json:"id"`
	Name   string   `json:"name"`
	PicURL string   `json:"pic_url"`
	Alias  []string `json:"alias,omitempty"`
}

type Client struct {
	baseURL string
	http    *http.Client
}

func New() *Client {
	return &Client{
		baseURL: defaultSearchBase,
		http:    &http.Client{Timeout: 12 * time.Second},
	}
}

// NewWithBase 供测试注入自定义接口地址与 HTTP 客户端
func NewWithBase(baseURL string, hc *http.Client) *Client {
	if hc == nil {
		hc = &http.Client{Timeout: 12 * time.Second}
	}
	return &Client{baseURL: strings.TrimRight(baseURL, "/"), http: hc}
}

type searchResponse struct {
	Result struct {
		Artists []struct {
			ID     int64    `json:"id"`
			Name   string   `json:"name"`
			PicURL string   `json:"picUrl"`
			Alias  []string `json:"alias"`
		} `json:"artists"`
	} `json:"result"`
}

// Search 按关键字搜索歌手，返回候选列表（保留接口原顺序）
func (c *Client) Search(ctx context.Context, keyword string, limit int) ([]Candidate, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, errors.New("搜索关键字不能为空")
	}
	if limit <= 0 || limit > 60 {
		limit = 30
	}
	u := c.baseURL + "/api/search/get?type=100&s=" + url.QueryEscape(keyword) + fmt.Sprintf("&limit=%d", limit)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36")
	req.Header.Set("Referer", "https://music.163.com/")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("搜索接口返回 %d", resp.StatusCode)
	}
	var sr searchResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&sr); err != nil {
		return nil, fmt.Errorf("解析搜索结果失败: %w", err)
	}
	out := make([]Candidate, 0, len(sr.Result.Artists))
	for _, a := range sr.Result.Artists {
		out = append(out, Candidate{ID: a.ID, Name: a.Name, PicURL: a.PicURL, Alias: a.Alias})
	}
	return out, nil
}

// ExactPhotoURL 取与 name 完全一致的歌手头像地址；别名、包含关系均不算匹配
func (c *Client) ExactPhotoURL(ctx context.Context, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", ErrNotFound
	}
	list, err := c.Search(ctx, name, 30)
	if err != nil {
		return "", err
	}
	for _, a := range list {
		if strings.TrimSpace(a.Name) == name && strings.TrimSpace(a.PicURL) != "" {
			return strings.TrimSpace(a.PicURL), nil
		}
	}
	for _, a := range list {
		if strings.TrimSpace(a.Name) == name {
			return "", ErrNoPhoto
		}
	}
	return "", ErrNotFound
}

// allowedImageHost 防止通过自定义图片地址探测内网（SSRF）
func allowedImageHost(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "music.126.net" || strings.HasSuffix(host, ".music.126.net")
}

func detectImageExt(b []byte) string {
	switch {
	case len(b) >= 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff:
		return ".jpg"
	case len(b) >= 8 && bytes.Equal(b[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return ".png"
	case len(b) >= 6 && (string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a"):
		return ".gif"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return ".webp"
	default:
		return ""
	}
}

// Download 下载头像到 uploadDir，返回形如 <urlPrefix>/artist_xxx.jpg 的本地路径
func (c *Client) Download(ctx context.Context, picURL, uploadDir, urlPrefix, prefix string) (string, error) {
	picURL = strings.TrimSpace(picURL)
	if !allowedImageHost(picURL) {
		return "", ErrBadURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, picURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36")
	req.Header.Set("Referer", "https://music.163.com/")

	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("图片下载返回 %d", resp.StatusCode)
	}
	const maxBytes = 8 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxBytes {
		return "", errors.New("图片超过 8MB 上限")
	}
	ext := detectImageExt(data)
	if ext == "" {
		return "", ErrBadImage
	}
	if err := os.MkdirAll(uploadDir, 0o755); err != nil {
		return "", err
	}
	ext = strings.ToLower(ext)
	safePrefix := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, prefix)
	if safePrefix == "" {
		safePrefix = "id"
	}
	name := fmt.Sprintf("artist_%s_%d%s", safePrefix, time.Now().UnixNano(), ext)
	dst := filepath.Join(uploadDir, name)
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return strings.TrimRight(urlPrefix, "/") + "/" + name, nil
}
