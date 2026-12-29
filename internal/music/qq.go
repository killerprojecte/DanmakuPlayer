package music

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/guohuiyuan/music-lib/lyrics"
	"github.com/guohuiyuan/music-lib/model"
	"github.com/guohuiyuan/music-lib/qq"
	mp3 "github.com/hajimehoshi/go-mp3"
	"github.com/mewkiz/flac"
)

const (
	QualityLossless = "lossless"
	QualityStandard = "standard"
)

// music-lib v1.1.2 的搜索端点已失效，网络方法不接收 context，
// 且默认添加随机 IP 头。扫码使用其独立实例，曲库请求复用音质表、协议常量和 QRC 解密。
type qqSource struct {
	client *http.Client

	mu         sync.Mutex
	account    *qqAccount
	quality    string
	stopLogin  context.CancelFunc
	storeDir   string
	refreshing *refreshCall
	reschedule chan struct{}
}

func (q *qqSource) SetQuality(quality string) {
	if quality != QualityStandard {
		quality = QualityLossless
	}
	q.mu.Lock()
	q.quality = quality
	q.mu.Unlock()
}

func (q *qqSource) currentQuality() string {
	q.mu.Lock()
	quality := q.quality
	q.mu.Unlock()
	if quality == QualityStandard {
		return QualityStandard
	}
	return QualityLossless
}

func NewQQ() QQSource {
	return &qqSource{client: &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (*qqSource) ID() string { return "qq" }

func (q *qqSource) request(ctx context.Context, account *qqAccount, endpoint, referer string, body []byte, dst any) error {
	method := http.MethodGet
	if body != nil {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", qq.UserAgent)
	req.Header.Set("Referer", referer)
	if account != nil {
		current := q.currentAccount()
		if !account.sameLogin(current) {
			return context.Canceled
		}
		req.Header.Set("Cookie", current.cookie)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := q.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("QQ 音乐请求失败：HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(dst)
}

func (q *qqSource) rpc(ctx context.Context, account *qqAccount, module, method string, param map[string]any, dst any) error {
	comm := map[string]any{"ct": 24, "cv": 0}
	if account != nil {
		comm["uin"] = account.uin
		if module == "music.login.LoginServer" {
			comm["tmeLoginType"] = 2
		}
	}
	body, err := json.Marshal(map[string]any{
		"comm": comm,
		"req":  map[string]any{"module": module, "method": method, "param": param},
	})
	if err != nil {
		return err
	}
	var result struct {
		Code int
		Req  struct {
			Code int
			Data json.RawMessage
		}
	}
	if err := q.request(ctx, account, qq.TopListAPI, qq.DownloadReferer, body, &result); err != nil {
		return err
	}
	if result.Code != 0 || result.Req.Code != 0 {
		if module == "music.login.LoginServer" {
			for _, code := range []int{result.Code, result.Req.Code} {
				switch code {
				case 1000, 104400, 104401:
					return ErrReLogin
				}
			}
		}
		return fmt.Errorf("QQ 音乐 %s 失败：%d/%d", method, result.Code, result.Req.Code)
	}
	return json.Unmarshal(result.Req.Data, dst)
}

type qqTrack struct {
	ID                         int64
	Mid, Name, Title, Subtitle string
	Interval                   int
	Singer                     []struct{ Name string }
	Album                      struct{ Mid string }
	Pay                        struct {
		Play *int `json:"pay_play"`
	}
	File struct {
		Standard int   `json:"size_128mp3"`
		High     int   `json:"size_320mp3"`
		Lossless int64 `json:"size_flac"`
	}
}

type qqAudioFormat struct {
	prefix string
	ext    string
}

var qqSupportedFormats = map[string]qqAudioFormat{
	"F000": {prefix: "F000", ext: "flac"},
	"M800": {prefix: "M800", ext: "mp3"},
	"M500": {prefix: "M500", ext: "mp3"},
}

func (t qqTrack) mp3Prefix() string {
	for _, option := range qq.ListQualityOptions() {
		if option.VIP || option.Format != "mp3" {
			continue
		}
		switch option.Value {
		case model.AudioQualityStandard:
			if t.File.Standard > 0 {
				return "M500"
			}
		case model.AudioQualityHigh:
			if t.File.Standard == 0 && t.File.High > 0 {
				return "M800"
			}
		}
	}
	return ""
}

func (t qqTrack) formats() string {
	var list []string
	for _, option := range qq.ListQualityOptions() {
		switch option.Value {
		case model.AudioQualityLossless:
			if t.File.Lossless > 0 && option.Format == "flac" {
				list = append(list, "F000")
			}
		case model.AudioQualityHigh:
			if t.File.High > 0 && option.Format == "mp3" {
				list = append(list, "M800")
			}
		case model.AudioQualityStandard:
			if t.File.Standard > 0 && option.Format == "mp3" {
				list = append(list, "M500")
			}
		}
	}
	return strings.Join(list, ",")
}

// 补搜只扩大召回；歌手、版本和副标题始终按原始点歌词核对。
func searchTerms(keyword string) []string {
	terms := []string{keyword}
	add := func(s string) {
		term := strings.Join(strings.FieldsFunc(strings.Map(halfWidth, s), separator), " ")
		if term != "" && !slices.Contains(terms, term) {
			terms = append(terms, term)
		}
	}
	add(keyword)
	base, _ := splitVersion(keyword)
	add(base)
	add(annotation.ReplaceAllString(base, " "))
	return terms
}

func (q *qqSource) Search(ctx context.Context, keyword string) ([]Song, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, nil
	}
	account := q.currentAccount()
	var songs []Song
	seen := make(map[string]bool)
	terms := searchTerms(keyword)
	base, version := splitVersion(keyword)
	for i := 0; i < len(terms); i++ {
		mids, err := q.suggestions(ctx, account, terms[i])
		if err != nil {
			return nil, err
		}
		var fresh []string
		for _, mid := range mids {
			if !seen[mid] {
				seen[mid] = true
				fresh = append(fresh, mid)
			}
		}
		if len(fresh) != 0 {
			tracks, err := q.searchTracks(ctx, account, fresh)
			if err != nil {
				return nil, err
			}
			songs = append(songs, tracks...)
			if slices.ContainsFunc(tracks, func(s Song) bool { return relevance(keyword, s) >= exactDetail }) {
				break
			}
		}
		// 只给版本时，歌名联想可能全是其他版本。用 QQ 首位同名歌手
		// 再查一次，例如“稻香（Live）”可在“稻香 周杰伦”下找到。
		if version != "" && matchKey(base) == matchKey(terms[i]) {
			for _, s := range songs {
				if matchKey(s.Title) == matchKey(base) && matchKey(s.Artist) != "" {
					terms = append(terms, terms[i]+" "+s.Artist)
					version = "" // 最多加搜一次
					break
				}
			}
		}
	}
	if !account.sameLogin(q.currentAccount()) {
		return nil, context.Canceled
	}
	rankSongs(keyword, songs, account == nil)
	return songs, nil
}

func (q *qqSource) suggestions(ctx context.Context, account *qqAccount, keyword string) ([]string, error) {
	var suggestions struct {
		Code int
		Data struct {
			Song struct{ ItemList []struct{ Mid string } }
		}
	}
	endpoint := "https://c.y.qq.com/splcloud/fcgi-bin/smartbox_new.fcg?format=json&key=" + url.QueryEscape(keyword)
	if err := q.request(ctx, account, endpoint, qq.SearchReferer, nil, &suggestions); err != nil {
		return nil, err
	}
	if suggestions.Code != 0 {
		return nil, fmt.Errorf("QQ 音乐搜索失败：%d", suggestions.Code)
	}
	var mids []string
	for _, item := range suggestions.Data.Song.ItemList {
		if item.Mid != "" {
			mids = append(mids, item.Mid)
		}
	}
	return mids, nil
}

func (q *qqSource) searchTracks(ctx context.Context, account *qqAccount, mids []string) ([]Song, error) {
	var data struct{ Tracks []qqTrack }
	err := q.rpc(ctx, account, "music.trackInfo.UniformRuleCtrl", "CgiGetTrackInfo", map[string]any{
		"mids": mids, "types": make([]int, len(mids)),
	}, &data)
	if err != nil {
		return nil, err
	}
	// 详情返回顺序不代表搜索排名。按 QQ 联想列表的 MID 顺序还原。
	byMID := make(map[string]qqTrack, len(data.Tracks))
	for _, track := range data.Tracks {
		byMID[track.Mid] = track
	}
	var songs []Song
	for _, mid := range mids {
		track := byMID[mid]
		if track.Name == "" {
			continue
		}
		var artists []string
		for _, singer := range track.Singer {
			artists = append(artists, singer.Name)
		}
		// 文件存在不代表有播放权限。保留格式信息，取地址时再核对当前账号。
		format, formatsKey := "mp3", "formats"
		if track.Pay.Play == nil || *track.Pay.Play != 0 {
			format, formatsKey = "accountMP3", "accountFormats"
		}
		extra := map[string]string{format: track.mp3Prefix()}
		if list := track.formats(); list != "" {
			extra[formatsKey] = list
		}
		if track.ID > 0 {
			extra["songID"] = strconv.FormatInt(track.ID, 10)
		}
		s := Song{
			Source: q.ID(), ID: track.Mid, Title: track.Name,
			Artist: strings.Join(artists, "、"), Duration: track.Interval,
			Extra: extra,
		}
		if track.Title != "" && track.Title != track.Name {
			s.Extra["displayTitle"] = track.Title
		}
		if track.Subtitle != "" {
			s.Extra["subtitle"] = track.Subtitle
		}
		if track.Album.Mid != "" {
			s.Cover = "https://y.gtimg.cn/music/photo_new/T002R300x300M000" + track.Album.Mid + ".jpg"
		}
		songs = append(songs, s)
	}
	return songs, nil
}

func streamCandidates(song Song, loggedIn bool, quality string) []qqAudioFormat {
	available := make(map[string]bool)
	addList := func(raw string) {
		for _, p := range strings.Split(raw, ",") {
			if _, ok := qqSupportedFormats[p]; ok {
				available[p] = true
			}
		}
	}
	addList(song.Extra["formats"])
	if p := song.Extra["mp3"]; p != "" {
		if _, ok := qqSupportedFormats[p]; ok {
			available[p] = true
		}
	}
	if loggedIn && len(available) == 0 {
		addList(song.Extra["accountFormats"])
		if p := song.Extra["accountMP3"]; p != "" {
			if _, ok := qqSupportedFormats[p]; ok {
				available[p] = true
			}
		}
	}
	order := []string{"F000", "M800", "M500"}
	if quality == QualityStandard {
		order = []string{"M500", "M800", "F000"}
	}
	var out []qqAudioFormat
	for _, p := range order {
		if available[p] {
			out = append(out, qqSupportedFormats[p])
		}
	}
	return out
}

func (q *qqSource) Stream(ctx context.Context, song Song) (string, error) {
	account := q.currentAccount()
	uin, loginFlag := "0", 0
	if account != nil {
		uin, loginFlag = account.uin, 1
	}
	candidates := streamCandidates(song, account != nil, q.currentQuality())
	if song.Source != q.ID() || song.ID == "" || len(candidates) == 0 {
		return "", errors.New("QQ 音乐没有可播放的音频")
	}
	mids := make([]string, len(candidates))
	types := make([]int, len(candidates))
	filenames := make([]string, len(candidates))
	for i, c := range candidates {
		mids[i] = song.ID
		filenames[i] = c.prefix + song.ID + song.ID + "." + c.ext
	}
	var data struct {
		MidURLInfo []struct {
			Result int
			Purl   string
		}
	}
	err := q.rpc(ctx, account, "music.vkey.GetVkey", "UrlGetVkey", map[string]any{
		"guid":      fmt.Sprint(1_000_000_000 + rand.Int64N(9_000_000_000)),
		"songmid":   mids,
		"songtype":  types,
		"filename":  filenames,
		"uin":       uin, "loginflag": loginFlag, "platform": "20",
	}, &data)
	if err != nil {
		return "", err
	}
	var lastErr error
	for _, c := range candidates {
		suffix := "." + c.ext
		for _, item := range data.MidURLInfo {
			file, _, _ := strings.Cut(item.Purl, "?")
			if item.Result != 0 || !strings.HasPrefix(file, c.prefix) || !strings.HasSuffix(file, suffix) || strings.Contains(file, "/") {
				continue
			}
			if !account.sameLogin(q.currentAccount()) {
				return "", context.Canceled
			}
			stream := "https://ws.stream.qqmusic.qq.com/" + item.Purl
			if err := q.checkAudio(ctx, stream, c.ext); err != nil {
				if ctx.Err() != nil {
					return "", ctx.Err()
				}
				lastErr = err
				continue
			}
			if !account.sameLogin(q.currentAccount()) {
				return "", context.Canceled
			}
			return stream, nil
		}
	}
	if lastErr != nil {
		return "", lastErr
	}
	return "", errors.New("QQ 音乐未返回可播放的音频地址")
}

// 只解码头部，避免将 CDN 拒绝页或无效文件加入播放队列。
func (q *qqSource) checkAudio(ctx context.Context, stream, ext string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, stream, nil)
	if err != nil {
		return errors.New("QQ 音乐播放地址无效")
	}
	req.Header.Set("Range", "bytes=0-65535")
	resp, err := q.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("QQ 音乐音频连接失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("QQ 音乐音频请求失败：HTTP %d", resp.StatusCode)
	}
	limited := io.LimitReader(resp.Body, 64<<10)
	if ext == "flac" {
		s, err := flac.New(limited)
		if err != nil {
			return err
		}
		_ = s.Close()
		return nil
	}
	_, err = mp3.NewDecoder(limited)
	return err
}

func (q *qqSource) qrcLyrics(ctx context.Context, songID int64) (string, bool, error) {
	body, err := json.Marshal(map[string]any{
		"comm": map[string]any{
			"ct":          11,
			"cv":          "1003006",
			"v":           "1003006",
			"tmeAppID":    "qqmusiclight",
			"platform":    "yqq.json",
			"needNewCode": 0,
		},
		"req": map[string]any{
			"module": "music.musichallSong.PlayLyricInfo",
			"method": "GetPlayLyricInfo",
			"param": map[string]any{
				"crypt":  1,
				"ct":     19,
				"cv":     2111,
				"qrc":    1,
				"songID": songID,
			},
		},
	})
	if err != nil {
		return "", false, err
	}
	var result struct {
		Code int
		Req  struct {
			Code int
			Data struct {
				QRC   int    `json:"qrc"`
				Lyric string `json:"lyric"`
			}
		}
	}
	if err := q.request(ctx, nil, qq.TopListAPI, qq.LyricReferer, body, &result); err != nil {
		return "", false, err
	}
	if result.Code != 0 || result.Req.Code != 0 || result.Req.Data.QRC != 1 || result.Req.Data.Lyric == "" {
		return "", false, nil
	}
	decrypted, err := lyrics.DecryptQRCHex(result.Req.Data.Lyric)
	if err != nil {
		return "", false, err
	}
	enhanced, ok := qrcToEnhancedLRC(decrypted)
	return enhanced, ok, nil
}

func (q *qqSource) Lyrics(ctx context.Context, song Song) (string, error) {
	if song.Source != q.ID() || song.ID == "" {
		return "", errors.New("QQ 音乐歌曲 ID 无效")
	}
	if songID, err := strconv.ParseInt(song.Extra["songID"], 10, 64); err == nil && songID > 0 {
		lrc, ok, err := q.qrcLyrics(ctx, songID)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err == nil && ok {
			return lrc, nil
		}
	}
	var result struct {
		Code, Retcode int
		Lyric         string
	}
	endpoint := "https://c.y.qq.com/lyric/fcgi-bin/fcg_query_lyric_new.fcg?format=json&nobase64=1&songmid=" + url.QueryEscape(song.ID)
	if err := q.request(ctx, nil, endpoint, qq.LyricReferer, nil, &result); err != nil {
		return "", err
	}
	if result.Code != 0 || result.Retcode != 0 || result.Lyric == "" {
		return "", errors.New("QQ 音乐暂无歌词")
	}
	return html.UnescapeString(result.Lyric), nil
}
