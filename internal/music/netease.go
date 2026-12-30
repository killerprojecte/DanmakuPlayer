package music

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/guohuiyuan/music-lib/lyrics"
	"github.com/guohuiyuan/music-lib/netease"
)

const (
	neteaseUA = "Mozilla/5.0 (Windows NT 10.0; WOW64) AppleWebKit/537.36 (KHTML, like Gecko) Safari/537.36 Chrome/91.0.4472.164 NeteaseMusicDesktop/3.0.18.203152"

	neteaseDefaultMusicBase     = "https://music.163.com"
	neteaseDefaultInterfaceBase = "https://interface.music.163.com"
	neteaseDefaultEAPIBase      = "https://interface3.music.163.com"
)

// NeteaseSource exposes the Netease Cloud Music provider interface.
type NeteaseSource interface {
	AccountSource
	QualitySetter
}

type neteaseSource struct {
	client        *http.Client
	musicBase     string
	interfaceBase string
	eapiBase      string
	pollInterval  time.Duration

	mu        sync.Mutex
	account   *neteaseAccount
	quality   string
	stopLogin context.CancelFunc
	storeDir  string
}

func NewNetease() NeteaseSource {
	return &neteaseSource{
		client: &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		musicBase:     neteaseDefaultMusicBase,
		interfaceBase: neteaseDefaultInterfaceBase,
		eapiBase:      neteaseDefaultEAPIBase,
		pollInterval:  2 * time.Second,
		quality:       QualityLossless,
	}
}

func (*neteaseSource) ID() string { return SourceIDNetease }

func (n *neteaseSource) SetQuality(quality string) {
	if quality != QualityStandard {
		quality = QualityLossless
	}
	n.mu.Lock()
	n.quality = quality
	n.mu.Unlock()
}

func (n *neteaseSource) currentQuality() string {
	n.mu.Lock()
	q := n.quality
	n.mu.Unlock()
	if q == QualityStandard {
		return QualityStandard
	}
	return QualityLossless
}

func (n *neteaseSource) postForm(ctx context.Context, endpoint string, form url.Values, includeCookie bool) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", neteaseUA)
	req.Header.Set("Referer", "https://music.163.com/")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if includeCookie {
		if acc := n.currentAccount(); acc != nil && acc.cookie != "" {
			req.Header.Set("Cookie", acc.cookie)
		}
	}
	resp, err := n.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("网易云音乐请求失败：HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, nil, err
	}
	return body, resp.Header, nil
}

func upgradeNeteaseHTTPS(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "http://") {
		u, err := url.Parse(raw)
		if err == nil {
			host := strings.ToLower(u.Hostname())
			if strings.HasSuffix(host, ".music.126.net") || strings.HasSuffix(host, ".music.163.com") || host == "music.163.com" {
				u.Scheme = "https"
				return u.String()
			}
		}
	}
	return raw
}

func (n *neteaseSource) Search(ctx context.Context, keyword string) ([]Song, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, nil
	}
	form := url.Values{}
	form.Set("s", keyword)
	form.Set("type", "1")
	form.Set("offset", "0")
	form.Set("limit", "20")
	form.Set("total", "true")

	// /api/linux/forward now returns HTTP 403; use /api/cloudsearch/pc directly.
	var body []byte
	var err error
	endpoints := []string{
		n.interfaceBase + "/api/cloudsearch/pc",
		n.musicBase + "/api/cloudsearch/pc",
	}
	for _, endpoint := range endpoints {
		body, _, err = n.postForm(ctx, endpoint, form, true)
		if err == nil {
			break
		}
	}
	if err != nil {
		return nil, err
	}

	var resp struct {
		Code   int `json:"code"`
		Result struct {
			Songs []struct {
				ID   int64    `json:"id"`
				Name string   `json:"name"`
				Alia []string `json:"alia"`
				Tns  []string `json:"tns"`
				Ar   []struct {
					Name string `json:"name"`
				} `json:"ar"`
				Al struct {
					Name   string `json:"name"`
					PicURL string `json:"picUrl"`
				} `json:"al"`
				Dt        int `json:"dt"`
				Privilege struct {
					Fee int `json:"fee"`
					Fl  int `json:"fl"`
					Pl  int `json:"pl"`
				} `json:"privilege"`
			} `json:"songs"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("网易云搜索响应解析失败：%w", err)
	}
	if resp.Code != 200 {
		return nil, fmt.Errorf("网易云搜索失败：code=%d", resp.Code)
	}

	guest := !n.LoggedIn()
	songs := make([]Song, 0, len(resp.Result.Songs))
	for _, item := range resp.Result.Songs {
		if item.ID <= 0 || strings.TrimSpace(item.Name) == "" {
			continue
		}
		artists := make([]string, 0, len(item.Ar))
		for _, ar := range item.Ar {
			if name := strings.TrimSpace(ar.Name); name != "" {
				artists = append(artists, name)
			}
		}
		extra := map[string]string{
			"song_id": strconv.FormatInt(item.ID, 10),
		}
		var subs []string
		for _, s := range item.Alia {
			if t := strings.TrimSpace(s); t != "" {
				subs = append(subs, t)
			}
		}
		for _, s := range item.Tns {
			if t := strings.TrimSpace(s); t != "" {
				subs = append(subs, t)
			}
		}
		if len(subs) > 0 {
			extra["subtitle"] = strings.Join(subs, "|")
		}
		// fee 0: free, fee 8: low quality free for guests; pl/fl > 0 indicates playable audio.
		if (item.Privilege.Fee == 0 || item.Privilege.Fee == 8) && (item.Privilege.Pl > 0 || item.Privilege.Fl > 0) {
			extra["playable"] = "1"
		}
		songs = append(songs, Song{
			Source:   SourceIDNetease,
			ID:       strconv.FormatInt(item.ID, 10),
			Title:    strings.TrimSpace(item.Name),
			Artist:   strings.Join(artists, "、"),
			Cover:    upgradeNeteaseHTTPS(item.Al.PicURL),
			Duration: item.Dt / 1000,
			Extra:    extra,
		})
	}
	rankSongs(keyword, songs, guest)
	return songs, nil
}

func (n *neteaseSource) streamLevels() []string {
	if n.currentQuality() == QualityStandard {
		return []string{"standard"}
	}
	return []string{"lossless", "exhigh", "higher", "standard"}
}

func isSupportedNeteaseFormat(rawType string) bool {
	ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(rawType), "."))
	return ext == "mp3" || ext == "flac"
}

func (n *neteaseSource) Stream(ctx context.Context, song Song) (string, error) {
	if song.Source != SourceIDNetease {
		return "", errors.New("source mismatch")
	}
	songID := strings.TrimSpace(song.ID)
	if songID == "" && song.Extra != nil {
		songID = strings.TrimSpace(song.Extra["song_id"])
	}
	idNum, err := strconv.ParseInt(songID, 10, 64)
	if err != nil || idNum <= 0 {
		return "", fmt.Errorf("无效的网易云歌曲 ID: %s", songID)
	}

	var lastErr error
	for _, level := range n.streamLevels() {
		u, err := n.fetchEAPIStreamURL(ctx, idNum, level)
		if err == nil && u != "" {
			return u, nil
		}
		lastErr = err
	}
	for _, level := range n.streamLevels() {
		u, err := n.fetchPlainAPIStreamURL(ctx, songID, level)
		if err == nil && u != "" {
			return u, nil
		}
		lastErr = err
	}
	u, err := n.fetchWeAPIStreamURL(ctx, songID)
	if err == nil && u != "" {
		return u, nil
	}
	if lastErr != nil {
		return "", lastErr
	}
	return "", err
}

func (n *neteaseSource) fetchPlainAPIStreamURL(ctx context.Context, songID, level string) (string, error) {
	encodeType := "flac"
	if level == "standard" {
		encodeType = "mp3"
	}
	form := url.Values{}
	form.Set("ids", "["+songID+"]")
	form.Set("level", level)
	form.Set("encodeType", encodeType)
	body, _, err := n.postForm(ctx, n.interfaceBase+"/api/song/enhance/player/url/v1", form, true)
	if err != nil {
		return "", err
	}
	var resp struct {
		Code int `json:"code"`
		Data []struct {
			URL           string `json:"url"`
			Code          int    `json:"code"`
			Type          string `json:"type"`
			EncodeType    string `json:"encodeType"`
			FreeTrialInfo any    `json:"freeTrialInfo"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("网易云播放地址解析失败：%w", err)
	}
	if len(resp.Data) == 0 {
		return "", errors.New("未返回播放地址")
	}
	item := resp.Data[0]
	if item.Code != 200 || strings.TrimSpace(item.URL) == "" || item.FreeTrialInfo != nil {
		return "", errors.New("歌曲不可完整播放（可能为 VIP 或版权受限）")
	}
	ext := item.Type
	if ext == "" {
		ext = item.EncodeType
	}
	if ext != "" && !isSupportedNeteaseFormat(ext) {
		return "", fmt.Errorf("不支持的音频格式: %s", ext)
	}
	return upgradeNeteaseHTTPS(item.URL), nil
}

func (n *neteaseSource) fetchEAPIStreamURL(ctx context.Context, songID int64, level string) (string, error) {
	const apiPath = "/eapi/song/enhance/player/url/v1"
	payload := map[string]any{
		"ids":        []int64{songID},
		"level":      level,
		"encodeType": "flac",
		"header":     `{"os":"pc","appver":"","osver":"","deviceId":"danmakuplayer","requestId":"1"}`,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	form := url.Values{}
	form.Set("params", netease.EncryptEApi(apiPath, string(raw)))
	body, _, err := n.postForm(ctx, n.eapiBase+apiPath, form, true)
	if err != nil {
		return "", err
	}
	var resp struct {
		Code int `json:"code"`
		Data []struct {
			URL           string `json:"url"`
			Code          int    `json:"code"`
			Type          string `json:"type"`
			EncodeType    string `json:"encodeType"`
			FreeTrialInfo any    `json:"freeTrialInfo"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("网易云播放地址解析失败：%w", err)
	}
	if len(resp.Data) == 0 {
		return "", errors.New("未返回播放地址")
	}
	item := resp.Data[0]
	if item.Code != 200 || strings.TrimSpace(item.URL) == "" || item.FreeTrialInfo != nil {
		return "", errors.New("歌曲不可完整播放（可能为 VIP 或版权受限）")
	}
	ext := item.Type
	if ext == "" {
		ext = item.EncodeType
	}
	if ext != "" && !isSupportedNeteaseFormat(ext) {
		return "", fmt.Errorf("不支持的音频格式: %s", ext)
	}
	return upgradeNeteaseHTTPS(item.URL), nil
}

func (n *neteaseSource) fetchWeAPIStreamURL(ctx context.Context, songID string) (string, error) {
	br := 320000
	if n.currentQuality() == QualityStandard {
		br = 128000
	}
	payload := map[string]any{
		"ids": []string{songID},
		"br":  br,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	params, encSecKey := netease.EncryptWeApi(string(raw))
	form := url.Values{}
	form.Set("params", params)
	form.Set("encSecKey", encSecKey)
	body, _, err := n.postForm(ctx, n.musicBase+"/weapi/song/enhance/player/url", form, true)
	if err != nil {
		return "", err
	}
	var resp struct {
		Data []struct {
			URL           string `json:"url"`
			Code          int    `json:"code"`
			Type          string `json:"type"`
			FreeTrialInfo any    `json:"freeTrialInfo"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("网易云播放地址解析失败：%w", err)
	}
	if len(resp.Data) == 0 {
		return "", errors.New("未返回播放地址")
	}
	item := resp.Data[0]
	if item.Code != 200 || strings.TrimSpace(item.URL) == "" || item.FreeTrialInfo != nil {
		return "", errors.New("歌曲不可完整播放（可能为 VIP 或版权受限）")
	}
	if item.Type != "" && !isSupportedNeteaseFormat(item.Type) {
		return "", fmt.Errorf("不支持的音频格式: %s", item.Type)
	}
	return upgradeNeteaseHTTPS(item.URL), nil
}

func (n *neteaseSource) Lyrics(ctx context.Context, song Song) (string, error) {
	if song.Source != SourceIDNetease {
		return "", errors.New("source mismatch")
	}
	songID := strings.TrimSpace(song.ID)
	if songID == "" && song.Extra != nil {
		songID = strings.TrimSpace(song.Extra["song_id"])
	}
	if songID == "" {
		return "", errors.New("empty netease song id")
	}
	payload := map[string]any{
		"csrf_token": "",
		"id":         songID,
		"lv":         -1,
		"tv":         -1,
		"rv":         -1,
		"yv":         -1,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	params, encSecKey := netease.EncryptWeApi(string(raw))
	form := url.Values{}
	form.Set("params", params)
	form.Set("encSecKey", encSecKey)
	body, _, err := n.postForm(ctx, n.musicBase+"/weapi/song/lyric", form, true)
	if err != nil {
		plainForm := url.Values{}
		plainForm.Set("id", songID)
		plainForm.Set("lv", "-1")
		plainForm.Set("tv", "-1")
		plainForm.Set("rv", "-1")
		plainForm.Set("yv", "-1")
		var fallbackErr error
		body, _, fallbackErr = n.postForm(ctx, n.interfaceBase+"/api/song/lyric", plainForm, true)
		if fallbackErr != nil {
			return "", err
		}
	}
	var resp struct {
		Code int `json:"code"`
		Lrc  struct {
			Lyric string `json:"lyric"`
		} `json:"lrc"`
		Yrc struct {
			Lyric string `json:"lyric"`
		} `json:"yrc"`
		TLyric struct {
			Lyric string `json:"lyric"`
		} `json:"tlyric"`
		RomaLrc struct {
			Lyric string `json:"lyric"`
		} `json:"romalrc"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("网易云歌词响应解析失败：%w", err)
	}
	if resp.Code != 200 {
		return "", fmt.Errorf("网易云歌词失败：code=%d", resp.Code)
	}
	tags := map[string]string{
		"ti": song.Title,
		"ar": song.Artist,
	}
	data := lyrics.MultiData{}
	if strings.TrimSpace(resp.Yrc.Lyric) != "" {
		data["orig"] = lyrics.ParseYRC(resp.Yrc.Lyric)
	} else if strings.TrimSpace(resp.Lrc.Lyric) != "" {
		lrcTags, lrcData := lyrics.ParseLRC(resp.Lrc.Lyric)
		for k, v := range lrcTags {
			if strings.TrimSpace(tags[k]) == "" {
				tags[k] = v
			}
		}
		data["orig"] = lrcData
	}
	if strings.TrimSpace(resp.TLyric.Lyric) != "" {
		_, data["ts"] = lyrics.ParseLRC(resp.TLyric.Lyric)
	}
	if strings.TrimSpace(resp.RomaLrc.Lyric) != "" {
		_, data["roma"] = lyrics.ParseLRC(resp.RomaLrc.Lyric)
	}
	if len(data["orig"]) == 0 {
		return "", errors.New("未找到歌词")
	}
	return lyrics.ConvertVerbatimLRC(tags, data, lyrics.DefaultDisplayOrder()), nil
}
