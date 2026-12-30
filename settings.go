package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"danmakuplayer/internal/music"
)

type messages map[string]string

func (m messages) t(key string, args ...any) string {
	s := m[key]
	if s == "" {
		return key
	}
	if len(args) > 0 && strings.Contains(s, "%") {
		return fmt.Sprintf(s, args...)
	}
	return s
}

type settings struct {
	Locale, Prefix, Room string
	Appearance           string
	Seconds              int
	Offscreen            bool
	RequesterSkip        bool
	Quality              string            `json:"quality,omitempty"`
	SourceOrder          []string          `json:"sourceOrder,omitempty"`
	DisabledSources      []string          `json:"disabledSources,omitempty"`
	SourceQualities      map[string]string `json:"sourceQualities,omitempty"`
	Volume               float32
	Windows              [3]windowState
	List                 listStyle
	Playing              playingStyle
	Custom               [3]customPalette
	Scenes               [3]sceneOverride `json:"scenes,omitempty"`
}

type languages struct {
	names []string
	packs map[string]messages
}

//go:embed i18n/*.json
var translations embed.FS

func loadLanguages() (languages, error) {
	files, err := translations.ReadDir("i18n")
	if err != nil {
		return languages{}, err
	}
	langs := languages{packs: map[string]messages{}}
	for _, file := range files {
		name, ok := strings.CutSuffix(file.Name(), ".json")
		if !ok || file.IsDir() {
			continue
		}
		raw, err := translations.ReadFile("i18n/" + file.Name())
		if err != nil {
			return langs, err
		}
		var m messages
		if err = json.Unmarshal(raw, &m); err != nil {
			return langs, fmt.Errorf("%s: %w", file.Name(), err)
		}
		if m["languageName"] == "" {
			return langs, fmt.Errorf("%s: missing languageName", file.Name())
		}
		langs.names = append(langs.names, name)
		langs.packs[name] = m
	}
	base := langs.packs["zh-CN"]
	if base == nil {
		return langs, fmt.Errorf("missing i18n/zh-CN.json")
	}
	for _, m := range langs.packs {
		for key, v := range base {
			if m[key] == "" {
				m[key] = v
			}
		}
	}
	return langs, nil
}
func settingsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "DanmakuPlayer", "settings.json"), nil
}
func (l languages) load() settings {
	cfg := settings{Locale: "zh-CN", Seconds: 8, Volume: .65, List: defaultStyle()}
	if path, err := settingsPath(); err == nil {
		if data, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(data, &cfg)
		}
	}
	if cfg.Appearance != "dark" && cfg.Appearance != "light" {
		cfg.Appearance = "system"
	}
	cfg.normalizeSources()
	if l.packs[cfg.Locale] == nil {
		cfg.Locale = "zh-CN"
	}
	if strings.TrimSpace(cfg.Prefix) == "" {
		cfg.Prefix = l.packs[cfg.Locale].t("prefixDefault")
	}
	cfg.Seconds = max(3, min(60, cfg.Seconds))
	cfg.Volume = max(0, min(1, cfg.Volume))
	cfg.List.normalize()
	cfg.normalizeWindows()
	cfg.normalizeStyles()
	cfg.Scenes[playing].normalize(playing)
	cfg.Scenes[queue].normalize(queue)
	return cfg
}
func (s *settings) normalizeSources() {
	known := []string{music.SourceIDQQ, music.SourceIDNetease}
	isKnown := func(id string) bool {
		return id == music.SourceIDQQ || id == music.SourceIDNetease
	}
	order := make([]string, 0, len(known))
	seen := make(map[string]bool, len(known))
	for _, id := range s.SourceOrder {
		if isKnown(id) && !seen[id] {
			seen[id] = true
			order = append(order, id)
		}
	}
	for _, id := range known {
		if !seen[id] {
			order = append(order, id)
		}
	}
	s.SourceOrder = order

	disabled := make([]string, 0, len(s.DisabledSources))
	dseen := make(map[string]bool, len(known))
	for _, id := range s.DisabledSources {
		if isKnown(id) && !dseen[id] {
			dseen[id] = true
			disabled = append(disabled, id)
		}
	}
	if len(disabled) >= len(known) {
		disabled = nil
	}
	s.DisabledSources = disabled

	if s.SourceQualities == nil {
		s.SourceQualities = make(map[string]string, len(known))
	}
	// Migrate legacy global quality to QQ Music once; all sources default to lossless.
	if s.Quality != "" {
		if s.SourceQualities[music.SourceIDQQ] == "" {
			s.SourceQualities[music.SourceIDQQ] = s.Quality
		}
		s.Quality = ""
	}
	for _, id := range known {
		if s.SourceQualities[id] != music.QualityStandard {
			s.SourceQualities[id] = music.QualityLossless
		}
	}
	for id := range s.SourceQualities {
		if !isKnown(id) {
			delete(s.SourceQualities, id)
		}
	}
}

func (s settings) cloneSources() settings {
	s.SourceOrder = slices.Clone(s.SourceOrder)
	s.DisabledSources = slices.Clone(s.DisabledSources)
	s.SourceQualities = maps.Clone(s.SourceQualities)
	return s
}

func (s settings) sourceQuality(id string) string {
	if s.SourceQualities[id] == music.QualityStandard {
		return music.QualityStandard
	}
	return music.QualityLossless
}

func (s *settings) setSourceQuality(id, quality string) {
	s.normalizeSources()
	if quality != music.QualityStandard {
		quality = music.QualityLossless
	}
	s.SourceQualities[id] = quality
}

func (s *settings) moveSource(id string, delta int) {
	s.normalizeSources()
	idx := slices.Index(s.SourceOrder, id)
	if idx < 0 {
		return
	}
	dst := idx + delta
	if dst < 0 || dst >= len(s.SourceOrder) {
		return
	}
	s.SourceOrder[idx], s.SourceOrder[dst] = s.SourceOrder[dst], s.SourceOrder[idx]
}

func (s settings) sourceEnabled(id string) bool {
	for _, d := range s.DisabledSources {
		if d == id {
			return false
		}
	}
	return true
}

func (s *settings) setSourceEnabled(id string, enabled bool) {
	s.normalizeSources()
	if enabled {
		out := s.DisabledSources[:0]
		for _, d := range s.DisabledSources {
			if d != id {
				out = append(out, d)
			}
		}
		s.DisabledSources = out
		return
	}
	if !s.sourceEnabled(id) {
		return
	}
	// Keep at least one source enabled.
	enabledCount := 0
	for _, sid := range s.SourceOrder {
		if s.sourceEnabled(sid) {
			enabledCount++
		}
	}
	if enabledCount <= 1 {
		return
	}
	s.DisabledSources = append(s.DisabledSources, id)
}

func (s *settings) promoteSource(id string) {
	s.normalizeSources()
	order := []string{id}
	for _, sid := range s.SourceOrder {
		if sid != id {
			order = append(order, sid)
		}
	}
	s.SourceOrder = order
}

func (s settings) save() error {
	path, err := settingsPath()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(path+".tmp", data, 0600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}
