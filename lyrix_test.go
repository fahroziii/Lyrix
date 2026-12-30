package main

import (
	"encoding/binary"
	"hash/crc32"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unsafe"
)

func TestResonaReaderLiveOrSynthetic(t *testing.T) {
	rr := NewResonaReader()
	if st := rr.Poll(); st != nil {
		if st.Source != "resona" || st.Latency != 0.0 || st.Title == "" {
			t.Fatalf("unexpected live resona state: %+v", st)
		}
		t.Logf("Live Resona: %s - %s (pos=%.1fs, playing=%v)", st.Artist, st.Title, st.Position, st.IsPlaying)
	}

	// Synthetic JSON test
	tmp := filepath.Join(t.TempDir(), "player.json")
	data := `{"queue":[{"id":"abc","title":"Yakin","artists":"Radja","durationMs":322000}],"index":0,"positionMs":48000}`
	if err := os.WriteFile(tmp, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
	syn := &ResonaReader{PlayerFile: tmp, SkipProcCheck: true}
	st := syn.Poll()
	if st == nil || st.Title != "Yakin" || st.Artist != "Radja" || st.Position != 48.0 || !st.IsPlaying {
		t.Fatalf("synthetic ResonaReader failed: %+v", st)
	}
}

func TestResonaNotifyPlayPause(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "player.json")
	writeAt := func(posMs int, mt time.Time) {
		data := `{"queue":[{"id":"abc","title":"Terbang","artists":"Gigi","durationMs":179000}],"index":0,"positionMs":` + itoaInt(posMs) + `}`
		if err := os.WriteFile(tmp, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(tmp, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	writeAt(66000, now)
	rr := &ResonaReader{PlayerFile: tmp, SkipProcCheck: true}
	st := rr.Poll()
	if st == nil || !st.IsPlaying {
		t.Fatalf("expected initial playing=true, got %+v", st)
	}

	rr.NotifyPlayPause()
	st = rr.Poll()
	if st == nil || st.IsPlaying {
		t.Fatalf("expected immediate playing=false after NotifyPlayPause, got %+v", st)
	}

	// Simulate final paused flush within 1.5s updating positionMs
	writeAt(66500, now.Add(1*time.Second))
	st = rr.Poll()
	if st == nil || st.IsPlaying {
		t.Fatalf("expected paused state to hold across final flush, got %+v", st)
	}
	if math.Abs(st.Position-66.5) > 0.05 {
		t.Fatalf("expected updated position ~66.5s, got %.2f", st.Position)
	}

	rr.NotifyPlayPause()
	st = rr.Poll()
	if st == nil || !st.IsPlaying {
		t.Fatalf("expected immediate playing=true on second NotifyPlayPause, got %+v", st)
	}
}

func itoaInt(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestSMTCInit(t *testing.T) {
	c := NewSMTCClient()
	defer c.Close()
	st := c.Poll()
	t.Logf("SMTC poll result: %+v", st)
}

func TestLyricsPlusAndBetterLyrics(t *testing.T) {
	elrc, isWord := FetchLyricsPlus("Mawar Hitam", "Tipe-X", 0)
	if !isWord || elrc == "" {
		t.Fatalf("expected word-synced ELRC for Mawar Hitam, got isWord=%v len=%d", isWord, len(elrc))
	}
	first := strings.Split(elrc, "\n")[0]
	if !regexp.MustCompile(`^\[[0-9]{2}:[0-9]{2}\.[0-9]{2}\]\s+<[0-9]{2}:[0-9]{2}\.[0-9]{2}>`).MatchString(first) ||
		!regexp.MustCompile(`<[0-9]{2}:[0-9]{2}\.[0-9]{2}>$`).MatchString(first) {
		t.Fatalf("unexpected ELRC line format: %q", first)
	}
	t.Logf("LyricsPlus Mawar Hitam line0: %s", first)

	elrc2, isWord2 := FetchLyricsPlus("Cinta Ini Membunuhku", "D'MASIV", 244)
	if !isWord2 || !HasWordTags(elrc2) {
		t.Fatalf("expected word-synced ELRC for D'MASIV - Cinta Ini Membunuhku, got isWord=%v len=%d", isWord2, len(elrc2))
	}
	t.Logf("LyricsPlus Cinta Ini Membunuhku line1: %s", strings.Split(elrc2, "\n")[1])

	bl := FetchBetterLyrics("Yellow", "Coldplay", "")
	if bl == "" || !HasWordTags(bl) {
		t.Fatalf("expected BetterLyrics ELRC for Coldplay - Yellow, got len=%d", len(bl))
	}
	t.Logf("BetterLyrics Yellow line0: %s", strings.Split(bl, "\n")[0])

	lr := FetchLrclib("Yakin", "Radja", 322)
	if lr == "" || !strings.Contains(lr, "[00:") {
		t.Fatalf("expected LRCLIB synced lyrics for Radja - Yakin, got len=%d", len(lr))
	}
	t.Logf("LRCLIB Yakin len=%d", len(lr))
}

func TestRomanization(t *testing.T) {
	if DetectNonLatinLang("Coba hadapi semua ini sendiri") != "" {
		t.Fatal("expected empty lang for Latin text")
	}
	if DetectNonLatinLang("踏み込むぜアクセル") != "ja" {
		t.Fatal("expected 'ja'")
	}
	if DetectNonLatinLang("다라라라라라리") != "ko" {
		t.Fatal("expected 'ko'")
	}

	if got := RomanizeHangul("다라라라라라리"); got != "darararararari" {
		t.Fatalf("RomanizeHangul got %q, want darararararari", got)
	}
	if got := RomanizeHangul("사랑해"); got != "saranghae" {
		t.Fatalf("RomanizeHangul got %q, want saranghae", got)
	}
	if got := RomanizeKana("アクセル"); got != "akuseru" {
		t.Fatalf("RomanizeKana got %q, want akuseru", got)
	}
	if got := RomanizeKana("そうだよ"); got != "soudayo" {
		t.Fatalf("RomanizeKana got %q, want soudayo", got)
	}
	if got := RomanizeKana("ぎゅっと"); got != "gyutto" {
		t.Fatalf("RomanizeKana got %q, want gyutto", got)
	}

	jaLrc, _ := FetchLyricsPlus("遥か彼方", "ASIAN KUNG-FU GENERATION", 0)
	if jaLrc == "" {
		t.Fatal("failed to fetch Japanese lyrics")
	}
	jaRom := FetchRomanizationMap(jaLrc)
	if len(jaRom) < 5 {
		t.Fatalf("expected Japanese romanization map >= 5 entries, got %d", len(jaRom))
	}
	t.Logf("JP romanized %d lines", len(jaRom))

	koLrc, _ := FetchLyricsPlus("DARARI", "TREASURE", 0)
	if koLrc == "" {
		t.Fatal("failed to fetch Korean lyrics")
	}
	koRom := FetchRomanizationMap(koLrc)
	if len(koRom) < 5 {
		t.Fatalf("expected Korean romanization map >= 5 entries, got %d", len(koRom))
	}
	t.Logf("KR romanized %d lines", len(koRom))
}

func TestTaskbarStructSizeAndHICON(t *testing.T) {
	if sz := unsafe.Sizeof(ThumbButton{}); sz != 552 {
		t.Fatalf("expected ThumbButton size 552, got %d", sz)
	}
	if sz2 := unsafe.Sizeof(openFileNameW{}); sz2 != 152 {
		t.Fatalf("expected openFileNameW size 152, got %d", sz2)
	}
	h := CreateHICONFromSVGKind("play", "#e2832b")
	if h == 0 {
		t.Fatal("CreateHICONFromSVGKind returned 0")
	}
	procDestroyIcon.Call(h)
}

func TestCleanTrackMetadataAndWebYouTube(t *testing.T) {
	t1, a1 := CleanTrackMetadata("Cinta Ini Membunuhku", "D'MASIV - Topic")
	if t1 != "Cinta Ini Membunuhku" || a1 != "D'MASIV" {
		t.Fatalf("Topic clean failed: title=%q artist=%q", t1, a1)
	}
	t2, a2 := CleanTrackMetadata("Hati-Hati di Jalan", "Tulus • Manusia • 2022")
	if t2 != "Hati-Hati di Jalan" || a2 != "Tulus" {
		t.Fatalf("Bullet clean failed: title=%q artist=%q", t2, a2)
	}
	t3, a3 := CleanTrackMetadata("NOAH - Separuh Aku (Official Music Video) [HD]", "Musica Studio's")
	if t3 != "NOAH - Separuh Aku" || a3 != "Musica Studio's" {
		t.Fatalf("Video noise clean failed: title=%q artist=%q", t3, a3)
	}
	pa, ps, ok := SplitArtistTitle(t3)
	if !ok || pa != "NOAH" || ps != "Separuh Aku" {
		t.Fatalf("SplitArtistTitle failed: artist=%q song=%q ok=%v", pa, ps, ok)
	}
	lrc := fetchOnlineLyrics("NOAH - Separuh Aku (Official Music Video)", "Musica Studio's", 0, "", false)
	if lrc == "" {
		t.Fatalf("expected lyrics for cleaned YouTube web title")
	}
	t.Logf("YouTube web cleaned match len=%d hasWord=%v", len(lrc), HasWordTags(lrc))
}

func TestShazamSignatureFormat(t *testing.T) {
	// Generate 4.5s multi-tone synthetic signal covering all 4 Shazam bands (350, 880, 2100, 4100 Hz)
	n := targetSampleRate * 45 / 10
	samples := make([]int16, n)
	freqs := []float64{350, 880, 2100, 4100}
	for i := 0; i < n; i++ {
		sec := float64(i) / float64(targetSampleRate)
		var v float64
		for k, f := range freqs {
			amp := 0.22 * (0.6 + 0.4*math.Sin(2*math.Pi*2.0*sec+float64(k)))
			v += amp * math.Sin(2*math.Pi*f*sec)
		}
		samples[i] = int16(v * 30000.0)
	}

	gen := NewShazamSignatureGenerator()
	gen.Feed(samples, 4.5, 255)
	if gen.PeakCount() < 10 {
		t.Fatalf("expected >= 10 peaks from multi-tone signal, got %d", gen.PeakCount())
	}
	bin := gen.EncodeBinary()
	if len(bin) <= 56 {
		t.Fatalf("unexpected short signature binary: %d", len(bin))
	}
	if m1 := binary.LittleEndian.Uint32(bin[0:4]); m1 != 0xCAFE2580 {
		t.Fatalf("bad magic1: 0x%08x", m1)
	}
	if m2 := binary.LittleEndian.Uint32(bin[12:16]); m2 != 0x94119C00 {
		t.Fatalf("bad magic2: 0x%08x", m2)
	}
	gotCrc := binary.LittleEndian.Uint32(bin[4:8])
	wantCrc := crc32.ChecksumIEEE(bin[8:])
	if gotCrc != wantCrc {
		t.Fatalf("CRC32 mismatch: got 0x%08x want 0x%08x", gotCrc, wantCrc)
	}
	uri := gen.EncodeURI()
	if !strings.HasPrefix(uri, shazamDataURIPrefix) {
		t.Fatalf("missing data URI prefix")
	}

	// Verify Shazam server accepts the signature cleanly (returns HTTP 200 JSON)
	_, err := RecognizeShazam(uri, gen.DurationMs())
	if err != nil {
		t.Fatalf("RecognizeShazam failed: %v", err)
	}
	t.Logf("Shazam signature OK: peaks=%d binLen=%d", gen.PeakCount(), len(bin))
}

func TestWASAPILoopbackInit(t *testing.T) {
	if err := ProbeWASAPILoopback(); err != nil {
		t.Fatalf("ProbeWASAPILoopback failed: %v", err)
	}
	ac := NewAudioCapture()
	defer ac.Close()
	time.Sleep(350 * time.Millisecond)
	ac.mu.Lock()
	written := ac.totalWritten
	ac.mu.Unlock()
	if written == 0 {
		t.Fatalf("expected Process/Endpoint Loopback to produce >0 samples after 350ms, got 0")
	}
	t.Logf("WASAPI Loopback OK: totalWritten=%d (16kHz mono samples)", written)
}

func TestYTChaptersParsingAndLive(t *testing.T) {
	desc := strings.Join([]string{
		"Playlist Hits Indonesia",
		"00:00:00 01. Terbelah Jadi Dua - Gloria Jessica, Ade Govinda",
		"00:04:16 02. Tanpa Batas Waktu - Ade Govinda Feat. Fadly",
		"00:08:34 03. Kekasih Bayangan - Cakra Khan",
		"https://example.com/ignored 09:00",
	}, "\n")
	raw := parseTimestampsFromDescription(desc)
	chs := finalizeChapters(raw, 780)
	if len(chs) != 3 {
		t.Fatalf("expected 3 parsed chapters, got %d: %+v", len(chs), chs)
	}
	active, rel := ActiveChapter(chs, 260.0)
	if active == nil {
		t.Fatalf("expected active chapter at 260s")
	}
	if active.Title != "Tanpa Batas Waktu" || active.Artist != "Ade Govinda Feat. Fadly" {
		t.Fatalf("unexpected active chapter: %+v", active)
	}
	if math.Abs(rel-4.0) > 0.01 {
		t.Fatalf("expected relPos=4.0, got %.2f", rel)
	}

	nestedLenJSON := `{"lengthText":{"accessibility":{"accessibilityData":{"label":"1 hour, 48 minutes, 33 seconds"}},"simpleText":"1:48:33"}}`
	if m := ytLengthTextRe.FindStringSubmatch(nestedLenJSON); m == nil || m[1] != "1:48:33" {
		t.Fatalf("ytLengthTextRe failed nested JSON match: %v", m)
	}

	client := &http.Client{Timeout: 10 * time.Second}
	live := fetchYouTubeChaptersForVideoID(client, "pjZfqRvs51k", 0)
	if len(live) < 10 {
		t.Fatalf("expected >=10 live chapters from pjZfqRvs51k, got %d", len(live))
	}
	t.Logf("Live YouTube chapters OK: count=%d first=%q (%q) start=%.0fs end=%.0fs", len(live), live[0].Title, live[0].Artist, live[0].StartSec, live[0].EndSec)
}

func TestAudioCaptureGapResetAndSeek(t *testing.T) {
	ac := &AudioCapture{
		ring:   make([]int16, ringCap),
		stopCh: make(chan struct{}),
	}
	chunk := make([]int16, 1600) // 0.1s at 16kHz
	t0 := time.Unix(1700000000, 0)
	ac.pushMono16k(chunk, 0.2, t0)
	ac.pushMono16k(chunk, 0.2, t0.Add(100*time.Millisecond))
	ac.mu.Lock()
	beforeGap := ac.totalWritten
	ac.mu.Unlock()
	if beforeGap != 3200 {
		t.Fatalf("expected 3200 samples before gap, got %d", beforeGap)
	}

	// Simulate >0.35s pause/seek/buffer gap
	ac.pushMono16k(chunk, 0.2, t0.Add(1200*time.Millisecond))
	ac.mu.Lock()
	afterGap := ac.totalWritten
	ac.mu.Unlock()
	if afterGap != int64(len(chunk)) {
		t.Fatalf("expected buffer reset to %d samples after gap, got %d", len(chunk), afterGap)
	}

	ac.ResetBuffer()
	ac.mu.Lock()
	afterReset := ac.totalWritten
	ac.mu.Unlock()
	if afterReset != 0 {
		t.Fatalf("expected 0 samples after ResetBuffer, got %d", afterReset)
	}
}

func TestUnsyncedRejectedAndDualScriptLRCLIB(t *testing.T) {
	staticLrc := "[by:LyricsPlus]\n[00:00.00] Line 1\n[00:00.00] Line 2\n[00:00.00] Line 3"
	if HasValidTimestamps(staticLrc) {
		t.Fatalf("expected static [00:00.00] lyrics to be rejected")
	}
	syncedLrc := "[00:01.07] Line 1\n[00:05.06] Line 2\n[00:09.03] Line 3"
	if !HasValidTimestamps(syncedLrc) {
		t.Fatalf("expected synced lyrics to be accepted")
	}

	filter := openFileNameFilterUTF16()
	if len(filter) < 4 || filter[len(filter)-1] != 0 || filter[len(filter)-2] != 0 {
		t.Fatalf("expected double-NUL terminated UTF-16 filter, got tail=%v", filter[len(filter)-2:])
	}

	lrc := fetchOnlineLyrics("悲しみをやさしさに - Kanashimi wo Yasashisani ni", "Little By Little", 0, "", false)
	if !HasValidTimestamps(lrc) {
		t.Fatalf("expected valid synced lyrics for dual-script JP song, got len=%d", len(lrc))
	}
	t.Logf("Dual-script JP synced match OK: len=%d", len(lrc))
}

func TestUpdaterSemverAndLiveCheck(t *testing.T) {
	if compareSemver("1.0.1", "1.0.0") != 1 {
		t.Fatalf("expected 1.0.1 > 1.0.0")
	}
	if compareSemver("v1.0.0", "1.0.0") != 0 {
		t.Fatalf("expected v1.0.0 == 1.0.0")
	}
	if compareSemver("1.0.0", "1.0.1") != -1 {
		t.Fatalf("expected 1.0.0 < 1.0.1")
	}
	if compareSemver("1.10.0", "1.2.0") != 1 {
		t.Fatalf("expected 1.10.0 > 1.2.0")
	}

	info := CheckForUpdate()
	if strings.Contains(info.Error, "403") {
		t.Skipf("GitHub API rate-limited: %s", info.Error)
	}
	if info.Error != "" {
		t.Fatalf("CheckForUpdate error: %s", info.Error)
	}
	if info.LatestVersion == "" {
		t.Fatalf("expected non-empty latest version")
	}
	t.Logf("Updater live check OK: current=%s latest=%s hasUpdate=%v asset=%s", info.CurrentVersion, info.LatestVersion, info.HasUpdate, info.AssetName)
}

func TestFetchLrclibCandidates(t *testing.T) {
	cands := FetchLrclibCandidates("Kanashimi wo Yasashisani ni", "Little By Little")
	if len(cands) < 2 {
		t.Fatalf("expected >=2 synced LRCLIB candidates, got %d", len(cands))
	}
	for i, c := range cands {
		if !HasValidTimestamps(c) {
			t.Fatalf("candidate %d failed HasValidTimestamps", i)
		}
	}
	t.Logf("LRCLIB candidates OK: count=%d", len(cands))
}

func TestSettingsSolidBgDefaultAndSave(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"font_family":"Segoe UI","font_size":12}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(legacy), 0644); err != nil {
		t.Fatal(err)
	}
	s := LoadSettings(dir)
	if s.SolidBg {
		t.Fatalf("expected legacy settings.json to default SolidBg=false")
	}
	if s.LineGap != 2 {
		t.Fatalf("expected legacy settings.json to default LineGap=2, got %d", s.LineGap)
	}
	s.SolidBg = true
	s.LineGap = 0
	SaveSettings(dir, s)
	reloaded := LoadSettings(dir)
	if !reloaded.SolidBg {
		t.Fatalf("expected reloaded settings.json to persist SolidBg=true")
	}
	if reloaded.LineGap != 0 {
		t.Fatalf("expected reloaded settings.json to persist LineGap=0, got %d", reloaded.LineGap)
	}
}

func TestResizeHitTest(t *testing.T) {
	cases := map[string]uintptr{
		"w":       htLeft,
		"e":       htRight,
		"n":       htTop,
		"nw":      htTopLeft,
		"ne":      htTopRight,
		"s":       htBottom,
		"sw":      htBottomLeft,
		"se":      htBottomRight,
		"unknown": htBottomRight,
	}
	for edge, want := range cases {
		if got := resizeHitTest(edge); got != want {
			t.Errorf("resizeHitTest(%q) = %d, want %d", edge, got, want)
		}
	}
}
