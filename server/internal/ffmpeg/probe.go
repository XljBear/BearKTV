package ffmpeg

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"homektv/internal/model"
)

var VideoExts = map[string]bool{
	".mp4": true, ".mkv": true, ".avi": true, ".mov": true, ".flv": true,
	".wmv": true, ".m4v": true, ".ts": true, ".webm": true, ".mpg": true,
	".mpeg": true, ".3gp": true, ".vob": true, ".rmvb": true,
}
var AudioExts = map[string]bool{
	".mp3": true, ".wav": true, ".flac": true, ".aac": true, ".m4a": true,
	".ogg": true, ".opus": true, ".wma": true, ".ape": true,
}

type ProbeResult struct {
	Duration    float64
	FormatName  string
	VideoStream *Stream
	AudioStream []Stream
}

type Stream struct {
	Index       int    `json:"index"`
	CodecType   string `json:"codec_type"`
	CodecName   string `json:"codec_name"`
	Channels    int    `json:"channels"`
	SampleRate  string `json:"sample_rate"`
	Tags        struct {
		Title    string `json:"title"`
		Language string `json:"language"`
	} `json:"tags"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	PixFmt string `json:"pix_fmt"`
}

type probeJSON struct {
	Format struct {
		Duration string `json:"duration"`
		Format   string `json:"format_name"`
	} `json:"format"`
	Streams []Stream `json:"streams"`
}

func MediaType(ext string) string {
	ext = strings.ToLower(ext)
	if VideoExts[ext] {
		return "video"
	}
	if AudioExts[ext] {
		return "audio"
	}
	return ""
}

func IsMedia(ext string) bool { return MediaType(ext) != "" }

// HashFile 流式计算文件 MD5（大文件不占内存）
func HashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	buf := make([]byte, 1024*1024)
	if _, err := io.CopyBuffer(h, f, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func Probe(bin, path string) (ProbeResult, error) {
	var res ProbeResult
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-v", "quiet", "-print_format", "json",
		"-show_format", "-show_streams", path)
	out, err := cmd.Output()
	if err != nil {
		return res, fmt.Errorf("ffprobe %s: %w", filepath.Base(path), err)
	}
	var p probeJSON
	if err := json.Unmarshal(out, &p); err != nil {
		return res, err
	}
	res.Duration, _ = strconv.ParseFloat(p.Format.Duration, 64)
	res.FormatName = p.Format.Format
	for _, st := range p.Streams {
		switch st.CodecType {
		case "video":
			if res.VideoStream == nil {
				cp := st
				res.VideoStream = &cp
			}
		case "audio":
			res.AudioStream = append(res.AudioStream, st)
		}
	}
	return res, nil
}

// DefaultAudioTracks 由 ffprobe 音频流生成默认音轨定义，自动识别原唱/伴奏
func DefaultAudioTracks(streams []Stream) []model.AudioTrack {
	tracks := make([]model.AudioTrack, 0, len(streams))
	for i, st := range streams {
		sr, _ := strconv.Atoi(st.SampleRate)
		title := st.Tags.Title
		if title == "" {
			title = fmt.Sprintf("音轨 %d", i+1)
		}
		role := "none"
		if isAccompanimentName(title) {
			role = "accompaniment"
		} else if isOriginalName(title) {
			role = "original"
		} else if i == 0 {
			role = "original"
		} else if i == 1 {
			role = "accompaniment"
		}
		tracks = append(tracks, model.AudioTrack{
			Index:       i,
			StreamIndex: st.Index,
			Codec:       st.CodecName,
			Channels:    st.Channels,
			SampleRate:  sr,
			Title:       title,
			Role:        role,
		})
	}
	return tracks
}

func isAccompanimentName(s string) bool {
	s = strings.ToLower(s)
	for _, kw := range []string{"伴奏", "accompan", "karaoke", "minus", "backing", "instrumental", "inst.", "music only", "no vocal"} {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

func isOriginalName(s string) bool {
	s = strings.ToLower(s)
	for _, kw := range []string{"原唱", "original", "vocal", "full mix", "主唱"} {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

func RolesFromTracks(tracks []model.AudioTrack) (orig, accomp *int) {
	for i := range tracks {
		if tracks[i].Role == "original" && orig == nil {
			v := i
			orig = &v
		}
		if tracks[i].Role == "accompaniment" && accomp == nil {
			v := i
			accomp = &v
		}
	}
	if orig == nil && len(tracks) > 0 {
		v := 0
		orig = &v
	}
	if accomp == nil && len(tracks) > 1 {
		v := 1
		accomp = &v
	}
	return
}

func RolesFromSources(sources []model.AudioSource) (orig, accomp *int) {
	for i := range sources {
		if sources[i].Role == "original" && orig == nil {
			v := i
			orig = &v
		}
		if sources[i].Role == "accompaniment" && accomp == nil {
			v := i
			accomp = &v
		}
	}
	if orig == nil && len(sources) > 0 {
		v := 0
		orig = &v
	}
	if accomp == nil && len(sources) > 1 {
		v := 1
		accomp = &v
	}
	return
}
