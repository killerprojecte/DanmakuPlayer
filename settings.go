package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
	Quality              string
	Volume               float32
	Windows              [3]windowState
	List                 listStyle
	Playing              playingStyle
	Custom               [3]customPalette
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
	if cfg.Quality != music.QualityStandard {
		cfg.Quality = music.QualityLossless
	}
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
	return cfg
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
