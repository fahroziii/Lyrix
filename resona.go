package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

type MediaState struct {
	HasSession bool    `json:"has_session"`
	IsPlaying  bool    `json:"is_playing"`
	Title      string  `json:"title"`
	Artist     string  `json:"artist"`
	Duration   int     `json:"duration"`
	Position   float64 `json:"position"`
	Timestamp  float64 `json:"timestamp"`
	Source     string  `json:"source"`
	Latency    float64 `json:"latency"`
}

var (
	modKernel32              = syscall.NewLazyDLL("kernel32.dll")
	modUser32Res             = syscall.NewLazyDLL("user32.dll")
	procCreateToolhelp32Snap = modKernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32FirstW      = modKernel32.NewProc("Process32FirstW")
	procProcess32NextW       = modKernel32.NewProc("Process32NextW")
	procCloseHandle          = modKernel32.NewProc("CloseHandle")
	procKeybdEvent           = modUser32Res.NewProc("keybd_event")
)

type processEntry32W struct {
	Size            uint32
	CntUsage        uint32
	ProcessID       uint32
	DefaultHeapID   uintptr
	ModuleID        uint32
	CntThreads      uint32
	ParentProcessID uint32
	PriClassBase    int32
	Flags           uint32
	ExeFile         [260]uint16
}

func isProcessRunning(exeName string) bool {
	const th32csSnapProcess = 0x00000002
	snap, _, _ := procCreateToolhelp32Snap.Call(th32csSnapProcess, 0)
	if snap == 0 || snap == ^uintptr(0) {
		return false
	}
	defer procCloseHandle.Call(snap)

	var entry processEntry32W
	entry.Size = uint32(unsafe.Sizeof(entry))
	ret, _, _ := procProcess32FirstW.Call(snap, uintptr(unsafe.Pointer(&entry)))
	for ret != 0 {
		name := syscall.UTF16ToString(entry.ExeFile[:])
		if strings.EqualFold(name, exeName) {
			return true
		}
		ret, _, _ = procProcess32NextW.Call(snap, uintptr(unsafe.Pointer(&entry)))
	}
	return false
}

func SendMediaKey(cmd string) {
	var vk uintptr
	switch cmd {
	case "pp":
		vk = 0xB3 // VK_MEDIA_PLAY_PAUSE
	case "n":
		vk = 0xB0 // VK_MEDIA_NEXT_TRACK
	case "p":
		vk = 0xB1 // VK_MEDIA_PREV_TRACK
	default:
		return
	}
	_, _, _ = procKeybdEvent.Call(vk, 0, 0, 0)
	_, _, _ = procKeybdEvent.Call(vk, 0, 2, 0)
}

type resonaTrack struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Artists    string `json:"artists"`
	DurationMs int64  `json:"durationMs"`
}

type resonaPlayerJSON struct {
	Queue      []resonaTrack `json:"queue"`
	Index      int           `json:"index"`
	PositionMs int64         `json:"positionMs"`
}

type ResonaReader struct {
	mu              sync.Mutex
	PlayerFile      string
	SkipProcCheck   bool
	lastProcCheck   time.Time
	isRunning       bool
	lastMtime       time.Time
	lastTrackKey    string
	lastPosMs       int64
	lastAdvanceTime time.Time
	anchorPos       float64
	anchorTs        float64
	forcePaused     bool
	pauseCmdAt      time.Time
	cachedTrack     *resonaTrack
}

func NewResonaReader() *ResonaReader {
	localApp := os.Getenv("LOCALAPPDATA")
	var pf string
	if localApp != "" {
		pf = filepath.Join(localApp, "Resona Data", "player.json")
	}
	return &ResonaReader{PlayerFile: pf}
}

func (r *ResonaReader) reset() {
	r.lastMtime = time.Time{}
	r.lastTrackKey = ""
	r.lastPosMs = -1
	r.lastAdvanceTime = time.Time{}
	r.anchorPos = 0
	r.anchorTs = 0
	r.forcePaused = false
	r.pauseCmdAt = time.Time{}
	r.cachedTrack = nil
}

func (r *ResonaReader) NotifyPlayPause() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cachedTrack == nil {
		return
	}
	now := time.Now()
	nowSec := float64(now.UnixNano()) / 1e9
	playing := !r.forcePaused && !r.lastAdvanceTime.IsZero() && now.Sub(r.lastAdvanceTime).Seconds() <= 6.8
	if playing {
		if r.anchorTs > 0 && nowSec > r.anchorTs {
			r.anchorPos += nowSec - r.anchorTs
		}
		r.anchorTs = nowSec
		r.forcePaused = true
		r.pauseCmdAt = now
		r.lastAdvanceTime = time.Time{}
	} else {
		r.forcePaused = false
		r.pauseCmdAt = time.Time{}
		r.lastAdvanceTime = now
		r.anchorTs = nowSec
	}
}

func (r *ResonaReader) Poll() *MediaState {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.PlayerFile == "" {
		return nil
	}
	now := time.Now()
	if r.SkipProcCheck {
		r.isRunning = true
	} else if now.Sub(r.lastProcCheck) >= 2*time.Second {
		r.isRunning = isProcessRunning("Resona.exe")
		r.lastProcCheck = now
	}
	if !r.isRunning {
		r.reset()
		return nil
	}

	st, err := os.Stat(r.PlayerFile)
	if err != nil {
		r.reset()
		return nil
	}

	mtime := st.ModTime()
	if !mtime.Equal(r.lastMtime) {
		raw, err := os.ReadFile(r.PlayerFile)
		if err == nil {
			var d resonaPlayerJSON
			if json.Unmarshal(raw, &d) == nil {
				if d.Index >= 0 && d.Index < len(d.Queue) {
					tr := d.Queue[d.Index]
					tr.Title = strings.TrimSpace(tr.Title)
					tr.Artists = strings.TrimSpace(tr.Artists)
					trackKey := fmt.Sprintf("%s|%s|%s", tr.ID, tr.Title, tr.Artists)
					if trackKey != r.lastTrackKey || d.PositionMs != r.lastPosMs {
						if r.forcePaused && trackKey == r.lastTrackKey && now.Sub(r.pauseCmdAt) < 1500*time.Millisecond {
							r.anchorPos = float64(d.PositionMs) / 1000.0
							r.anchorTs = float64(now.UnixNano()) / 1e9
							r.lastPosMs = d.PositionMs
							r.forcePaused = true
							r.lastAdvanceTime = time.Time{}
						} else {
							r.forcePaused = false
							r.lastAdvanceTime = mtime
							r.anchorPos = float64(d.PositionMs) / 1000.0
							r.anchorTs = float64(mtime.UnixNano()) / 1e9
							r.lastTrackKey = trackKey
							r.lastPosMs = d.PositionMs
						}
					}
					r.cachedTrack = &tr
				} else {
					r.cachedTrack = nil
				}
				r.lastMtime = mtime
			}
		}
	}

	if r.cachedTrack == nil || r.cachedTrack.Title == "" {
		return nil
	}

	isPlaying := !r.forcePaused && !r.lastAdvanceTime.IsZero() && now.Sub(r.lastAdvanceTime).Seconds() <= 6.8
	ts := float64(now.UnixNano()) / 1e9
	if isPlaying {
		ts = r.anchorTs
	}

	return &MediaState{
		HasSession: true,
		IsPlaying:  isPlaying,
		Title:      r.cachedTrack.Title,
		Artist:     r.cachedTrack.Artists,
		Duration:   int(r.cachedTrack.DurationMs / 1000),
		Position:   r.anchorPos,
		Timestamp:  ts,
		Source:     "resona",
		Latency:    0.0,
	}
}
