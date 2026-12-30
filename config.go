package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"github.com/go-ole/go-ole"
)

const (
	DefaultOffset  = -0.5
	SpotifyLatency = 2.5
)

type Settings struct {
	FontFamily         string `json:"font_family"`
	FontSize           int    `json:"font_size"`
	ColorActive        string `json:"color_active"`
	ColorPassive       string `json:"color_passive"`
	ColorStroke        string `json:"color_stroke"`
	StrokeEnabled      bool   `json:"stroke_enabled"`
	SolidBg            bool   `json:"solid_bg"` // ponytail: zero value false keeps existing settings.json transparent by default
	LineGap            int    `json:"line_gap"` // ponytail: no *int needed; DefaultSettings pre-seeds 2 before Unmarshal
	RomanMode          string `json:"roman_mode"`
	AudioListenMode    string `json:"audio_listen_mode"`
	Language           string `json:"language"`
	BetterLyricsApiKey string `json:"betterlyrics_api_key"`
	PosX               int    `json:"pos_x"`
	PosY               int    `json:"pos_y"`
	Width              int    `json:"width"`
	Height             int    `json:"height"`
}

func DefaultSettings() Settings {
	return Settings{
		FontFamily:   "Segoe UI",
		FontSize:     12,
		ColorActive:  "#e2832b",
		ColorPassive: "#ffffff",
		ColorStroke:     "#000000",
		StrokeEnabled:   false,
		LineGap:         2,
		RomanMode:       "below",
		AudioListenMode: "auto",
		Language:        "id",
		PosX:            -1,
		PosY:         -1,
		Width:        600,
		Height:       300,
	}
}

func ResolveDataDir() string {
	exe, err := os.Executable()
	if err == nil {
		exeDir := filepath.Dir(exe)
		cand1 := filepath.Join(exeDir, "Lyrix")
		if info, err := os.Stat(cand1); err == nil && info.IsDir() {
			return cand1
		}
		cand2 := filepath.Join(exeDir, "..", "Lyrix")
		if info, err := os.Stat(cand2); err == nil && info.IsDir() {
			abs, _ := filepath.Abs(cand2)
			return abs
		}
		if wd, err := os.Getwd(); err == nil {
			cand3 := filepath.Join(wd, "Lyrix")
			if info, err := os.Stat(cand3); err == nil && info.IsDir() {
				return cand3
			}
			cand4 := filepath.Join(wd, "..", "Lyrix")
			if info, err := os.Stat(cand4); err == nil && info.IsDir() {
				abs, _ := filepath.Abs(cand4)
				return abs
			}
		}
		_ = os.MkdirAll(filepath.Join(cand1, "cache"), 0755)
		return cand1
	}
	dir := filepath.Join(".", "Lyrix")
	_ = os.MkdirAll(filepath.Join(dir, "cache"), 0755)
	return dir
}

func LoadSettings(dataDir string) Settings {
	s := DefaultSettings()
	fp := filepath.Join(dataDir, "settings.json")
	raw, err := os.ReadFile(fp)
	if err != nil {
		return s
	}
	_ = json.Unmarshal(raw, &s)
	if s.FontFamily == "" {
		s.FontFamily = "Segoe UI"
	}
	if s.FontSize < 8 {
		s.FontSize = 12
	}
	if s.LineGap < 0 {
		s.LineGap = 0
	} else if s.LineGap > 32 {
		s.LineGap = 32
	}
	if s.ColorActive == "" {
		s.ColorActive = "#e2832b"
	}
	if s.ColorPassive == "" {
		s.ColorPassive = "#ffffff"
	}
	if s.ColorStroke == "" {
		s.ColorStroke = "#000000"
	}
	if s.RomanMode == "" {
		s.RomanMode = "below"
	}
	if s.AudioListenMode == "" {
		s.AudioListenMode = "auto"
	}
	if s.Language != "id" && s.Language != "en" {
		s.Language = "id"
	}
	if s.Width < 200 {
		s.Width = 600
	}
	if s.Height < 80 {
		s.Height = 300
	}
	return s
}

func SaveSettings(dataDir string, s Settings) {
	_ = os.MkdirAll(dataDir, 0755)
	fp := filepath.Join(dataDir, "settings.json")
	if b, err := json.MarshalIndent(s, "", "  "); err == nil {
		_ = os.WriteFile(fp, b, 0644)
	}
}

func LoadOffsets(dataDir string) map[string]float64 {
	m := make(map[string]float64)
	fp := filepath.Join(dataDir, "offsets.json")
	raw, err := os.ReadFile(fp)
	if err != nil {
		return m
	}
	_ = json.Unmarshal(raw, &m)
	return m
}

func SaveOffsets(dataDir string, m map[string]float64) {
	_ = os.MkdirAll(dataDir, 0755)
	fp := filepath.Join(dataDir, "offsets.json")
	if b, err := json.MarshalIndent(m, "", "  "); err == nil {
		_ = os.WriteFile(fp, b, 0644)
	}
}

type logFontW struct {
	Height         int32
	Width          int32
	Escapement     int32
	Orientation    int32
	Weight         int32
	Italic         byte
	Underline      byte
	StrikeOut      byte
	CharSet        byte
	OutPrecision   byte
	ClipPrecision  byte
	Quality        byte
	PitchAndFamily byte
	FaceName       [32]uint16
}

var (
	modGdi32              = syscall.NewLazyDLL("gdi32.dll")
	modUser32Cfg          = syscall.NewLazyDLL("user32.dll")
	modComdlg32           = syscall.NewLazyDLL("comdlg32.dll")
	procGetDC             = modUser32Cfg.NewProc("GetDC")
	procReleaseDC         = modUser32Cfg.NewProc("ReleaseDC")
	procEnumFontFamExW    = modGdi32.NewProc("EnumFontFamiliesExW")
	procGetOpenFileNameW  = modComdlg32.NewProc("GetOpenFileNameW")
)

func ListSystemFonts() []string {
	hdc, _, _ := procGetDC.Call(0)
	if hdc == 0 {
		return []string{"Segoe UI", "Arial", "Consolas", "Calibri", "Tahoma"}
	}
	defer procReleaseDC.Call(0, hdc)

	seen := make(map[string]struct{})
	cb := syscall.NewCallback(func(lpelfe *logFontW, lpntme uintptr, fontType uint32, lParam uintptr) uintptr {
		name := syscall.UTF16ToString(lpelfe.FaceName[:])
		if name != "" && !strings.HasPrefix(name, "@") {
			seen[name] = struct{}{}
		}
		return 1
	})

	var lf logFontW
	lf.CharSet = 1 // DEFAULT_CHARSET
	_, _, _ = procEnumFontFamExW.Call(hdc, uintptr(unsafe.Pointer(&lf)), cb, 0, 0)

	fonts := make([]string, 0, len(seen))
	for k := range seen {
		fonts = append(fonts, k)
	}
	sort.Strings(fonts)
	if len(fonts) == 0 {
		return []string{"Segoe UI", "Arial", "Consolas"}
	}
	return fonts
}

type openFileNameW struct {
	StructSize      uint32
	HwndOwner       uintptr
	HInstance       uintptr
	Filter          *uint16
	CustomFilter    *uint16
	MaxCustFilter   uint32
	FilterIndex     uint32
	File            *uint16
	MaxFile         uint32
	FileTitle       *uint16
	MaxFileTitle    uint32
	InitialDir      *uint16
	Title           *uint16
	Flags           uint32
	FileOffset      uint16
	FileExtension   uint16
	DefExt          *uint16
	CustData        uintptr
	FnHook          uintptr
	TemplateName    *uint16
	PvReserved      uintptr
	DwReserved      uint32
	FlagsEx         uint32
}

func openFileNameFilterUTF16() []uint16 {
	return utf16.Encode([]rune("LRC Files (*.lrc)\x00*.lrc\x00All Files (*.*)\x00*.*\x00\x00"))
}

func OpenLrcFileDialog(ownerHwnd uintptr, lang string) string {
	_ = ownerHwnd
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED)
	if hr == nil {
		defer ole.CoUninitialize()
	}

	buf := make([]uint16, 4096)
	filter := openFileNameFilterUTF16()
	titleStr := "Pilih File LRC"
	if lang == "en" {
		titleStr = "Select LRC File"
	}
	title, _ := syscall.UTF16PtrFromString(titleStr)

	ofn := openFileNameW{
		StructSize: uint32(unsafe.Sizeof(openFileNameW{})),
		HwndOwner:  0,
		Filter:     &filter[0],
		File:       &buf[0],
		MaxFile:    uint32(len(buf)),
		Title:      title,
		Flags:      0x00080000 | 0x00001000 | 0x00000800 | 0x00000008, // EXPLORER | FILEMUSTEXIST | PATHMUSTEXIST | NOCHANGEDIR
	}
	ret, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if ret == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}
