package main

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const ytDesktopUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

type YTChapter struct {
	StartSec float64
	EndSec   float64
	RawTitle string
	Title    string
	Artist   string
}

type ytChapterEntry struct {
	videoID  string
	chapters []YTChapter
}

type YTChapterResolver struct {
	mu       sync.Mutex
	cache    map[string]*ytChapterEntry
	inFlight map[string]bool
	client   *http.Client
}

func NewYTChapterResolver() *YTChapterResolver {
	return &YTChapterResolver{
		cache:    make(map[string]*ytChapterEntry),
		inFlight: make(map[string]bool),
		client:   &http.Client{Timeout: 10 * time.Second},
	}
}

// Lookup returns cached YouTube chapters immediately without blocking.
// On cache miss it starts a background HTTP lookup and returns (nil, false).
func (r *YTChapterResolver) Lookup(title, artist string, duration int) ([]YTChapter, bool) {
	key := fmt.Sprintf("%s|%s|%d", strings.TrimSpace(title), strings.TrimSpace(artist), duration)

	r.mu.Lock()
	if entry, ok := r.cache[key]; ok {
		r.mu.Unlock()
		return entry.chapters, true
	}
	if r.inFlight[key] {
		r.mu.Unlock()
		return nil, false
	}
	r.inFlight[key] = true
	r.mu.Unlock()

	go func() {
		vid, chs := fetchYouTubeChaptersForSMTC(r.client, title, artist, duration)
		r.mu.Lock()
		r.cache[key] = &ytChapterEntry{videoID: vid, chapters: chs}
		delete(r.inFlight, key)
		r.mu.Unlock()
	}()

	return nil, false
}

// ActiveChapter returns the chapter playing at videoPos and the song-relative offset.
func ActiveChapter(chapters []YTChapter, videoPos float64) (*YTChapter, float64) {
	if len(chapters) == 0 {
		return nil, 0
	}
	idx := 0
	for i, ch := range chapters {
		if ch.StartSec <= videoPos+0.25 {
			idx = i
		} else {
			break
		}
	}
	picked := chapters[idx]
	relPos := math.Max(0, videoPos-picked.StartSec)
	return &picked, relPos
}

var (
	ytVideoRendererRe     = regexp.MustCompile(`"videoRenderer":\{"videoId":"([a-zA-Z0-9_-]{11})"`)
	ytLengthTextRe        = regexp.MustCompile(`"lengthText":\{.*?"simpleText":"([0-9:]+)"\}`)
	ytChapterRendererRe   = regexp.MustCompile(`"chapterRenderer":\{"title":\{"simpleText":"((?:\\.|[^"\\])+)"\},"timeRangeStartMillis":(\d+)`)
	ytMacroMarkerRe       = regexp.MustCompile(`"macroMarkersListItemRenderer":\{"title":\{"simpleText":"((?:\\.|[^"\\])+)"\},"timeDescription":\{"simpleText":"([0-9:]+)"\}`)
	ytShortDescRe         = regexp.MustCompile(`"shortDescription":"((?:\\.|[^"\\])*)"`)
	ytLengthSecondsRe     = regexp.MustCompile(`"lengthSeconds":"(\d+)"`)
	ytDescLeadingTimeRe   = regexp.MustCompile(`^\s*(?:(?:#?\d{1,2}\s*[\.\)]\s*|\[\d{1,2}\]\s*)?)(\d{1,2}:\d{2}(?::\d{2})?)\s*(?:[-–—:\|]\s*|\s+)(.+?)\s*$`)
	ytDescTrailingTimeRe  = regexp.MustCompile(`^\s*(.+?)\s*(?:[-–—\|]\s*|\s+\(?)\b(\d{1,2}:\d{2}(?::\d{2})?)\)?\s*$`)
	ytTrackPrefixRe       = regexp.MustCompile(`^\s*(?:#?\d{1,2}\s*[\.\)]\s*|\[\d{1,2}\]\s*|\d{1,2}\s*[-–—]\s+)`)
	ytTrailingTimeParenRe = regexp.MustCompile(`\s*[\(\[]\s*\d{1,2}:\d{2}(?::\d{2})?\s*[\)\]]\s*$`)
	ytMultiSepRe          = regexp.MustCompile(`^[\s\-–—:\|\.\)]+|[\s\-–—:\|]+$`)
)

func parseHMSSeconds(s string) (float64, bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) == 2 {
		m, e1 := strconv.Atoi(parts[0])
		sec, e2 := strconv.Atoi(parts[1])
		if e1 != nil || e2 != nil || m < 0 || sec < 0 || sec >= 60 {
			return 0, false
		}
		return float64(m*60 + sec), true
	}
	if len(parts) == 3 {
		h, e1 := strconv.Atoi(parts[0])
		m, e2 := strconv.Atoi(parts[1])
		sec, e3 := strconv.Atoi(parts[2])
		if e1 != nil || e2 != nil || e3 != nil || h < 0 || m < 0 || m >= 60 || sec < 0 || sec >= 60 {
			return 0, false
		}
		return float64(h*3600 + m*60 + sec), true
	}
	return 0, false
}

func ytUnquoteJSONString(s string) string {
	if u, err := strconv.Unquote(`"` + s + `"`); err == nil {
		return u
	}
	return s
}

func ytHTTPGet(client *http.Client, rawURL string) (string, error) {
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", ytDesktopUA)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("youtube HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func searchYouTubeVideoID(client *http.Client, title, artist string, targetDur int) string {
	q := strings.TrimSpace(title + " " + artist)
	if q == "" {
		return ""
	}
	runes := []rune(q)
	if len(runes) > 140 {
		q = string(runes[:140])
	}
	searchURL := "https://www.youtube.com/results?search_query=" + url.QueryEscape(q)
	html, err := ytHTTPGet(client, searchURL)
	if err != nil {
		return ""
	}

	locs := ytVideoRendererRe.FindAllStringSubmatchIndex(html, 20)
	if len(locs) == 0 {
		return ""
	}

	type cand struct {
		id         string
		sec        int
		ownerMatch bool
	}
	artistLower := strings.ToLower(strings.TrimSpace(artist))
	cands := make([]cand, 0, len(locs))
	for _, loc := range locs {
		id := html[loc[2]:loc[3]]
		end := loc[1] + 3500
		if end > len(html) {
			end = len(html)
		}
		chunk := html[loc[1]:end]
		sec := 0
		if m := ytLengthTextRe.FindStringSubmatch(chunk); m != nil {
			if f, ok := parseHMSSeconds(m[1]); ok {
				sec = int(math.Round(f))
			}
		}
		ownerMatch := artistLower != "" && strings.Contains(strings.ToLower(chunk), artistLower)
		cands = append(cands, cand{id: id, sec: sec, ownerMatch: ownerMatch})
	}

	if targetDur > 0 {
		bestID := ""
		bestDiff := math.MaxInt32
		bestScore := math.MaxInt32
		for _, c := range cands {
			if c.sec <= 0 {
				continue
			}
			diff := c.sec - targetDur
			if diff < 0 {
				diff = -diff
			}
			score := diff
			if c.ownerMatch && diff <= 25 {
				score -= 10
			}
			if score < bestScore {
				bestScore = score
				bestDiff = diff
				bestID = c.id
			}
		}
		if bestID != "" && bestDiff <= 25 {
			return bestID
		}
		if bestID != "" && bestDiff <= 120 {
			return bestID
		}
	}

	for _, c := range cands {
		if c.sec >= 480 {
			return c.id
		}
	}
	return cands[0].id
}

func parseChapterTrack(raw string) (title, artist string) {
	s := strings.TrimSpace(raw)
	s = ytTrackPrefixRe.ReplaceAllString(s, "")
	s = ytTrailingTimeParenRe.ReplaceAllString(s, "")
	s = ytMultiSepRe.ReplaceAllString(s, "")
	cleaned, _ := CleanTrackMetadata(s, "")
	cleaned = strings.TrimSpace(ytMultiSepRe.ReplaceAllString(cleaned, ""))
	if cleaned == "" {
		cleaned = strings.TrimSpace(raw)
	}
	if left, right, ok := SplitArtistTitle(cleaned); ok {
		return left, right
	}
	return cleaned, ""
}

func finalizeChapters(raw []YTChapter, videoDur float64) []YTChapter {
	if len(raw) < 2 {
		return nil
	}
	sort.SliceStable(raw, func(i, j int) bool {
		return raw[i].StartSec < raw[j].StartSec
	})
	dedup := make([]YTChapter, 0, len(raw))
	for _, ch := range raw {
		if strings.TrimSpace(ch.RawTitle) == "" {
			continue
		}
		if len(dedup) > 0 && math.Abs(dedup[len(dedup)-1].StartSec-ch.StartSec) < 0.5 {
			continue
		}
		title, artist := parseChapterTrack(ch.RawTitle)
		if title == "" {
			continue
		}
		ch.Title = title
		ch.Artist = artist
		dedup = append(dedup, ch)
	}
	if len(dedup) < 2 {
		return nil
	}
	for i := range dedup {
		if i+1 < len(dedup) {
			dedup[i].EndSec = dedup[i+1].StartSec
		} else if videoDur > dedup[i].StartSec {
			dedup[i].EndSec = videoDur
		}
	}
	return dedup
}

func parseTimestampsFromDescription(desc string) []YTChapter {
	var out []YTChapter
	seen := make(map[int]bool)
	for _, line := range strings.Split(desc, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var tsStr, label string
		if m := ytDescLeadingTimeRe.FindStringSubmatch(line); m != nil {
			tsStr = m[1]
			label = m[2]
		} else if m := ytDescTrailingTimeRe.FindStringSubmatch(line); m != nil {
			label = m[1]
			tsStr = m[2]
		} else {
			continue
		}
		sec, ok := parseHMSSeconds(tsStr)
		if !ok {
			continue
		}
		label = strings.TrimSpace(ytMultiSepRe.ReplaceAllString(label, ""))
		if label == "" || strings.HasPrefix(strings.ToLower(label), "http") {
			continue
		}
		key := int(math.Round(sec))
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, YTChapter{
			StartSec: sec,
			RawTitle: label,
		})
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

func parseChaptersFromWatchHTML(html string, videoDur float64) []YTChapter {
	if videoDur <= 0 {
		if m := ytLengthSecondsRe.FindStringSubmatch(html); m != nil {
			if d, err := strconv.ParseFloat(m[1], 64); err == nil {
				videoDur = d
			}
		}
	}

	// Priority 1: chapterRenderer
	if matches := ytChapterRendererRe.FindAllStringSubmatch(html, -1); len(matches) >= 2 {
		chs := make([]YTChapter, 0, len(matches))
		for _, m := range matches {
			ms, err := strconv.ParseFloat(m[2], 64)
			if err != nil {
				continue
			}
			chs = append(chs, YTChapter{
				StartSec: ms / 1000.0,
				RawTitle: ytUnquoteJSONString(m[1]),
			})
		}
		if finalized := finalizeChapters(chs, videoDur); len(finalized) >= 2 {
			return finalized
		}
	}

	// Priority 2: macroMarkersListItemRenderer
	if matches := ytMacroMarkerRe.FindAllStringSubmatch(html, -1); len(matches) >= 2 {
		chs := make([]YTChapter, 0, len(matches))
		seen := make(map[int]bool)
		for _, m := range matches {
			sec, ok := parseHMSSeconds(m[2])
			if !ok {
				continue
			}
			key := int(math.Round(sec))
			if seen[key] {
				continue
			}
			seen[key] = true
			chs = append(chs, YTChapter{
				StartSec: sec,
				RawTitle: ytUnquoteJSONString(m[1]),
			})
		}
		if finalized := finalizeChapters(chs, videoDur); len(finalized) >= 2 {
			return finalized
		}
	}

	// Priority 3: shortDescription timestamps
	if dm := ytShortDescRe.FindStringSubmatch(html); dm != nil {
		desc := ytUnquoteJSONString(dm[1])
		raw := parseTimestampsFromDescription(desc)
		if finalized := finalizeChapters(raw, videoDur); len(finalized) >= 2 {
			return finalized
		}
	}

	return nil
}

func fetchYouTubeChaptersForVideoID(client *http.Client, videoID string, targetDur int) []YTChapter {
	if videoID == "" {
		return nil
	}
	html, err := ytHTTPGet(client, "https://www.youtube.com/watch?v="+url.QueryEscape(videoID))
	if err != nil {
		return nil
	}
	return parseChaptersFromWatchHTML(html, float64(targetDur))
}

func fetchYouTubeChaptersForSMTC(client *http.Client, title, artist string, targetDur int) (string, []YTChapter) {
	vid := searchYouTubeVideoID(client, title, artist, targetDur)
	if vid == "" {
		return "", nil
	}
	return vid, fetchYouTubeChaptersForVideoID(client, vid, targetDur)
}
