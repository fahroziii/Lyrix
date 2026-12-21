package main

import (
	"math"
	"sync"
	"time"
)

const (
	listenCaptureWindow    = 5000 * time.Millisecond
	listenCaptureWide      = 7500 * time.Millisecond
	listenReverifyInterval = 18 * time.Second
	listenMinCooldown      = 5 * time.Second
)

type AudioRecognizer struct {
	mu             sync.Mutex
	cap            *AudioCapture
	captureWanted  bool
	scanning       bool
	seekGen        uint64
	hasMatch       bool
	title          string
	artist         string
	anchorPos      float64
	anchorTs       float64
	paused         bool
	trackEnd       float64
	lastScanAt     time.Time
	lastSuccessAt  time.Time
	backoffUntil   time.Time
	forceRequested bool
	missStreak     int
}

func NewAudioRecognizer() *AudioRecognizer {
	return &AudioRecognizer{}
}

func (r *AudioRecognizer) Close() {
	r.mu.Lock()
	cap := r.cap
	r.cap = nil
	r.captureWanted = false
	r.mu.Unlock()
	if cap != nil {
		cap.Close()
	}
}

func (r *AudioRecognizer) EnsureCapture(want bool) {
	r.mu.Lock()
	if want == r.captureWanted {
		r.mu.Unlock()
		return
	}
	r.captureWanted = want
	if want {
		if r.cap == nil {
			r.cap = NewAudioCapture()
		}
		r.mu.Unlock()
		return
	}
	cap := r.cap
	r.cap = nil
	r.hasMatch = false
	r.title = ""
	r.artist = ""
	r.scanning = false
	r.mu.Unlock()
	if cap != nil {
		cap.Close()
	}
}

func (r *AudioRecognizer) IsAudioActive() bool {
	r.mu.Lock()
	cap := r.cap
	r.mu.Unlock()
	if cap == nil {
		return false
	}
	return cap.IsAudioActive()
}

func (r *AudioRecognizer) IsAudioBlocked() bool {
	r.mu.Lock()
	cap := r.cap
	r.mu.Unlock()
	if cap == nil {
		return false
	}
	return cap.IsAudioBlocked()
}

func (r *AudioRecognizer) ResetMatch() {
	r.mu.Lock()
	r.hasMatch = false
	r.title = ""
	r.artist = ""
	r.trackEnd = 0
	r.anchorPos = 0
	r.anchorTs = 0
	r.missStreak = 0
	r.mu.Unlock()
}

func (r *AudioRecognizer) NotifySeek() {
	r.mu.Lock()
	r.seekGen++
	r.hasMatch = false
	r.title = ""
	r.artist = ""
	r.trackEnd = 0
	r.anchorPos = 0
	r.anchorTs = 0
	r.missStreak = 0
	r.forceRequested = true
	r.backoffUntil = time.Time{}
	cap := r.cap
	r.mu.Unlock()
	if cap != nil {
		cap.ResetBuffer()
	}
}

func (r *AudioRecognizer) TriggerNow() {
	r.EnsureCapture(true)
	r.mu.Lock()
	r.forceRequested = true
	r.backoffUntil = time.Time{}
	r.mu.Unlock()
}

func (r *AudioRecognizer) SetTrackEnd(title, artist string, endSec float64) {
	r.mu.Lock()
	if r.hasMatch && r.title == title && r.artist == artist {
		r.trackEnd = endSec
	}
	r.mu.Unlock()
}

func (r *AudioRecognizer) Poll(allowListen bool) (*MediaState, bool) {
	r.mu.Lock()
	cap := r.cap
	if cap == nil {
		r.mu.Unlock()
		return nil, false
	}

	now := time.Now()
	nowSec := float64(now.UnixNano()) / 1e9
	audioActive := cap.IsAudioActive()
	trans := cap.ConsumeTransition()

	if r.hasMatch {
		if !audioActive && !r.paused {
			r.anchorPos += math.Max(0, nowSec-r.anchorTs)
			r.anchorTs = nowSec
			r.paused = true
		} else if audioActive && r.paused {
			r.anchorTs = nowSec
			r.paused = false
		}
	}

	curPos := r.anchorPos
	if r.hasMatch && !r.paused {
		curPos += math.Max(0, nowSec-r.anchorTs)
	}

	shouldScan := false
	if allowListen && !r.scanning && audioActive && now.After(r.backoffUntil) {
		switch {
		case r.forceRequested:
			shouldScan = true
		case trans && now.Sub(r.lastScanAt) >= listenMinCooldown:
			shouldScan = true
		case !r.hasMatch && now.Sub(r.lastScanAt) >= listenMinCooldown:
			shouldScan = true
		case r.hasMatch && r.trackEnd > 0 && curPos > r.trackEnd+6.0 && now.Sub(r.lastScanAt) >= listenMinCooldown:
			shouldScan = true
		case r.hasMatch && now.Sub(r.lastSuccessAt) >= listenReverifyInterval && now.Sub(r.lastScanAt) >= listenMinCooldown:
			shouldScan = true
		}
	}

	if shouldScan {
		r.scanning = true
		r.forceRequested = false
		r.lastScanAt = now
		gen := r.seekGen
		go r.scanOnce(cap, gen)
	}

	isScanning := r.scanning
	if !r.hasMatch {
		r.mu.Unlock()
		return nil, isScanning
	}

	st := &MediaState{
		HasSession: true,
		IsPlaying:  !r.paused,
		Title:      r.title,
		Artist:     r.artist,
		Position:   r.anchorPos,
		Timestamp:  r.anchorTs,
		Source:     "audio",
		Latency:    0.0,
	}
	r.mu.Unlock()
	return st, isScanning
}

func (r *AudioRecognizer) scanOnce(cap *AudioCapture, myGen uint64) {
	defer func() {
		r.mu.Lock()
		r.scanning = false
		r.mu.Unlock()
	}()

	// Progressive capture window: 5.0s normally, 7.5s after a miss
	r.mu.Lock()
	win := listenCaptureWindow
	maxSec := win.Seconds()
	if r.missStreak >= 1 {
		win = listenCaptureWide
		maxSec = win.Seconds()
	}
	r.mu.Unlock()

	var (
		samples []int16
		startTs float64
		rms     float64
		ok      bool
	)
	deadline := time.Now().Add(win + 2*time.Second)
	for {
		r.mu.Lock()
		stale := r.seekGen != myGen
		r.mu.Unlock()
		if stale {
			return
		}
		samples, startTs, rms, ok = cap.Snapshot(win)
		if ok || time.Now().After(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !ok {
		samples, startTs, rms, ok = cap.Snapshot(4000 * time.Millisecond)
		maxSec = 4.0
	}
	if !ok || rms < activeRMSThreshold || len(samples) < targetSampleRate*2 {
		return
	}

	gen := NewShazamSignatureGenerator()
	gen.Feed(samples, maxSec, 255)
	if gen.PeakCount() < 12 {
		return
	}
	uri := gen.EncodeURI()
	durMs := gen.DurationMs()

	match, err := RecognizeShazam(uri, durMs)
	now := time.Now()

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.seekGen != myGen {
		return
	}
	if err != nil {
		if err == errShazamRateLimited {
			r.backoffUntil = now.Add(45 * time.Second)
		} else {
			r.backoffUntil = now.Add(10 * time.Second)
		}
		return
	}

	if match == nil {
		r.missStreak++
		if r.missStreak >= 3 {
			r.backoffUntil = now.Add(15 * time.Second)
		}
		return
	}

	r.missStreak = 0
	r.lastSuccessAt = now
	r.hasMatch = true
	if match.Title != r.title || match.Artist != r.artist {
		r.trackEnd = 0
	}
	r.title = match.Title
	r.artist = match.Artist
	r.anchorPos = math.Max(0, match.Offset)
	r.anchorTs = startTs
	r.paused = !cap.IsAudioActive()
	if r.paused {
		nowSec := float64(now.UnixNano()) / 1e9
		r.anchorPos += math.Max(0, nowSec-r.anchorTs)
		r.anchorTs = nowSec
	}
}
