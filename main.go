package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

//go:embed web/index.html
var indexHTML string

//go:embed web/settings.html
var settingsHTML string

type rect struct {
	Left   int32 `json:"left"`
	Top    int32 `json:"top"`
	Right  int32 `json:"right"`
	Bottom int32 `json:"bottom"`
}

type dwmMargins struct {
	Left, Right, Top, Bottom int32
}

var (
	modUser32Main                  = syscall.NewLazyDLL("user32.dll")
	modKernel32Main                = syscall.NewLazyDLL("kernel32.dll")
	modShell32                     = syscall.NewLazyDLL("shell32.dll")
	modDwmapi                      = syscall.NewLazyDLL("dwmapi.dll")
	procCreateMutexW               = modKernel32Main.NewProc("CreateMutexW")
	procCloseHandleMain            = modKernel32Main.NewProc("CloseHandle")
	procFindWindowWMain            = modUser32Main.NewProc("FindWindowW")
	procShowWindowMain             = modUser32Main.NewProc("ShowWindow")
	procSetForegroundWindowMain    = modUser32Main.NewProc("SetForegroundWindow")
	procGetWindowLongPtrW          = modUser32Main.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW          = modUser32Main.NewProc("SetWindowLongPtrW")
	procSetLayeredWindowAttributes = modUser32Main.NewProc("SetLayeredWindowAttributes")
	procSetWindowPos               = modUser32Main.NewProc("SetWindowPos")
	procGetWindowRect              = modUser32Main.NewProc("GetWindowRect")
	procGetForegroundWindow        = modUser32Main.NewProc("GetForegroundWindow")
	procGetAncestor                = modUser32Main.NewProc("GetAncestor")
	procSystemParametersInfoW      = modUser32Main.NewProc("SystemParametersInfoW")
	procSendMessageW               = modUser32Main.NewProc("SendMessageW")
	procReleaseCapture             = modUser32Main.NewProc("ReleaseCapture")
	procRegisterWindowMessageW     = modUser32Main.NewProc("RegisterWindowMessageW")
	procDwmExtendFrame             = modDwmapi.NewProc("DwmExtendFrameIntoClientArea")
	procSetAppUserModelID          = modShell32.NewProc("SetCurrentProcessExplicitAppUserModelID")
	procShellExecuteW              = modShell32.NewProc("ShellExecuteW")
)

const (
	gwlStyle        = -16
	gwlExStyle      = -20
	wsPopup         = 0x80000000
	wsClipChildren  = 0x02000000
	wsExTopmost     = 0x00000008
	wsExTransparent = 0x00000020
	wsExLayered     = 0x00080000
	lwaAlpha        = 0x00000002
	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020
	wmClose         = 0x0010
	wmSetIcon       = 0x0080
	wmNcLButtonDown = 0x00A1
	wmCommand       = 0x0111
	wmExitSizeMove  = 0x0232
	htCaption       = 2
	htLeft          = 10
	htRight         = 11
	htTop           = 12
	htTopLeft       = 13
	htTopRight      = 14
	htBottom        = 15
	htBottomLeft    = 16
	htBottomRight   = 17
	gaRoot          = 2
	spiGetWorkArea  = 48
)

func resizeHitTest(edge string) uintptr {
	switch edge {
	case "w":
		return htLeft
	case "e":
		return htRight
	case "n":
		return htTop
	case "nw":
		return htTopLeft
	case "ne":
		return htTopRight
	case "s":
		return htBottom
	case "sw":
		return htBottomLeft
	default:
		return htBottomRight
	}
}

func getWindowLongPtr(hwnd uintptr, idx int) uintptr {
	idx32 := int32(idx)
	r, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(idx32))
	return r
}

func setWindowLongPtr(hwnd uintptr, idx int, val uintptr) uintptr {
	idx32 := int32(idx)
	r, _, _ := procSetWindowLongPtrW.Call(hwnd, uintptr(idx32), val)
	return r
}

func getPrimaryWorkArea() rect {
	var r rect
	ok, _, _ := procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&r)), 0)
	if ok == 0 || r.Right <= r.Left || r.Bottom <= r.Top {
		return rect{0, 0, 1920, 1032}
	}
	return r
}

func clampToScreen(x, y, w, h int) (int, int, int, int) {
	wa := getPrimaryWorkArea()
	waW := int(wa.Right - wa.Left)
	waH := int(wa.Bottom - wa.Top)
	if w < 200 || w > waW {
		w = 600
		if w > waW-40 {
			w = waW - 40
		}
	}
	if h < 80 || h > waH {
		h = 300
		if h > waH-40 {
			h = waH - 40
		}
	}
	if x == -1 && y == -1 {
		x = int(wa.Left) + (waW-w)/2
		y = int(wa.Bottom) - h - 20
		return x, y, w, h
	}
	visible := x >= int(wa.Left)-w+50 && x <= int(wa.Right)-50 &&
		y >= int(wa.Top)-h+40 && y <= int(wa.Bottom)-40
	if !visible {
		x = int(wa.Left) + (waW-w)/2
		y = int(wa.Bottom) - h - 20
	}
	return x, y, w, h
}

type uiUpdatePayload struct {
	HasSession    bool              `json:"has_session"`
	IsPlaying     bool              `json:"is_playing"`
	Title         string            `json:"title"`
	Artist        string            `json:"artist"`
	SongID        string            `json:"song_id"`
	Position      float64           `json:"position"`
	Timestamp     float64           `json:"timestamp"`
	Latency       float64           `json:"latency"`
	Offset        float64           `json:"offset"`
	Source        string            `json:"source"`
	Status        string            `json:"status,omitempty"`
	Listening     bool              `json:"listening"`
	ListenMode    string            `json:"listen_mode,omitempty"`
	Lyrics        string            `json:"lyrics,omitempty"`
	LyricsUpgrade bool              `json:"lyrics_upgrade,omitempty"`
	RomanUpdate   bool              `json:"roman_update,omitempty"`
	RomanMap      map[string]string `json:"roman_map,omitempty"`
}

func acquireSingleInstance() (uintptr, bool) {
	name, _ := syscall.UTF16PtrFromString(`Local\LyrixDesktopOverlaySingleInstance`)
	h, _, err := procCreateMutexW.Call(0, 1, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return 0, true
	}
	if errno, ok := err.(syscall.Errno); ok && errno == 183 { // ERROR_ALREADY_EXISTS
		_, _, _ = procCloseHandleMain.Call(h)
		cls, _ := syscall.UTF16PtrFromString("LyrixWebWindow")
		if existing, _, _ := procFindWindowWMain.Call(uintptr(unsafe.Pointer(cls)), 0); existing != 0 {
			_, _, _ = procShowWindowMain.Call(existing, 9) // SW_RESTORE
			_, _, _ = procSetForegroundWindowMain.Call(existing)
		}
		return 0, false
	}
	return h, true
}

func main() {
	CleanupOldUpdateBinary()
	mutexHandle, ok := acquireSingleInstance()
	if !ok {
		os.Exit(0)
	}
	var mutexMu sync.Mutex
	releaseSingleInstance := func() {
		mutexMu.Lock()
		if mutexHandle != 0 {
			_, _, _ = procCloseHandleMain.Call(mutexHandle)
			mutexHandle = 0
		}
		mutexMu.Unlock()
	}
	defer releaseSingleInstance()
	appID, _ := syscall.UTF16PtrFromString("Lyrix.App.Go.1.0")
	_, _, _ = procSetAppUserModelID.Call(uintptr(unsafe.Pointer(appID)))

	dataDir := ResolveDataDir()
	cacheDir := filepath.Join(dataDir, "cache")
	_ = os.MkdirAll(cacheDir, 0755)

	var (
		mu                sync.Mutex
		settings          = LoadSettings(dataDir)
		offsets           = LoadOffsets(dataDir)
		activeSource      = "smtc"
		curSongID         = ""
		curTitle          = ""
		curArtist         = ""
		curRawLrc         = ""
		lrcCandidates     []string
		lrcCandIdx        int
		latestState       *MediaState
		hitRects          []rect
		settingsWin       *WebWindow
		settingsOrig      Settings
		settingsCommitted bool
		settingsInitTab   string
		latestUpdate      *UpdateInfo
		karaokeChecked    = loadKaraokeChecked(cacheDir)
		stopCh            = make(chan struct{})
		fgWakeCh          = make(chan struct{}, 1)
		stopOnce          sync.Once
	)

	x, y, winW, winH := clampToScreen(settings.PosX, settings.PosY, settings.Width, settings.Height)
	settings.PosX, settings.PosY, settings.Width, settings.Height = x, y, winW, winH

	localApp := os.Getenv("LOCALAPPDATA")
	wvDataPath := filepath.Join(dataDir, "webview2")
	if localApp != "" {
		wvDataPath = filepath.Join(localApp, "LyrixWebView2")
	}

	bigIcon, smallIcon := LoadExeIcons()
	if bigIcon == 0 {
		bigIcon = CreateHICONFromSVGKind("app", settings.ColorActive)
	}
	if smallIcon == 0 {
		smallIcon = bigIcon
	}
	w := NewWebWindow(WebWindowOptions{
		Title:         "Lyrix",
		X:             x,
		Y:             y,
		Width:         winW,
		Height:        winH,
		DataPath:      wvDataPath,
		BigIcon:       bigIcon,
		SmallIcon:     smallIcon,
		Transparent:   true,
		QuitOnDestroy: true,
	})
	if w == nil {
		os.Exit(1)
	}
	hwnd := w.HWND()

	if smallIcon != 0 {
		_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, 0, smallIcon)
	}
	if bigIcon != 0 {
		_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, 1, bigIcon)
	}

	topmost := ^uintptr(0)
	_, _, _ = procSetWindowPos.Call(hwnd, topmost, uintptr(x), uintptr(y), uintptr(winW), uintptr(winH), swpNoActivate)

	tb := NewTaskbarControls()
	smtc := NewSMTCClient()
	resona := NewResonaReader()
	ytChapters := NewYTChapterResolver()
	recognizer := NewAudioRecognizer()
	recognizer.EnsureCapture(settings.AudioListenMode != "off")

	// Check GitHub Releases silently 5s after startup
	go func() {
		select {
		case <-stopCh:
			return
		case <-time.After(5 * time.Second):
		}
		info := CheckForUpdate()
		mu.Lock()
		infoCopy := info
		latestUpdate = &infoCopy
		mu.Unlock()
		if info.HasUpdate {
			if b, err := json.Marshal(info); err == nil {
				js := "window.__onUpdateAvailable && window.__onUpdateAvailable(" + string(b) + ");"
				w.Dispatch(func() {
					w.Eval(js)
				})
			}
		}
	}()

	handleMediaCmd := func(cmd string) {
		mu.Lock()
		src := activeSource
		mu.Unlock()
		if src == "resona" {
			if cmd == "pp" {
				resona.NotifyPlayPause()
			}
			SendMediaKey(cmd)
		} else {
			smtc.Command(cmd)
		}
	}

	saveWindowRect := func() {
		var rc rect
		ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		if ok != 0 {
			wPx := int(rc.Right - rc.Left)
			hPx := int(rc.Bottom - rc.Top)
			if wPx >= 200 && hPx >= 80 {
				mu.Lock()
				settings.PosX = int(rc.Left)
				settings.PosY = int(rc.Top)
				settings.Width = wPx
				settings.Height = hPx
				sCopy := settings
				mu.Unlock()
				SaveSettings(dataDir, sCopy)
			}
		}
	}

	shutdown := func() {
		stopOnce.Do(func() {
			close(stopCh)
			mu.Lock()
			sw := settingsWin
			settingsWin = nil
			mu.Unlock()
			if sw != nil {
				sw.Close()
			}
			saveWindowRect()
			tb.Cleanup()
			if smallIcon != 0 && smallIcon != bigIcon {
				procDestroyIcon.Call(smallIcon)
			}
			if bigIcon != 0 {
				procDestroyIcon.Call(bigIcon)
			}
			bigIcon = 0
			smallIcon = 0
			recognizer.Close()
			smtc.Close()
		})
	}

	w.OnTaskbarCreated = func() {
		tb.ResetAdded()
		mu.Lock()
		col := settings.ColorActive
		playing := latestState != nil && latestState.IsPlaying
		mu.Unlock()
		tb.EnsureAdded(hwnd, playing, col)
	}
	w.OnThumbClick = func(id uint32) {
		switch id {
		case btnPrevID:
			go handleMediaCmd("p")
		case btnPlayPauseID:
			go handleMediaCmd("pp")
		case btnNextID:
			go handleMediaCmd("n")
		}
	}
	w.OnRectChanged = saveWindowRect
	w.OnActivate = func(active bool) {
		select {
		case fgWakeCh <- struct{}{}:
		default:
		}
	}
	w.OnClose = shutdown

	// JS <-> Go bindings
	_ = w.Bind("getInitState", func() map[string]interface{} {
		mu.Lock()
		s := settings
		st := latestState
		sid := curSongID
		lrc := curRawLrc
		tSnap, aSnap := curTitle, curArtist
		off := DefaultOffset
		if sid != "" {
			if v, ok := offsets[sid]; ok {
				off = v
			}
		}
		mu.Unlock()

		if st != nil {
			go func() {
				time.Sleep(60 * time.Millisecond)
				var romMap map[string]string
				if s.RomanMode != "off" && lrc != "" && DetectNonLatinLang(lrc) != "" {
					romMap = LoadRomanCache(cacheDir, tSnap, aSnap)
				}
				emitUI(w, uiUpdatePayload{
					HasSession: true,
					IsPlaying:  st.IsPlaying,
					Title:      tSnap,
					Artist:     aSnap,
					SongID:     sid,
					Position:   st.Position,
					Timestamp:  st.Timestamp,
					Latency:    st.Latency,
					Offset:     off,
					Source:     st.Source,
					Lyrics:     lrc,
					RomanMap:   romMap,
				})
			}()
		}

		return map[string]interface{}{
			"settings": s,
		}
	})

	_ = w.Bind("setHitRects", func(rects []rect) {
		mu.Lock()
		hitRects = rects
		mu.Unlock()
	})

	applySettingsPreview := func(s Settings) {
		b, err := json.Marshal(s)
		if err != nil {
			return
		}
		js := "window.__applyPreview && window.__applyPreview(" + string(b) + ");"
		w.Dispatch(func() {
			w.Eval(js)
		})
	}

	_ = w.Bind("startDrag", func() {
		w.Dispatch(func() {
			_, _, _ = procReleaseCapture.Call()
			_, _, _ = procSendMessageW.Call(hwnd, wmNcLButtonDown, htCaption, 0)
		})
	})

	_ = w.Bind("startResize", func(edge string) {
		w.Dispatch(func() {
			ht := resizeHitTest(edge)
			_, _, _ = procReleaseCapture.Call()
			_, _, _ = procSendMessageW.Call(hwnd, wmNcLButtonDown, ht, 0)
		})
	})

	_ = w.Bind("mediaCmd", func(cmd string) {
		go handleMediaCmd(cmd)
	})

	_ = w.Bind("adjustOffset", func(delta float64) float64 {
		mu.Lock()
		sid := curSongID
		val := DefaultOffset
		if sid != "" {
			if cur, ok := offsets[sid]; ok {
				val = cur
			}
			val += delta
			offsets[sid] = val
			SaveOffsets(dataDir, offsets)
		}
		mu.Unlock()
		return val
	})

	_ = w.Bind("openLrcFile", func() string {
		mu.Lock()
		lang := settings.Language
		mu.Unlock()
		path := OpenLrcFileDialog(hwnd, lang)
		if path == "" {
			return ""
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return ""
		}
		txt := string(raw)
		mu.Lock()
		t, a := curTitle, curArtist
		curRawLrc = txt
		mu.Unlock()
		if t != "" {
			_ = os.WriteFile(CacheLrcPath(cacheDir, t, a), raw, 0644)
		}
		return txt
	})

	_ = w.Bind("toggleListenMode", func() string {
		mu.Lock()
		next := "force"
		if settings.AudioListenMode == "force" {
			next = "auto"
		}
		settings.AudioListenMode = next
		sCopy := settings
		mu.Unlock()
		SaveSettings(dataDir, sCopy)
		if next == "force" {
			recognizer.TriggerNow()
		} else {
			recognizer.ResetMatch()
		}
		return next
	})

	_ = w.Bind("toggleSolidBg", func() bool {
		mu.Lock()
		settings.SolidBg = !settings.SolidBg
		sCopy := settings
		mu.Unlock()
		SaveSettings(dataDir, sCopy)
		return sCopy.SolidBg
	})

	_ = w.Bind("listenNow", func() {
		recognizer.TriggerNow()
	})

	_ = w.Bind("cycleLyrics", func() map[string]interface{} {
		mu.Lock()
		title := curTitle
		artist := curArtist
		curLrc := curRawLrc
		cands := append([]string(nil), lrcCandidates...)
		idx := lrcCandIdx
		romMode := settings.RomanMode
		apiKey := settings.BetterLyricsApiKey
		dur := 0
		if latestState != nil {
			dur = latestState.Duration
		}
		mu.Unlock()

		if title == "" {
			return map[string]interface{}{"unchanged": true, "index": 0, "total": 0}
		}

		if len(cands) == 0 {
			seen := make(map[string]bool)
			addCand := func(raw, source string) {
				tagged := strings.TrimSpace(tagLyricsSource(raw, source))
				if tagged == "" || !HasValidTimestamps(tagged) {
					return
				}
				if seen[tagged] {
					return
				}
				seen[tagged] = true
				cands = append(cands, tagged)
			}
			if strings.TrimSpace(curLrc) != "" {
				s := strings.TrimSpace(curLrc)
				seen[s] = true
				cands = append(cands, s)
			}
			cTitle, cArtist := CleanTrackMetadata(title, artist)
			if lp, _ := FetchLyricsPlus(cTitle, cArtist, dur); lp != "" {
				addCand(lp, "LyricsPlus")
			}
			if bl := FetchBetterLyrics(cTitle, cArtist, apiKey); bl != "" {
				addCand(bl, "BetterLyrics")
			}
			for _, lr := range FetchLrclibCandidates(cTitle, cArtist) {
				addCand(lr, "LRCLIB")
				if len(cands) >= 8 {
					break
				}
			}
			if len(cands) < 8 {
				if left, right, ok := SplitArtistTitle(cTitle); ok && cArtist != "" {
					for _, lr := range FetchLrclibCandidates(left, cArtist) {
						addCand(lr, "LRCLIB")
						if len(cands) >= 8 {
							break
						}
					}
					if len(cands) < 8 {
						for _, lr := range FetchLrclibCandidates(right, cArtist) {
							addCand(lr, "LRCLIB")
							if len(cands) >= 8 {
								break
							}
						}
					}
				}
			}
		}

		if len(cands) <= 1 {
			mu.Lock()
			if curTitle == title && curArtist == artist {
				lrcCandidates = cands
				lrcCandIdx = 0
			}
			mu.Unlock()
			return map[string]interface{}{"index": 1, "total": len(cands), "unchanged": true}
		}

		nextIdx := (idx + 1) % len(cands)
		picked := cands[nextIdx]

		mu.Lock()
		stillSame := curTitle == title && curArtist == artist
		if stillSame {
			lrcCandidates = cands
			lrcCandIdx = nextIdx
			curRawLrc = picked
		}
		mu.Unlock()

		if !stillSame {
			return map[string]interface{}{"unchanged": true}
		}

		_ = os.WriteFile(CacheLrcPath(cacheDir, title, artist), []byte(picked), 0644)
		recognizer.SetTrackEnd(title, artist, MaxLrcEndTime(picked))

		var romMap map[string]string
		if romMode != "off" && DetectNonLatinLang(picked) != "" {
			romMap = LoadRomanCache(cacheDir, title, artist)
			if romMap == nil {
				go fetchRomanBg(w, &mu, &curTitle, &curArtist, &latestState, &offsets, cacheDir, title, artist, picked)
			}
		}

		return map[string]interface{}{
			"lyrics":    picked,
			"index":     nextIdx + 1,
			"total":     len(cands),
			"roman_map": romMap,
		}
	})

	openSettingsWithTab := func(tab string) {
		mu.Lock()
		settingsInitTab = tab
		existing := settingsWin
		sSnap := settings
		mu.Unlock()
		if existing != nil {
			w.Dispatch(func() {
				existing.BringToFront()
				if tab != "" {
					existing.Eval(fmt.Sprintf("window.__switchTab && window.__switchTab(%q)", tab))
				}
			})
			return
		}

		w.Dispatch(func() {
			mu.Lock()
			if settingsWin != nil {
				sw := settingsWin
				mu.Unlock()
				sw.BringToFront()
				if tab != "" {
					sw.Eval(fmt.Sprintf("window.__switchTab && window.__switchTab(%q)", tab))
				}
				return
			}
			settingsOrig = sSnap
			settingsCommitted = false
			scale := float64(GetWindowDPI(hwnd)) / 96.0
			reqW := int(390.0 * scale)
			reqH := int(390.0 * scale)
			wa := getPrimaryWorkArea()
			if reqW > int(wa.Right-wa.Left)-16 {
				reqW = int(wa.Right-wa.Left) - 16
			}
			if reqH > int(wa.Bottom-wa.Top)-16 {
				reqH = int(wa.Bottom-wa.Top) - 16
			}
			sx := sSnap.PosX + (sSnap.Width-reqW)/2
			sy := sSnap.PosY - reqH/2
			if sx+reqW > int(wa.Right)-8 {
				sx = int(wa.Right) - reqW - 8
			}
			if sx < int(wa.Left)+8 {
				sx = int(wa.Left) + 8
			}
			if sy+reqH > int(wa.Bottom)-8 {
				sy = int(wa.Bottom) - reqH - 8
			}
			if sy < int(wa.Top)+8 {
				sy = int(wa.Top) + 8
			}
			swW, swH := reqW, reqH
			mu.Unlock()

			sw := NewWebWindow(WebWindowOptions{
				Title:         "Pengaturan Lyrix",
				X:             sx,
				Y:             sy,
				Width:         swW,
				Height:        swH,
				DataPath:      wvDataPath,
				BigIcon:       bigIcon,
				SmallIcon:     smallIcon,
				Owner:         hwnd,
				Transparent:   false,
				QuitOnDestroy: false,
			})
			if sw == nil {
				return
			}

			mu.Lock()
			settingsWin = sw
			mu.Unlock()

			_ = sw.Bind("getSettingsInit", func() map[string]interface{} {
				mu.Lock()
				cur := settings
				initTab := settingsInitTab
				upd := latestUpdate
				mu.Unlock()
				return map[string]interface{}{
					"settings":    cur,
					"fonts":       ListSystemFonts(),
					"version":     AppVersion,
					"initial_tab": initTab,
					"update":      upd,
				}
			})
			_ = sw.Bind("checkUpdate", func() UpdateInfo {
				info := CheckForUpdate()
				mu.Lock()
				infoCopy := info
				latestUpdate = &infoCopy
				mu.Unlock()
				return info
			})
			_ = sw.Bind("applyUpdate", func(downloadURL, assetName string) string {
				releaseSingleInstance()
				if err := ApplyUpdate(downloadURL, assetName); err != nil {
					if h, ok := acquireSingleInstance(); ok {
						mutexMu.Lock()
						mutexHandle = h
						mutexMu.Unlock()
					}
					return err.Error()
				}
				go func() {
					time.Sleep(250 * time.Millisecond)
					shutdown()
					os.Exit(0)
				}()
				return ""
			})
			_ = sw.Bind("startSettingsDrag", func() {
				sw.Dispatch(func() {
					_, _, _ = procReleaseCapture.Call()
					_, _, _ = procSendMessageW.Call(sw.HWND(), wmNcLButtonDown, htCaption, 0)
				})
			})
			_ = sw.Bind("openExternalURL", func(rawURL string) {
				go openExternalURL(rawURL)
			})
			_ = sw.Bind("previewSettings", func(newS Settings) {
				applySettingsPreview(newS)
			})
			_ = sw.Bind("cancelSettings", func() {
				mu.Lock()
				orig := settingsOrig
				mu.Unlock()
				applySettingsPreview(orig)
				sw.Dispatch(func() { sw.Close() })
			})
			_ = sw.Bind("commitSettings", func(newS Settings) {
				mu.Lock()
				settingsCommitted = true
				oldRoman := settings.RomanMode
				oldColor := settings.ColorActive
				newS.PosX = settings.PosX
				newS.PosY = settings.PosY
				newS.Width = settings.Width
				newS.Height = settings.Height
				newS.SolidBg = settings.SolidBg
				settings = newS
				lrcSnapshot := curRawLrc
				tSnap, aSnap := curTitle, curArtist
				playing := latestState != nil && latestState.IsPlaying
				mu.Unlock()

				SaveSettings(dataDir, newS)
				if newS.AudioListenMode == "off" {
					recognizer.EnsureCapture(false)
				} else {
					recognizer.EnsureCapture(true)
				}
				applySettingsPreview(newS)
				if newS.ColorActive != oldColor {
					w.Dispatch(func() {
						tb.UpdateState(hwnd, playing, newS.ColorActive)
					})
				}
				if newS.RomanMode != "off" && oldRoman != newS.RomanMode && lrcSnapshot != "" && DetectNonLatinLang(lrcSnapshot) != "" {
					go func() {
						romMap := LoadRomanCache(cacheDir, tSnap, aSnap)
						if romMap == nil {
							romMap = FetchRomanizationMap(lrcSnapshot)
							SaveRomanCache(cacheDir, tSnap, aSnap, romMap)
						}
						if len(romMap) > 0 {
							mu.Lock()
							same := curTitle == tSnap && curArtist == aSnap
							st := latestState
							off := DefaultOffset
							if curSongID != "" {
								if v, ok := offsets[curSongID]; ok {
									off = v
								}
							}
							mu.Unlock()
							if same && st != nil {
								emitUI(w, uiUpdatePayload{
									HasSession:  true,
									IsPlaying:   st.IsPlaying,
									Title:       tSnap,
									Artist:      aSnap,
									SongID:      fmt.Sprintf("%s-%s", tSnap, aSnap),
									Position:    st.Position,
									Timestamp:   st.Timestamp,
									Latency:     st.Latency,
									Offset:      off,
									Source:      st.Source,
									RomanUpdate: true,
									RomanMap:    romMap,
								})
							}
						}
					}()
				}
				sw.Dispatch(func() { sw.Close() })
			})

			sw.OnDestroy = func() {
				mu.Lock()
				committed := settingsCommitted
				orig := settingsOrig
				settingsWin = nil
				mu.Unlock()
				if !committed {
					applySettingsPreview(orig)
				}
			}

			sw.SetHtml(settingsHTML)
		})
	}

	_ = w.Bind("openSettings", func() {
		openSettingsWithTab("")
	})
	_ = w.Bind("openSettingsAbout", func() {
		openSettingsWithTab("about")
	})

	_ = w.Bind("closeApp", func() {
		w.Dispatch(func() {
			shutdown()
			w.Terminate()
		})
	})

	w.SetHtml(indexHTML)

	// Delayed taskbar fallback init
	go func() {
		select {
		case <-time.After(450 * time.Millisecond):
			w.Dispatch(func() {
				mu.Lock()
				col := settings.ColorActive
				playing := latestState != nil && latestState.IsPlaying
				mu.Unlock()
				tb.EnsureAdded(hwnd, playing, col)
				tb.SetTooltip(hwnd, "Lyrix")
			})
		case <-stopCh:
		}
	}()

	// Foreground / click-through / topmost loop (60ms)
	go func() {
		myPid := os.Getpid()
		isActive := false
		lastClickThrough := true
		topTick := 0
		tick := time.NewTicker(60 * time.Millisecond)
		defer tick.Stop()
		syncWindowState := func(doTopmost bool) {
			fg, _, _ := procGetForegroundWindow.Call()
			root, _, _ := procGetAncestor.Call(fg, gaRoot)
			owner, _, _ := procGetWindow.Call(fg, gwOwner)
			var fgPid uint32
			if fg != 0 {
				_, _, _ = procGetWindowThreadPID.Call(fg, uintptr(unsafe.Pointer(&fgPid)))
			}
			mu.Lock()
			sw := settingsWin
			rectsCopy := append([]rect(nil), hitRects...)
			mu.Unlock()
			var swHwnd uintptr
			if sw != nil {
				swHwnd = sw.HWND()
			}
			wantActive := (fg == hwnd) || (root == hwnd) || (owner == hwnd) ||
				(swHwnd != 0 && (fg == swHwnd || root == swHwnd || owner == swHwnd)) ||
				(fgPid != 0 && int(fgPid) == myPid)
			overLyric := !wantActive && w.IsCursorInRects(rectsCopy)
			wantClickThrough := !wantActive && !overLyric

			activeChanged := wantActive != isActive
			ctChanged := wantClickThrough != lastClickThrough
			if activeChanged || ctChanged || doTopmost {
				isActive = wantActive
				lastClickThrough = wantClickThrough
				act := wantActive
				ct := wantClickThrough
				w.Dispatch(func() {
					if ctChanged || activeChanged {
						w.SetClickThrough(ct)
					}
					if activeChanged {
						if act {
							w.Eval("window.__setActive && window.__setActive(true)")
						} else {
							w.Eval("window.__setActive && window.__setActive(false)")
						}
					}
					if doTopmost {
						_, _, _ = procSetWindowPos.Call(hwnd, topmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
					}
				})
			}
		}
		for {
			select {
			case <-stopCh:
				return
			case <-fgWakeCh:
				syncWindowState(false)
			case <-tick.C:
				topTick++
				syncWindowState(topTick%3 == 0)
			}
		}
	}()

	// Main media & lyrics worker loop (100ms)
	go func() {
		var fetchGen uint64
		var lastSMTCKey string
		var lastSMTCPos float64
		var lastSMTCWall float64
		var smtcNotFoundKey string
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-tick.C:
				smtcState := smtc.Poll()
				resonaState := resona.Poll()
				nowSec := float64(time.Now().UnixNano()) / 1e9

				liveSMTCPos := 0.0
				if smtcState != nil {
					liveSMTCPos = smtcState.Position
					if smtcState.IsPlaying && smtcState.Timestamp > 0 {
						liveSMTCPos += math.Max(0, nowSec-smtcState.Timestamp)
					}
				}

				mu.Lock()
				listenMode := settings.AudioListenMode
				if listenMode == "" {
					listenMode = "auto"
				}
				uiLang := settings.Language
				nfKey := smtcNotFoundKey
				mu.Unlock()
				recognizer.EnsureCapture(listenMode != "off")

				smtcKey := ""
				if smtcState != nil && smtcState.Title != "" {
					smtcKey = smtcState.Title + "|" + smtcState.Artist
					if smtcKey != lastSMTCKey {
						lastSMTCKey = smtcKey
						lastSMTCPos = liveSMTCPos
						lastSMTCWall = nowSec
						if smtcState.Duration >= 480 {
							recognizer.TriggerNow()
						}
					} else {
						expectedPos := lastSMTCPos
						if smtcState.IsPlaying && lastSMTCWall > 0 {
							expectedPos += math.Max(0, nowSec-lastSMTCWall)
						}
						if (smtcState.Duration >= 480 || listenMode == "force" || smtcKey == nfKey) && math.Abs(liveSMTCPos-expectedPos) > 3.5 {
							recognizer.NotifySeek()
						}
						lastSMTCPos = liveSMTCPos
						lastSMTCWall = nowSec
					}
				} else {
					lastSMTCKey = ""
					lastSMTCPos = 0
					lastSMTCWall = 0
				}

				resonaPlaying := resonaState != nil && resonaState.IsPlaying
				smtcPlaying := smtcState != nil && smtcState.IsPlaying && smtcState.Title != ""
				smtcIsLong := smtcState != nil && smtcState.Duration >= 480
				smtcNotFound := smtcKey != "" && smtcKey == nfKey

				var chapterState *MediaState
				ytChaptersPending := false
				ytNoChapters := false
				if smtcIsLong && smtcState != nil && smtcState.Title != "" && listenMode != "force" {
					chList, chReady := ytChapters.Lookup(smtcState.Title, smtcState.Artist, smtcState.Duration)
					if chReady && len(chList) > 0 {
						if ch, relPos := ActiveChapter(chList, liveSMTCPos); ch != nil {
							chapterState = &MediaState{
								HasSession: true,
								IsPlaying:  smtcState.IsPlaying,
								Title:      ch.Title,
								Artist:     ch.Artist,
								Duration:   int(math.Max(0, ch.EndSec-ch.StartSec)),
								Position:   relPos,
								Timestamp:  nowSec,
								Source:     "yt_chapter",
								Latency:    smtcState.Latency,
							}
						}
					} else if !chReady {
						ytChaptersPending = true
					} else {
						ytNoChapters = true
					}
				}

				wantAudio := false
				if listenMode == "force" {
					wantAudio = true
				} else if chapterState != nil {
					wantAudio = false
				} else if listenMode == "auto" && !resonaPlaying {
					if (smtcPlaying && (smtcIsLong || smtcNotFound)) || (!smtcPlaying && recognizer.IsAudioActive()) {
						wantAudio = true
					}
				}

				audioState, isScanning := recognizer.Poll(wantAudio)

				var chosen *MediaState
				if chapterState != nil {
					chosen = chapterState
				} else if wantAudio {
					if audioState != nil {
						chosen = audioState
					} else if !isScanning && smtcState != nil && smtcState.Title != "" && !smtcIsLong && !smtcNotFound {
						chosen = smtcState
					}
				} else if smtcPlaying {
					chosen = smtcState
				} else if resonaPlaying {
					chosen = resonaState
				} else if smtcState != nil && smtcState.Title != "" {
					chosen = smtcState
				} else if resonaState != nil {
					chosen = resonaState
				}

				if chosen == nil && (wantAudio || listenMode == "force") {
					statusLabel := "Mendengarkan lagu..."
					if uiLang == "en" {
						statusLabel = "Listening for song..."
						if ytChaptersPending && recognizer.IsAudioBlocked() {
							statusLabel = "Searching YouTube tracklist..."
						} else if ytNoChapters && recognizer.IsAudioBlocked() {
							statusLabel = "Video has no chapters & audio blocked by Kaspersky"
						} else if recognizer.IsAudioBlocked() {
							statusLabel = "Audio access blocked (check Kaspersky / audio permission)"
						} else if !recognizer.IsAudioActive() {
							statusLabel = "Waiting for audio..."
						}
					} else {
						if ytChaptersPending && recognizer.IsAudioBlocked() {
							statusLabel = "Mencari daftar lagu YouTube..."
						} else if ytNoChapters && recognizer.IsAudioBlocked() {
							statusLabel = "Video tanpa chapter & audio diblokir Kaspersky"
						} else if recognizer.IsAudioBlocked() {
							statusLabel = "Akses audio diblokir (cek Kaspersky / izin audio)"
						} else if !recognizer.IsAudioActive() {
							statusLabel = "Menunggu suara..."
						}
					}
					w.Dispatch(func() {
						w.SetTitle("Lyrix - " + statusLabel)
						tb.SetTooltip(hwnd, "Lyrix - "+statusLabel)
					})
					emitUI(w, uiUpdatePayload{
						HasSession: true,
						IsPlaying:  isScanning,
						Title:      statusLabel,
						Source:     "audio",
						Status:     "LISTENING",
						Listening:  isScanning,
						ListenMode: listenMode,
					})
					continue
				}

				if chosen == nil {
					mu.Lock()
					hadTrack := curTitle != "" || curArtist != ""
					curTitle = ""
					curArtist = ""
					curSongID = ""
					curRawLrc = ""
					lrcCandidates = nil
					lrcCandIdx = 0
					latestState = nil
					col := settings.ColorActive
					mu.Unlock()
					if hadTrack {
						w.Dispatch(func() {
							w.SetTitle("Lyrix")
							tb.UpdateState(hwnd, false, col)
							tb.SetTooltip(hwnd, "Lyrix")
						})
					}
					emitUI(w, uiUpdatePayload{HasSession: false, Listening: isScanning, ListenMode: listenMode})
					continue
				}

				mu.Lock()
				activeSource = chosen.Source
				latestState = chosen
				col := settings.ColorActive
				romMode := settings.RomanMode
				apiKey := settings.BetterLyricsApiKey
				songChanged := chosen.Title != curTitle || chosen.Artist != curArtist
				if songChanged {
					fetchGen++
					curTitle = chosen.Title
					curArtist = chosen.Artist
					curSongID = fmt.Sprintf("%s-%s", chosen.Title, chosen.Artist)
					curRawLrc = ""
					lrcCandidates = nil
					lrcCandIdx = 0
				}
				sid := curSongID
				off := DefaultOffset
				if v, ok := offsets[sid]; ok {
					off = v
				}
				gen := fetchGen
				mu.Unlock()

				playing := chosen.IsPlaying
				tip := chosen.Title
				if chosen.Artist != "" {
					tip = chosen.Title + " - " + chosen.Artist
				}
				w.Dispatch(func() {
					w.SetTitle(tip)
					tb.UpdateState(hwnd, playing, col)
					tb.SetTooltip(hwnd, tip)
				})

				if !songChanged {
					emitUI(w, uiUpdatePayload{
						HasSession: true,
						IsPlaying:  chosen.IsPlaying,
						Title:      chosen.Title,
						Artist:     chosen.Artist,
						SongID:     sid,
						Position:   chosen.Position,
						Timestamp:  chosen.Timestamp,
						Latency:    chosen.Latency,
						Offset:     off,
						Source:     chosen.Source,
						Listening:  isScanning,
						ListenMode: listenMode,
					})
					continue
				}

				// New track detected
				lowerT := strings.ToLower(strings.TrimSpace(chosen.Title))
				if lowerT == "advertisement" || lowerT == "iklan" || lowerT == "spotify" || lowerT == "spotify free" {
					emitUI(w, uiUpdatePayload{
						HasSession: true,
						IsPlaying:  chosen.IsPlaying,
						Title:      chosen.Title,
						Artist:     chosen.Artist,
						SongID:     sid,
						Position:   chosen.Position,
						Timestamp:  chosen.Timestamp,
						Latency:    chosen.Latency,
						Offset:     off,
						Source:     chosen.Source,
						Status:     "AD",
					})
					continue
				}

				cachePath := CacheLrcPath(cacheDir, chosen.Title, chosen.Artist)
				if raw, err := os.ReadFile(cachePath); err == nil && len(raw) > 0 && HasValidTimestamps(string(raw)) {
					lrc := string(raw)
					mu.Lock()
					curRawLrc = lrc
					mu.Unlock()
					recognizer.SetTrackEnd(chosen.Title, chosen.Artist, MaxLrcEndTime(lrc))

					var romMap map[string]string
					if romMode != "off" && DetectNonLatinLang(lrc) != "" {
						romMap = LoadRomanCache(cacheDir, chosen.Title, chosen.Artist)
						if romMap == nil {
							go fetchRomanBg(w, &mu, &curTitle, &curArtist, &latestState, &offsets, cacheDir, chosen.Title, chosen.Artist, lrc)
						}
					}

					if !HasWordTags(lrc) {
						cKey := fmt.Sprintf("%s - %s", chosen.Artist, chosen.Title)
						mu.Lock()
						already := karaokeChecked[cKey]
						if !already {
							karaokeChecked[cKey] = true
							saveKaraokeChecked(cacheDir, karaokeChecked)
						}
						mu.Unlock()
						if !already {
							go upgradeCachedBg(w, &mu, &curTitle, &curArtist, &curRawLrc, &latestState, &offsets, cacheDir, cachePath, chosen.Title, chosen.Artist, chosen.Duration, apiKey, romMode)
						}
					}

					emitUI(w, uiUpdatePayload{
						HasSession: true,
						IsPlaying:  chosen.IsPlaying,
						Title:      chosen.Title,
						Artist:     chosen.Artist,
						SongID:     sid,
						Position:   chosen.Position,
						Timestamp:  chosen.Timestamp,
						Latency:    chosen.Latency,
						Offset:     off,
						Source:     chosen.Source,
						Lyrics:     lrc,
						RomanMap:   romMap,
					})
					continue
				}

				// Cache miss: emit SEARCHING then fetch in background
				emitUI(w, uiUpdatePayload{
					HasSession: true,
					IsPlaying:  chosen.IsPlaying,
					Title:      chosen.Title,
					Artist:     chosen.Artist,
					SongID:     sid,
					Position:   chosen.Position,
					Timestamp:  chosen.Timestamp,
					Latency:    chosen.Latency,
					Offset:     off,
					Source:     chosen.Source,
					Status:     "SEARCHING",
				})

				go func(st MediaState, myGen uint64, cPath, key, rMode, lMode string) {
					lrc := fetchOnlineLyrics(st.Title, st.Artist, st.Duration, key, false)
					mu.Lock()
					stillSame := fetchGen == myGen && curTitle == st.Title && curArtist == st.Artist
					if stillSame && lrc != "" {
						curRawLrc = lrc
					}
					curSt := latestState
					curOff := DefaultOffset
					if v, ok := offsets[fmt.Sprintf("%s-%s", st.Title, st.Artist)]; ok {
						curOff = v
					}
					if lrc == "" && st.Source == "smtc" {
						smtcNotFoundKey = st.Title + "|" + st.Artist
					}
					mu.Unlock()

					if lrc != "" {
						_ = os.WriteFile(cPath, []byte(lrc), 0644)
						recognizer.SetTrackEnd(st.Title, st.Artist, MaxLrcEndTime(lrc))
					}
					if !stillSame || curSt == nil {
						return
					}
					if lrc == "" {
						if st.Source == "smtc" && lMode == "auto" {
							recognizer.TriggerNow()
						}
						emitUI(w, uiUpdatePayload{
							HasSession: true,
							IsPlaying:  curSt.IsPlaying,
							Title:      st.Title,
							Artist:     st.Artist,
							SongID:     fmt.Sprintf("%s-%s", st.Title, st.Artist),
							Position:   curSt.Position,
							Timestamp:  curSt.Timestamp,
							Latency:    curSt.Latency,
							Offset:     curOff,
							Source:     curSt.Source,
							Status:     "NOT_FOUND",
						})
						return
					}

					var romMap map[string]string
					if rMode != "off" && DetectNonLatinLang(lrc) != "" {
						romMap = LoadRomanCache(cacheDir, st.Title, st.Artist)
						if romMap == nil {
							go fetchRomanBg(w, &mu, &curTitle, &curArtist, &latestState, &offsets, cacheDir, st.Title, st.Artist, lrc)
						}
					}

					emitUI(w, uiUpdatePayload{
						HasSession: true,
						IsPlaying:  curSt.IsPlaying,
						Title:      st.Title,
						Artist:     st.Artist,
						SongID:     fmt.Sprintf("%s-%s", st.Title, st.Artist),
						Position:   curSt.Position,
						Timestamp:  curSt.Timestamp,
						Latency:    curSt.Latency,
						Offset:     curOff,
						Source:     curSt.Source,
						Lyrics:     lrc,
						RomanMap:   romMap,
					})
				}(*chosen, gen, cachePath, apiKey, romMode, listenMode)
			}
		}
	}()

	w.Run()
	shutdown()
}

func openExternalURL(rawURL string) {
	u := strings.TrimSpace(rawURL)
	if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		return
	}
	verb, _ := syscall.UTF16PtrFromString("open")
	target, _ := syscall.UTF16PtrFromString(u)
	_, _, _ = procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(target)), 0, 0, 1)
}

func emitUI(w *WebWindow, p uiUpdatePayload) {
	b, err := json.Marshal(p)
	if err != nil {
		return
	}
	js := "window.__onMediaUpdate && window.__onMediaUpdate(" + string(b) + ");"
	w.Dispatch(func() {
		w.Eval(js)
	})
}

func tagLyricsSource(lrc, source string) string {
	if strings.TrimSpace(lrc) == "" || source == "" {
		return lrc
	}
	lines := strings.SplitN(lrc, "\n", 6)
	limit := len(lines)
	if limit > 5 {
		limit = 5
	}
	for i := 0; i < limit; i++ {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lines[i])), "[by:") {
			return lrc
		}
	}
	return fmt.Sprintf("[by:%s]\n%s", source, lrc)
}

func fetchLyricsCore(title, artist string, duration int, apiKey string, wordOnly bool) (string, string) {
	var lineFallback string
	if lp, isWord := FetchLyricsPlus(title, artist, duration); lp != "" {
		lp = tagLyricsSource(lp, "LyricsPlus")
		if isWord || HasWordTags(lp) {
			return lp, ""
		}
		lineFallback = lp
	}
	if bl := FetchBetterLyrics(title, artist, apiKey); bl != "" {
		bl = tagLyricsSource(bl, "BetterLyrics")
		if HasWordTags(bl) {
			return bl, ""
		}
		if lineFallback == "" {
			lineFallback = bl
		}
	}
	if wordOnly {
		return "", ""
	}
	if lineFallback != "" {
		return "", lineFallback
	}
	return "", tagLyricsSource(FetchLrclib(title, artist, duration), "LRCLIB")
}

func fetchOnlineLyrics(title, artist string, duration int, apiKey string, wordOnly bool) string {
	cTitle, cArtist := CleanTrackMetadata(title, artist)
	if wLrc, lLrc := fetchLyricsCore(cTitle, cArtist, duration, apiKey, wordOnly); wLrc != "" {
		return wLrc
	} else if !wordOnly && lLrc != "" {
		return lLrc
	}

	if parsedLeft, parsedRight, ok := SplitArtistTitle(cTitle); ok {
		if cArtist != "" {
			if wLrc, lLrc := fetchLyricsCore(parsedLeft, cArtist, duration, apiKey, wordOnly); wLrc != "" {
				return wLrc
			} else if !wordOnly && lLrc != "" {
				return lLrc
			}
			if wLrc, lLrc := fetchLyricsCore(parsedRight, cArtist, duration, apiKey, wordOnly); wLrc != "" {
				return wLrc
			} else if !wordOnly && lLrc != "" {
				return lLrc
			}
		}
		if wLrc, lLrc := fetchLyricsCore(parsedRight, parsedLeft, duration, apiKey, wordOnly); wLrc != "" {
			return wLrc
		} else if !wordOnly && lLrc != "" {
			return lLrc
		}
	}
	if cArtist != "" {
		if wLrc, lLrc := fetchLyricsCore(cArtist, cTitle, duration, apiKey, wordOnly); wLrc != "" {
			return wLrc
		} else if !wordOnly && lLrc != "" {
			return lLrc
		}
	}
	return ""
}

func fetchRomanBg(
	w *WebWindow,
	mu *sync.Mutex, curTitle, curArtist *string,
	latestState **MediaState, offsets *map[string]float64,
	cacheDir, title, artist, lrc string,
) {
	romMap := FetchRomanizationMap(lrc)
	if len(romMap) == 0 {
		return
	}
	SaveRomanCache(cacheDir, title, artist, romMap)
	mu.Lock()
	same := *curTitle == title && *curArtist == artist
	st := *latestState
	off := DefaultOffset
	if v, ok := (*offsets)[fmt.Sprintf("%s-%s", title, artist)]; ok {
		off = v
	}
	mu.Unlock()
	if same && st != nil {
		emitUI(w, uiUpdatePayload{
			HasSession:  true,
			IsPlaying:   st.IsPlaying,
			Title:       title,
			Artist:      artist,
			SongID:      fmt.Sprintf("%s-%s", title, artist),
			Position:    st.Position,
			Timestamp:   st.Timestamp,
			Latency:     st.Latency,
			Offset:      off,
			Source:      st.Source,
			RomanUpdate: true,
			RomanMap:    romMap,
		})
	}
}

func upgradeCachedBg(
	w *WebWindow,
	mu *sync.Mutex, curTitle, curArtist, curRawLrc *string,
	latestState **MediaState, offsets *map[string]float64,
	cacheDir, cachePath, title, artist string, duration int, apiKey, romMode string,
) {
	upgraded := fetchOnlineLyrics(title, artist, duration, apiKey, true)
	if upgraded == "" || !HasWordTags(upgraded) {
		return
	}
	_ = os.WriteFile(cachePath, []byte(upgraded), 0644)

	var romMap map[string]string
	if romMode != "off" && DetectNonLatinLang(upgraded) != "" {
		romMap = LoadRomanCache(cacheDir, title, artist)
		missing := romMap == nil
		if !missing {
			for _, ln := range ExtractPlainLinesFromLRC(upgraded) {
				if _, ok := romMap[ln]; !ok {
					missing = true
					break
				}
			}
		}
		if missing {
			go fetchRomanBg(w, mu, curTitle, curArtist, latestState, offsets, cacheDir, title, artist, upgraded)
		}
	}

	mu.Lock()
	same := *curTitle == title && *curArtist == artist
	if same {
		*curRawLrc = upgraded
	}
	st := *latestState
	off := DefaultOffset
	if v, ok := (*offsets)[fmt.Sprintf("%s-%s", title, artist)]; ok {
		off = v
	}
	mu.Unlock()
	if same && st != nil {
		emitUI(w, uiUpdatePayload{
			HasSession:    true,
			IsPlaying:     st.IsPlaying,
			Title:         title,
			Artist:        artist,
			SongID:        fmt.Sprintf("%s-%s", title, artist),
			Position:      st.Position,
			Timestamp:     st.Timestamp,
			Latency:       st.Latency,
			Offset:        off,
			Source:        st.Source,
			Lyrics:        upgraded,
			LyricsUpgrade: true,
			RomanMap:      romMap,
		})
	}
}

func loadKaraokeChecked(cacheDir string) map[string]bool {
	m := make(map[string]bool)
	raw, err := os.ReadFile(filepath.Join(cacheDir, ".karaoke_checked.json"))
	if err != nil {
		return m
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		for _, k := range list {
			m[k] = true
		}
	}
	return m
}

func saveKaraokeChecked(cacheDir string, m map[string]bool) {
	list := make([]string, 0, len(m))
	for k := range m {
		list = append(list, k)
	}
	if b, err := json.MarshalIndent(list, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(cacheDir, ".karaoke_checked.json"), b, 0644)
	}
}
