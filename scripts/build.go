//go:build ignore

// Automated Windows release build script.
// Usage:
//   go run scripts/build.go
//   go run scripts/build.go -version 0.2.0
//   go run scripts/build.go -no-zip
package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	rcPath      = "assets/app.rc"
	icoPath     = "assets/app.ico"
	sysoPath    = "rsrc_windows_amd64.syso"
	exePath     = "DanmakuPlayer.exe"
	zipPath     = "DanmakuPlayer-Windows-x64.zip"
	defaultVer  = "0.1.0"
	defaultDesc = "DanmakuPlayer 弹幕点歌播放器"
)

func main() {
	verFlag := flag.String("version", "", "explicit version (default: latest git tag, else assets/app.rc)")
	noZip := flag.Bool("no-zip", false, "skip packaging zip")
	versionedZip := flag.Bool("versioned-zip", false, "include version and commit in zip filename")
	flag.Parse()

	version := resolveVersion(*verFlag)
	commit := resolveCommit()
	fmt.Printf("Building DanmakuPlayer v%s (%s)\n", version, commit)

	if err := syncResources(version); err != nil {
		fatal(err)
	}

	ldflags := fmt.Sprintf("-H=windowsgui -s -w -X main.appVersion=%s -X main.appCommit=%s", version, commit)
	if err := run("go", "build", "-ldflags="+ldflags, "-o", exePath, "."); err != nil {
		fatal(err)
	}

	info, err := os.Stat(exePath)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("Built %s (%d bytes)\n", exePath, info.Size())

	if !*noZip {
		outZip := zipPath
		if *versionedZip {
			outZip = fmt.Sprintf("DanmakuPlayer-v%s-%s-Windows-x64.zip", version, commit)
		}
		sum, err := createZip(outZip, exePath)
		if err != nil {
			fatal(err)
		}
		zinfo, err := os.Stat(outZip)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("Packaged %s (%d bytes, sha256=%s)\n", outZip, zinfo.Size(), sum)
	}
}

func resolveVersion(explicit string) string {
	v := strings.TrimPrefix(strings.TrimSpace(explicit), "v")
	if v != "" {
		return v
	}
	if tag, err := output("git", "describe", "--tags", "--abbrev=0"); err == nil {
		if clean := strings.TrimPrefix(strings.TrimSpace(tag), "v"); clean != "" {
			return clean
		}
	}
	if raw, err := os.ReadFile(rcPath); err == nil {
		re := regexp.MustCompile(`VALUE\s+"ProductVersion",\s*"([^"]+)"`)
		if m := re.FindSubmatch(raw); len(m) == 2 {
			if clean := strings.TrimPrefix(strings.TrimSpace(string(m[1])), "v"); clean != "" {
				return clean
			}
		}
	}
	return defaultVer
}

func resolveCommit() string {
	hash, err := output("git", "rev-parse", "--short", "HEAD")
	if err != nil || strings.TrimSpace(hash) == "" {
		return "unknown"
	}
	hash = strings.TrimSpace(hash)
	if status, err := output("git", "status", "--porcelain"); err == nil {
		for _, line := range strings.Split(status, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			// Ignore local agent workspace metadata so clean commits build without -dirty.
			if len(line) >= 3 {
				path := strings.TrimSpace(line[2:])
				if path == ".narrafork" || strings.HasPrefix(path, ".narrafork/") {
					continue
				}
			}
			hash += "-dirty"
			break
		}
	}
	return hash
}

func versionTuple(v string) string {
	re := regexp.MustCompile(`\d+`)
	nums := re.FindAllString(v, 4)
	parts := [4]int{}
	for i := 0; i < len(nums) && i < 4; i++ {
		n, _ := strconv.Atoi(nums[i])
		if n < 0 {
			n = 0
		}
		if n > 65535 {
			n = 65535
		}
		parts[i] = n
	}
	return fmt.Sprintf("%d,%d,%d,%d", parts[0], parts[1], parts[2], parts[3])
}

func renderRC(version string) string {
	tuple := versionTuple(version)
	return fmt.Sprintf(`1 ICON "app.ico"

1 VERSIONINFO
FILEVERSION %s
PRODUCTVERSION %s
FILEFLAGSMASK 0x3fL
FILEFLAGS 0x0L
FILEOS 0x40004L
FILETYPE 0x1L
FILESUBTYPE 0x0L
BEGIN
    BLOCK "StringFileInfo"
    BEGIN
        BLOCK "080404b0"
        BEGIN
            VALUE "FileDescription", "%s"
            VALUE "FileVersion", "%s"
            VALUE "InternalName", "DanmakuPlayer"
            VALUE "OriginalFilename", "DanmakuPlayer.exe"
            VALUE "ProductName", "DanmakuPlayer"
            VALUE "ProductVersion", "%s"
        END
    END
    BLOCK "VarFileInfo"
    BEGIN
        VALUE "Translation", 0x0804, 1200
    END
END
`, tuple, tuple, defaultDesc, version, version)
}

func syncResources(version string) error {
	want := []byte(renderRC(version))
	cur, err := os.ReadFile(rcPath)
	rcChanged := err != nil || !bytes.Equal(cur, want)
	if rcChanged {
		if err := os.WriteFile(rcPath, want, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", rcPath, err)
		}
	}
	if !rcChanged && !needsRebuild(sysoPath, rcPath, icoPath) {
		return nil
	}
	windres, err := exec.LookPath("windres")
	if err != nil {
		return fmt.Errorf("windres not found in PATH; install MinGW binutils to compile %s", sysoPath)
	}
	return run(windres, "-c", "65001", "-i", rcPath, "-o", sysoPath, "-O", "coff", "-F", "pe-x86-64")
}

func needsRebuild(target string, sources ...string) bool {
	ti, err := os.Stat(target)
	if err != nil {
		return true
	}
	for _, src := range sources {
		si, err := os.Stat(src)
		if err != nil || si.ModTime().After(ti.ModTime()) {
			return true
		}
	}
	return false
}

func createZip(dst, src string) (string, error) {
	f, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	hasher := sha256.New()
	mw := io.MultiWriter(f, hasher)
	zw := zip.NewWriter(mw)
	in, err := os.Open(src)
	if err != nil {
		_ = zw.Close()
		_ = f.Close()
		return "", err
	}
	info, err := in.Stat()
	if err != nil {
		_ = in.Close()
		_ = zw.Close()
		_ = f.Close()
		return "", err
	}
	hdr, err := zip.FileInfoHeader(info)
	if err != nil {
		_ = in.Close()
		_ = zw.Close()
		_ = f.Close()
		return "", err
	}
	hdr.Name = filepath.Base(src)
	hdr.Method = zip.Deflate
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		_ = in.Close()
		_ = zw.Close()
		_ = f.Close()
		return "", err
	}
	if _, err := io.Copy(w, in); err != nil {
		_ = in.Close()
		_ = zw.Close()
		_ = f.Close()
		return "", err
	}
	if err := in.Close(); err != nil {
		_ = zw.Close()
		_ = f.Close()
		return "", err
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func output(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	out, err := cmd.Output()
	return string(out), err
}

func run(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "build failed: %v\n", err)
	os.Exit(1)
}
