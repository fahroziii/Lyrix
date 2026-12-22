package main

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// AppVersion can be overridden at build time via -ldflags="-X main.AppVersion=1.0.1".
var AppVersion = "1.1.0"

const (
	githubReleasesLatestURL = "https://api.github.com/repos/fahroziii/Lyrix/releases/latest"
	githubReleasesPageURL   = "https://github.com/fahroziii/Lyrix/releases"
)

type UpdateInfo struct {
	CurrentVersion string `json:"current_version"`
	LatestVersion  string `json:"latest_version"`
	HasUpdate      bool   `json:"has_update"`
	DownloadURL    string `json:"download_url"`
	AssetName      string `json:"asset_name"`
	AssetSize      int64  `json:"asset_size"`
	ReleaseURL     string `json:"release_url"`
	Error          string `json:"error,omitempty"`
}

func parseSemver(v string) [3]int {
	s := strings.TrimSpace(v)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	var out [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		if n, err := strconv.Atoi(strings.TrimSpace(parts[i])); err == nil && n >= 0 {
			out[i] = n
		}
	}
	return out
}

func compareSemver(a, b string) int {
	pa := parseSemver(a)
	pb := parseSemver(b)
	for i := 0; i < 3; i++ {
		if pa[i] > pb[i] {
			return 1
		}
		if pa[i] < pb[i] {
			return -1
		}
	}
	return 0
}

func CheckForUpdate() UpdateInfo {
	info := UpdateInfo{
		CurrentVersion: AppVersion,
		ReleaseURL:     githubReleasesPageURL,
	}

	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequest("GET", githubReleasesLatestURL, nil)
	if err != nil {
		info.Error = err.Error()
		return info
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Lyrix/"+AppVersion)

	resp, err := client.Do(req)
	if err != nil {
		info.Error = err.Error()
		return info
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		info.Error = fmt.Sprintf("GitHub HTTP %d", resp.StatusCode)
		return info
	}

	var rel struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
		Assets  []struct {
			Name               string `json:"name"`
			Size               int64  `json:"size"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		info.Error = err.Error()
		return info
	}

	info.LatestVersion = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v"), "V")
	if rel.HTMLURL != "" {
		info.ReleaseURL = rel.HTMLURL
	}

	var bestIdx = -1
	var bestScore = 0
	for i, a := range rel.Assets {
		lower := strings.ToLower(a.Name)
		score := 0
		switch {
		case strings.HasSuffix(lower, ".zip") && strings.Contains(lower, "windows") && strings.Contains(lower, "amd64"):
			score = 3
		case strings.HasSuffix(lower, ".zip") && strings.Contains(lower, "lyrix"):
			score = 2
		case strings.HasSuffix(lower, ".exe") && strings.Contains(lower, "lyrix"):
			score = 1
		}
		if score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}

	if bestIdx >= 0 {
		a := rel.Assets[bestIdx]
		info.DownloadURL = a.BrowserDownloadURL
		info.AssetName = a.Name
		info.AssetSize = a.Size
	}

	info.HasUpdate = info.LatestVersion != "" && compareSemver(info.LatestVersion, AppVersion) > 0 && info.DownloadURL != ""
	return info
}

func CleanupOldUpdateBinary() {
	exePath, err := os.Executable()
	if err != nil {
		return
	}
	_ = os.Remove(exePath + ".old")
	_ = os.Remove(exePath + ".new")
}

func isAllowedUpdateURL(rawURL string) bool {
	return strings.HasPrefix(rawURL, "https://github.com/fahroziii/Lyrix/") ||
		strings.HasPrefix(rawURL, "https://objects.githubusercontent.com/")
}

func extractExeFromZip(zipPath, destPath string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()

	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if strings.EqualFold(filepath.Base(f.Name), "Lyrix.exe") {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			defer rc.Close()

			out, err := os.OpenFile(destPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0755)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(out, rc)
			closeErr := out.Close()
			if copyErr != nil {
				return copyErr
			}
			return closeErr
		}
	}
	return errors.New("Lyrix.exe tidak ditemukan di dalam arsip update")
}

func verifyWindowsExe(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Size() < 1024*1024 {
		return errors.New("ukuran file update tidak valid")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var magic [2]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return err
	}
	if magic[0] != 'M' || magic[1] != 'Z' {
		return errors.New("file update bukan executable Windows valid")
	}
	return nil
}

func copyFileSimple(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0755)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func ApplyUpdate(downloadURL, assetName string) error {
	if !isAllowedUpdateURL(downloadURL) {
		return errors.New("URL update tidak diizinkan")
	}
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	exeDir := filepath.Dir(exePath)

	client := &http.Client{Timeout: 90 * time.Second}
	req, err := http.NewRequest("GET", downloadURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Lyrix/"+AppVersion)

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("gagal mengunduh update (HTTP %d)", resp.StatusCode)
	}

	tmpFile, err := os.CreateTemp("", "lyrix-update-*")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if _, err := io.Copy(tmpFile, resp.Body); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}

	newPath := exePath + ".new"
	_ = os.Remove(newPath)
	isZip := strings.HasSuffix(strings.ToLower(assetName), ".zip") || strings.HasSuffix(strings.ToLower(downloadURL), ".zip")
	if isZip {
		err = extractExeFromZip(tmpPath, newPath)
	} else {
		err = copyFileSimple(tmpPath, newPath)
	}
	if err != nil {
		_ = os.Remove(newPath)
		return err
	}

	if err := verifyWindowsExe(newPath); err != nil {
		_ = os.Remove(newPath)
		return err
	}

	oldPath := exePath + ".old"
	_ = os.Remove(oldPath)
	if err := os.Rename(exePath, oldPath); err != nil {
		_ = os.Remove(newPath)
		return fmt.Errorf("gagal mengganti Lyrix.exe: %w", err)
	}
	if err := os.Rename(newPath, exePath); err != nil {
		_ = os.Rename(oldPath, exePath)
		_ = os.Remove(newPath)
		return fmt.Errorf("gagal memindahkan file update baru: %w", err)
	}

	verb, _ := syscall.UTF16PtrFromString("open")
	target, _ := syscall.UTF16PtrFromString(exePath)
	dirPtr, _ := syscall.UTF16PtrFromString(exeDir)
	ret, _, _ := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(target)), 0, uintptr(unsafe.Pointer(dirPtr)), 1)
	if ret <= 32 {
		return fmt.Errorf("update terpasang, silakan buka ulang Lyrix.exe secara manual (kode %d)", ret)
	}
	return nil
}
