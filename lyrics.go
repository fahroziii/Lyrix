package main

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var (
	httpClient   = &http.Client{Timeout: 7 * time.Second}
	wordTagRe    = regexp.MustCompile(`<\d{2}:\d{2}\.\d{2,3}>`)
	lrcLineRe    = regexp.MustCompile(`^\[(\d{2}):(\d{2})\.(\d{2,3})\](.*)`)
	unsafeFileRe = regexp.MustCompile(`[\\/*?:"<>|]`)
)

func HasWordTags(text string) bool {
	return text != "" && wordTagRe.MatchString(text)
}

func HasValidTimestamps(lrcText string) bool {
	if strings.TrimSpace(lrcText) == "" {
		return false
	}
	seen := make(map[int]bool)
	maxT := 0.0
	for _, ln := range strings.Split(lrcText, "\n") {
		m := lrcLineRe.FindStringSubmatch(strings.TrimSpace(ln))
		if m == nil {
			continue
		}
		min, _ := strconv.Atoi(m[1])
		sec, _ := strconv.Atoi(m[2])
		frac, _ := strconv.Atoi(m[3])
		div := 100.0
		if len(m[3]) == 3 {
			div = 1000.0
		}
		t := float64(min*60+sec) + float64(frac)/div
		seen[int(math.Round(t*10))] = true
		if t > maxT {
			maxT = t
		}
	}
	if len(seen) >= 2 && maxT > 5.0 {
		return true
	}
	return maxT > 5.0
}

func SafeFilename(artist, title string) string {
	return unsafeFileRe.ReplaceAllString(fmt.Sprintf("%s - %s", artist, title), "")
}

func FmtLrcTime(sec float64) string {
	totalCs := int(math.Round(sec * 100))
	if totalCs < 0 {
		totalCs = 0
	}
	m := totalCs / 6000
	rem := totalCs % 6000
	s := rem / 100
	cs := rem % 100
	return fmt.Sprintf("%02d:%02d.%02d", m, s, cs)
}

func parseTTMLTime(ts string) (float64, bool) {
	s := strings.TrimSpace(ts)
	if s == "" {
		return 0, false
	}
	if strings.HasSuffix(s, "ms") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "ms"), 64)
		return v / 1000.0, err == nil
	}
	if strings.HasSuffix(s, "s") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "s"), 64)
		return v, err == nil
	}
	parts := strings.Split(s, ":")
	switch len(parts) {
	case 3:
		h, err1 := strconv.Atoi(parts[0])
		m, err2 := strconv.Atoi(parts[1])
		sec, err3 := strconv.ParseFloat(parts[2], 64)
		return float64(h*3600+m*60) + sec, err1 == nil && err2 == nil && err3 == nil
	case 2:
		m, err1 := strconv.Atoi(parts[0])
		sec, err2 := strconv.ParseFloat(parts[1], 64)
		return float64(m*60) + sec, err1 == nil && err2 == nil
	case 1:
		v, err := strconv.ParseFloat(parts[0], 64)
		return v, err == nil
	}
	return 0, false
}

// --- TTML PARSER ---

type xmlNode struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Text    string     `xml:",chardata"`
	Nodes   []xmlNode  `xml:",any"`
}

func (n *xmlNode) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	n.XMLName = start.Name
	n.Attrs = start.Attr
	var buf strings.Builder
	for {
		tok, err := d.Token()
		if err != nil {
			if err == io.EOF {
				break
			}
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			var child xmlNode
			if err := child.UnmarshalXML(d, t); err != nil {
				return err
			}
			n.Nodes = append(n.Nodes, child)
		case xml.CharData:
			buf.Write(t)
		case xml.EndElement:
			n.Text = buf.String()
			return nil
		}
	}
	n.Text = buf.String()
	return nil
}

// Better tail-preserving decoder for TTML <p> nodes
type ttmlChild struct {
	Tag   string
	Attrs []xml.Attr
	Text  string
	Tail  string
	Kids  []ttmlChild
}

func parseXMLChildren(d *xml.Decoder, start xml.StartElement) (ttmlChild, error) {
	node := ttmlChild{Tag: start.Name.Local, Attrs: start.Attr}
	var textBuf strings.Builder
	for {
		tok, err := d.Token()
		if err != nil {
			return node, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			kid, err := parseXMLChildren(d, t)
			if err != nil {
				return node, err
			}
			node.Kids = append(node.Kids, kid)
		case xml.CharData:
			if len(node.Kids) == 0 {
				textBuf.Write(t)
			} else {
				node.Kids[len(node.Kids)-1].Tail += string(t)
			}
		case xml.EndElement:
			node.Text = textBuf.String()
			return node, nil
		}
	}
}

func attrVal(attrs []xml.Attr, local string) string {
	for _, a := range attrs {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

func isBgNode(c ttmlChild) bool {
	return attrVal(c.Attrs, "role") == "x-bg"
}

func iterTextExcludingBg(c ttmlChild) string {
	var b strings.Builder
	b.WriteString(c.Text)
	for _, k := range c.Kids {
		if !isBgNode(k) {
			b.WriteString(iterTextExcludingBg(k))
		}
		b.WriteString(k.Tail)
	}
	return b.String()
}

type ttmlSpanTok struct {
	begin float64
	end   float64
	hasEnd bool
	text  string
	space string
}

func collectTTMLSpans(c ttmlChild, out *[]ttmlSpanTok) {
	for _, k := range c.Kids {
		if k.Tag != "span" || isBgNode(k) {
			continue
		}
		if wt, ok := parseTTMLTime(attrVal(k.Attrs, "begin")); ok {
			wend, hasEnd := parseTTMLTime(attrVal(k.Attrs, "end"))
			txt := iterTextExcludingBg(k)
			sp := ""
			for _, r := range k.Tail {
				if unicode.IsSpace(r) {
					sp = " "
					break
				}
			}
			if txt != "" || sp != "" {
				*out = append(*out, ttmlSpanTok{begin: wt, end: wend, hasEnd: hasEnd, text: txt, space: sp})
			}
		} else {
			collectTTMLSpans(k, out)
		}
	}
}

func walkTTMLP(c ttmlChild, out *[]ttmlChild) {
	if c.Tag == "p" {
		*out = append(*out, c)
		return
	}
	for _, k := range c.Kids {
		walkTTMLP(k, out)
	}
}

func ParseTTMLToELRC(ttmlText string) string {
	if strings.TrimSpace(ttmlText) == "" {
		return ""
	}
	dec := xml.NewDecoder(strings.NewReader(ttmlText))
	var root ttmlChild
	found := false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if se, ok := tok.(xml.StartElement); ok {
			r, err := parseXMLChildren(dec, se)
			if err == nil {
				root = r
				found = true
			}
			break
		}
	}
	if !found {
		return ""
	}

	var pNodes []ttmlChild
	walkTTMLP(root, &pNodes)

	var lines []string
	spaceCollapseRe := regexp.MustCompile(`\s+`)

	for _, p := range pNodes {
		pBegin, ok := parseTTMLTime(attrVal(p.Attrs, "begin"))
		if !ok {
			continue
		}
		pEnd, hasPEnd := parseTTMLTime(attrVal(p.Attrs, "end"))

		var spans []ttmlSpanTok
		collectTTMLSpans(p, &spans)
		hasWordText := false
		for _, sp := range spans {
			if strings.TrimSpace(sp.text) != "" {
				hasWordText = true
				break
			}
		}

		var body string
		if len(spans) > 0 && hasWordText {
			var b strings.Builder
			for _, sp := range spans {
				b.WriteString("<")
				b.WriteString(FmtLrcTime(sp.begin))
				b.WriteString(">")
				b.WriteString(sp.text)
				b.WriteString(sp.space)
			}
			last := spans[len(spans)-1]
			endT := 0.0
			hasEnd := false
			if last.hasEnd {
				endT = last.end
				hasEnd = true
			} else if hasPEnd {
				endT = pEnd
				hasEnd = true
			}
			if hasEnd && endT > last.begin {
				b.WriteString("<")
				b.WriteString(FmtLrcTime(endT))
				b.WriteString(">")
			}
			body = strings.TrimSpace(b.String())
		} else {
			raw := iterTextExcludingBg(p)
			body = strings.TrimSpace(spaceCollapseRe.ReplaceAllString(raw, " "))
		}
		if body == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("[%s] %s", FmtLrcTime(pBegin), body))
	}
	return strings.Join(lines, "\n")
}

// --- LYRICS PROVIDERS ---

type lyricsPlusSyllabus struct {
	Time         float64 `json:"time"`
	Duration     float64 `json:"duration"`
	Text         string  `json:"text"`
	IsBackground bool    `json:"isBackground"`
}

type lyricsPlusElement struct {
	IsBackground bool `json:"isBackground"`
}

type lyricsPlusItem struct {
	Time         *float64             `json:"time"`
	Duration     float64              `json:"duration"`
	Text         string               `json:"text"`
	IsBackground bool                 `json:"isBackground"`
	Element      *lyricsPlusElement   `json:"element"`
	Syllabus     []lyricsPlusSyllabus `json:"syllabus"`
}

type lyricsPlusResp struct {
	Type   string           `json:"type"`
	Lyrics []lyricsPlusItem `json:"lyrics"`
}

func FetchLyricsPlus(title, artist string, duration int) (string, bool) {
	if title == "" {
		return "", false
	}
	q := url.Values{}
	q.Set("title", title)
	q.Set("artist", artist)
	if duration > 0 {
		q.Set("duration", strconv.Itoa(duration))
	}
	u := "https://lyricsplus.binimum.org/v2/lyrics/get?" + q.Encode()
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", false
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", false
	}

	var d lyricsPlusResp
	if json.Unmarshal(raw, &d) != nil || len(d.Lyrics) == 0 {
		return "", false
	}
	if strings.EqualFold(d.Type, "static") || strings.EqualFold(d.Type, "none") {
		return "", false
	}

	isWord := strings.EqualFold(d.Type, "word")
	if !isWord {
		for _, it := range d.Lyrics {
			if len(it.Syllabus) > 0 {
				isWord = true
				break
			}
		}
	}

	var lines []string
	hasAnyWord := false

	for _, item := range d.Lyrics {
		if item.IsBackground || (item.Element != nil && item.Element.IsBackground) || item.Time == nil {
			continue
		}
		lineT := *item.Time / 1000.0
		var syls []lyricsPlusSyllabus
		for _, s := range item.Syllabus {
			if !s.IsBackground {
				syls = append(syls, s)
			}
		}
		if isWord && len(syls) > 0 {
			var b strings.Builder
			for _, s := range syls {
				b.WriteString("<")
				b.WriteString(FmtLrcTime(s.Time / 1000.0))
				b.WriteString(">")
				b.WriteString(s.Text)
			}
			last := syls[len(syls)-1]
			lastStart := last.Time / 1000.0
			lastEnd := (last.Time + last.Duration) / 1000.0
			if lastEnd > lastStart {
				b.WriteString("<")
				b.WriteString(FmtLrcTime(lastEnd))
				b.WriteString(">")
			}
			body := strings.TrimSpace(b.String())
			if body != "" {
				lines = append(lines, fmt.Sprintf("[%s] %s", FmtLrcTime(lineT), body))
				hasAnyWord = true
			}
		} else {
			txt := strings.TrimSpace(item.Text)
			if txt != "" {
				lines = append(lines, fmt.Sprintf("[%s] %s", FmtLrcTime(lineT), txt))
			}
		}
	}
	out := strings.Join(lines, "\n")
	if !HasValidTimestamps(out) {
		return "", false
	}
	return out, hasAnyWord
}

func FetchBetterLyrics(title, artist, apiKey string) string {
	if title == "" {
		return ""
	}
	q := url.Values{}
	q.Set("s", title)
	q.Set("a", artist)
	u := "https://api.betterlyrics.org/getLyrics?" + q.Encode()
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("X-API-Key", strings.TrimSpace(apiKey))
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ""
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return ""
	}
	var payload struct {
		TTML   string `json:"ttml"`
		Lyrics string `json:"lyrics"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return ""
	}
	ttml := payload.TTML
	if ttml == "" {
		ttml = payload.Lyrics
	}
	if ttml == "" {
		return ""
	}
	if strings.Contains(ttml, "<") {
		return ParseTTMLToELRC(ttml)
	}
	return ttml
}

type lrclibItem struct {
	TrackName    string  `json:"trackName"`
	ArtistName   string  `json:"artistName"`
	Duration     float64 `json:"duration"`
	SyncedLyrics string  `json:"syncedLyrics"`
}

func FetchLrclib(title, artist string, duration int) string {
	if title == "" {
		return ""
	}
	// Try exact /api/get first if artist and duration available
	if artist != "" && duration > 0 {
		q := url.Values{}
		q.Set("track_name", title)
		q.Set("artist_name", artist)
		q.Set("duration", strconv.Itoa(duration))
		req, _ := http.NewRequest("GET", "https://lrclib.net/api/get?"+q.Encode(), nil)
		req.Header.Set("User-Agent", "Lyrix/2.0")
		if resp, err := httpClient.Do(req); err == nil {
			defer resp.Body.Close()
			if resp.StatusCode == 200 {
				var it lrclibItem
				if raw, err := io.ReadAll(resp.Body); err == nil && json.Unmarshal(raw, &it) == nil && strings.TrimSpace(it.SyncedLyrics) != "" {
					return it.SyncedLyrics
				}
			}
		}
	}

	// Fallback to /api/search
	q := url.Values{}
	q.Set("q", strings.TrimSpace(title+" "+artist))
	req, _ := http.NewRequest("GET", "https://lrclib.net/api/search?"+q.Encode(), nil)
	req.Header.Set("User-Agent", "Lyrix/2.0")
	resp, err := httpClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ""
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return ""
	}
	var items []lrclibItem
	if json.Unmarshal(raw, &items) != nil {
		return ""
	}
	for _, it := range items {
		if strings.TrimSpace(it.SyncedLyrics) != "" {
			return it.SyncedLyrics
		}
	}
	return ""
}

func FetchLrclibCandidates(title, artist string) []string {
	if title == "" {
		return nil
	}
	q := url.Values{}
	q.Set("q", strings.TrimSpace(title+" "+artist))
	req, _ := http.NewRequest("GET", "https://lrclib.net/api/search?"+q.Encode(), nil)
	req.Header.Set("User-Agent", "Lyrix/2.0")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil
	}
	var items []lrclibItem
	if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	for _, it := range items {
		s := strings.TrimSpace(it.SyncedLyrics)
		if s == "" || !HasValidTimestamps(s) || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		if len(out) >= 8 {
			break
		}
	}
	return out
}

var (
	ytTitleNoiseRe   = regexp.MustCompile(`(?i)\s*[\(\[]\s*(official\s*(music\s*)?(video|audio|lyric\s*video|lyrics?|mv)|lyrics?\s*video|audio|lyrics?|lirik|mv|hd|4k|visualizer|remastered(\s*\d{4})?|explicit|live)\s*[\)\]]`)
	ytTitlePipeRe    = regexp.MustCompile(`(?i)\s*\|\s*(official|lyric|music\s*video|audio).*`)
	ytArtistTopicRe  = regexp.MustCompile(`(?i)\s*-\s*topic$`)
	ytArtistBulletRe = regexp.MustCompile(`\s*[•·]\s*.*$`)
	multiSpaceRe     = regexp.MustCompile(`\s{2,}`)
)

func CleanTrackMetadata(title, artist string) (string, string) {
	t := strings.TrimSpace(title)
	a := strings.TrimSpace(artist)

	a = ytArtistBulletRe.ReplaceAllString(a, "")
	a = ytArtistTopicRe.ReplaceAllString(a, "")
	a = strings.TrimSpace(multiSpaceRe.ReplaceAllString(a, " "))

	t = ytTitlePipeRe.ReplaceAllString(t, "")
	for {
		nt := ytTitleNoiseRe.ReplaceAllString(t, "")
		if nt == t {
			break
		}
		t = nt
	}
	t = strings.TrimSpace(multiSpaceRe.ReplaceAllString(t, " "))
	return t, a
}

func MaxLrcEndTime(lrcText string) float64 {
	var maxT float64
	for _, ln := range strings.Split(lrcText, "\n") {
		if m := lrcLineRe.FindStringSubmatch(ln); m != nil {
			min, _ := strconv.Atoi(m[1])
			sec, _ := strconv.Atoi(m[2])
			frac, _ := strconv.Atoi(m[3])
			div := 100.0
			if len(m[3]) == 3 {
				div = 1000.0
			}
			t := float64(min*60+sec) + float64(frac)/div
			if t > maxT {
				maxT = t
			}
		}
		for _, wm := range wordTagRe.FindAllString(ln, -1) {
			inner := wm[1 : len(wm)-1]
			parts := strings.Split(inner, ":")
			if len(parts) == 2 {
				min, _ := strconv.Atoi(parts[0])
				sParts := strings.Split(parts[1], ".")
				if len(sParts) == 2 {
					sec, _ := strconv.Atoi(sParts[0])
					frac, _ := strconv.Atoi(sParts[1])
					div := 100.0
					if len(sParts[1]) == 3 {
						div = 1000.0
					}
					t := float64(min*60+sec) + float64(frac)/div
					if t > maxT {
						maxT = t
					}
				}
			}
		}
	}
	return maxT
}

func SplitArtistTitle(title string) (artist, song string, ok bool) {
	for _, sep := range []string{" - ", " – ", " — "} {
		if idx := strings.Index(title, sep); idx > 0 {
			left := strings.TrimSpace(title[:idx])
			right := strings.TrimSpace(title[idx+len(sep):])
			if left != "" && right != "" {
				return left, right, true
			}
		}
	}
	return "", "", false
}

// --- ROMANIZATION ---

func HasNonLatin(s string) bool {
	for _, r := range s {
		if (r >= 0x3040 && r <= 0x30FF) ||
			(r >= 0xAC00 && r <= 0xD7AF) || (r >= 0x1100 && r <= 0x11FF) || (r >= 0x3130 && r <= 0x318F) ||
			(r >= 0x4E00 && r <= 0x9FFF) ||
			(r >= 0x0400 && r <= 0x04FF) ||
			(r >= 0x0E00 && r <= 0x0E7F) ||
			(r >= 0x0600 && r <= 0x06FF) {
			return true
		}
	}
	return false
}

func DetectNonLatinLang(s string) string {
	hasHan, hasOther := false, false
	for _, r := range s {
		if r >= 0x3040 && r <= 0x30FF {
			return "ja"
		}
		if (r >= 0xAC00 && r <= 0xD7AF) || (r >= 0x1100 && r <= 0x11FF) || (r >= 0x3130 && r <= 0x318F) {
			return "ko"
		}
		if r >= 0x4E00 && r <= 0x9FFF {
			hasHan = true
		} else if (r >= 0x0400 && r <= 0x04FF) || (r >= 0x0E00 && r <= 0x0E7F) || (r >= 0x0600 && r <= 0x06FF) {
			hasOther = true
		}
	}
	if hasHan {
		return "zh-CN"
	}
	if hasOther {
		return "auto"
	}
	return ""
}

func ExtractPlainLinesFromLRC(lrcText string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, line := range strings.Split(lrcText, "\n") {
		line = strings.TrimSpace(line)
		m := lrcLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		clean := strings.TrimSpace(wordTagRe.ReplaceAllString(m[4], ""))
		if clean != "" && HasNonLatin(clean) {
			if _, ok := seen[clean]; !ok {
				seen[clean] = struct{}{}
				out = append(out, clean)
			}
		}
	}
	return out
}

var (
	hangulInitials = []string{"g", "kk", "n", "d", "tt", "r", "m", "b", "pp", "s", "ss", "", "j", "jj", "ch", "k", "t", "p", "h"}
	hangulMedials  = []string{"a", "ae", "ya", "yae", "eo", "e", "yeo", "ye", "o", "wa", "wae", "oe", "yo", "u", "wo", "we", "wi", "yu", "eu", "ui", "i"}
	hangulFinals   = []string{"", "k", "k", "k", "n", "n", "n", "t", "l", "k", "m", "l", "l", "l", "l", "l", "m", "p", "p", "t", "t", "ng", "t", "t", "k", "t", "p", "t"}

	kanaDigraphs = map[string]string{
		"きゃ": "kya", "きゅ": "kyu", "きょ": "kyo",
		"しゃ": "sha", "しゅ": "shu", "しょ": "sho",
		"ちゃ": "cha", "ちゅ": "chu", "ちょ": "cho",
		"にゃ": "nya", "にゅ": "nyu", "にょ": "nyo",
		"ひゃ": "hya", "ひゅ": "hyu", "ひょ": "hyo",
		"みゃ": "mya", "みゅ": "myu", "みょ": "myo",
		"りゃ": "rya", "りゅ": "ryu", "りょ": "ryo",
		"ぎゃ": "gya", "ぎゅ": "gyu", "ぎょ": "gyo",
		"じゃ": "ja", "じゅ": "ju", "じょ": "jo",
		"ぢゃ": "ja", "ぢゅ": "ju", "ぢょ": "jo",
		"びゃ": "bya", "びゅ": "byu", "びょ": "byo",
		"ぴゃ": "pya", "ぴゅ": "pyu", "ぴょ": "pyo",
		"ふぁ": "fa", "ふぃ": "fi", "ふぇ": "fe", "ふぉ": "fo",
		"てぃ": "ti", "でぃ": "di", "とぅ": "tu", "どぅ": "du",
		"うぃ": "wi", "うぇ": "we", "うぉ": "wo",
		"しぇ": "she", "じぇ": "je", "ちぇ": "che",
		"つぁ": "tsa", "つぃ": "tsi", "つぇ": "tse", "つぉ": "tso",
		"ゔぁ": "va", "ゔぃ": "vi", "ゔぇ": "ve", "ゔぉ": "vo",
	}

	kanaSingles = map[rune]string{
		'あ': "a", 'い': "i", 'う': "u", 'え': "e", 'お': "o",
		'か': "ka", 'き': "ki", 'く': "ku", 'け': "ke", 'こ': "ko",
		'さ': "sa", 'し': "shi", 'す': "su", 'せ': "se", 'そ': "so",
		'た': "ta", 'ち': "chi", 'つ': "tsu", 'て': "te", 'と': "to",
		'な': "na", 'に': "ni", 'ぬ': "nu", 'ね': "ne", 'の': "no",
		'は': "ha", 'ひ': "hi", 'ふ': "fu", 'へ': "he", 'ほ': "ho",
		'ま': "ma", 'み': "mi", 'む': "mu", 'め': "me", 'も': "mo",
		'や': "ya", 'ゆ': "yu", 'よ': "yo",
		'ら': "ra", 'り': "ri", 'る': "ru", 'れ': "re", 'ろ': "ro",
		'わ': "wa", 'ゐ': "wi", 'ゑ': "we", 'を': "o", 'ん': "n",
		'が': "ga", 'ぎ': "gi", 'ぐ': "gu", 'げ': "ge", 'ご': "go",
		'ざ': "za", 'じ': "ji", 'ず': "zu", 'ぜ': "ze", 'ぞ': "zo",
		'だ': "da", 'ぢ': "ji", 'づ': "zu", 'で': "de", 'ど': "do",
		'ば': "ba", 'び': "bi", 'ぶ': "bu", 'べ': "be", 'ぼ': "bo",
		'ぱ': "pa", 'ぴ': "pi", 'ぷ': "pu", 'ぺ': "pe", 'ぽ': "po",
		'ぁ': "a", 'ぃ': "i", 'ぅ': "u", 'ぇ': "e", 'ぉ': "o",
		'ゃ': "ya", 'ゅ': "yu", 'ょ': "yo", 'ゎ': "wa", 'ゔ': "vu",
	}
)

func RomanizeHangul(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 0xAC00 && r <= 0xD7A3 {
			idx := int(r - 0xAC00)
			lead := idx / 588
			vowel := (idx % 588) / 28
			tail := idx % 28
			b.WriteString(hangulInitials[lead])
			b.WriteString(hangulMedials[vowel])
			b.WriteString(hangulFinals[tail])
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func normHiragana(r rune) rune {
	if r >= 0x30A1 && r <= 0x30F6 {
		return r - 0x60
	}
	if r == 'ヴ' {
		return 'ゔ'
	}
	return r
}

func RomanizeKana(s string) string {
	runes := []rune(s)
	var b strings.Builder
	var lastVowel byte

	lookupAt := func(pos int) (string, int) {
		if pos >= len(runes) {
			return "", 0
		}
		r1 := normHiragana(runes[pos])
		if pos+1 < len(runes) {
			r2 := normHiragana(runes[pos+1])
			if v, ok := kanaDigraphs[string([]rune{r1, r2})]; ok {
				return v, 2
			}
		}
		if v, ok := kanaSingles[r1]; ok {
			return v, 1
		}
		return "", 0
	}

	for i := 0; i < len(runes); {
		r := runes[i]
		rn := normHiragana(r)
		if rn == 'っ' {
			nextRom, _ := lookupAt(i + 1)
			if nextRom != "" {
				c := nextRom[0]
				if strings.HasPrefix(nextRom, "ch") {
					b.WriteByte('t')
				} else if c != 'a' && c != 'i' && c != 'u' && c != 'e' && c != 'o' && c != 'n' {
					b.WriteByte(c)
				}
			}
			i++
			continue
		}
		if r == 'ー' {
			if lastVowel != 0 {
				b.WriteByte(lastVowel)
			}
			i++
			continue
		}
		if rom, adv := lookupAt(i); adv > 0 {
			if rn == 'ん' {
				nextRom, _ := lookupAt(i + 1)
				if nextRom != "" {
					c := nextRom[0]
					if c == 'a' || c == 'i' || c == 'u' || c == 'e' || c == 'o' || c == 'y' {
						rom = "n'"
					}
				}
			}
			b.WriteString(rom)
			last := rom[len(rom)-1]
			if last == 'a' || last == 'i' || last == 'u' || last == 'e' || last == 'o' {
				lastVowel = last
			} else {
				lastVowel = 0
			}
			i += adv
			continue
		}
		b.WriteRune(r)
		lastVowel = 0
		i++
	}
	return b.String()
}

func RomanizeOffline(s string) string {
	return RomanizeKana(RomanizeHangul(s))
}

func gtxRomanizeBatch(lines []string, lang string) ([]string, bool) {
	if len(lines) == 0 {
		return []string{}, false
	}
	q := url.Values{}
	q.Set("client", "gtx")
	q.Set("sl", lang)
	q.Set("tl", "en")
	q.Set("dt", "rm")
	q.Set("q", strings.Join(lines, "\n§\n"))
	u := "https://translate.googleapis.com/translate_a/single?" + q.Encode()
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 || resp.StatusCode == 403 {
		return nil, true
	}
	if resp.StatusCode != 200 {
		return nil, false
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, false
	}
	var root []json.RawMessage
	if json.Unmarshal(raw, &root) != nil || len(root) == 0 {
		return nil, false
	}
	var segs [][]json.RawMessage
	if json.Unmarshal(root[0], &segs) != nil {
		return nil, false
	}
	var rom strings.Builder
	for _, seg := range segs {
		if len(seg) > 3 {
			var s string
			if json.Unmarshal(seg[3], &s) == nil && s != "" {
				rom.WriteString(s)
			}
		}
	}
	romStr := rom.String()
	if romStr == "" {
		return nil, false
	}
	parts := strings.Split(romStr, "§")
	if len(parts) != len(lines) {
		return nil, false
	}
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts, false
}

func FetchRomanizationMap(lrcText string) map[string]string {
	lang := DetectNonLatinLang(lrcText)
	if lang == "" {
		return map[string]string{}
	}
	lines := ExtractPlainLinesFromLRC(lrcText)
	if len(lines) == 0 {
		return map[string]string{}
	}

	romMap := make(map[string]string)

	// Korean Hangul is 100% deterministic offline (Revised Romanization)
	if lang == "ko" {
		for _, orig := range lines {
			rom := RomanizeHangul(orig)
			if rom != "" && !strings.EqualFold(rom, orig) {
				romMap[orig] = rom
			}
		}
		return romMap
	}

	var chunks [][]string
	var cur []string
	curChars := 0
	for _, ln := range lines {
		if len(cur) > 0 && (len(cur) >= 20 || curChars+len(ln) > 1400) {
			chunks = append(chunks, cur)
			cur = []string{ln}
			curChars = len(ln)
		} else {
			cur = append(cur, ln)
			curChars += len(ln)
		}
	}
	if len(cur) > 0 {
		chunks = append(chunks, cur)
	}

	rateLimited := false
	for _, chunk := range chunks {
		var res []string
		if !rateLimited {
			res, rateLimited = gtxRomanizeBatch(chunk, lang)
		}
		if res != nil {
			for i, orig := range chunk {
				if res[i] != "" && !strings.EqualFold(res[i], orig) {
					romMap[orig] = res[i]
				}
			}
		} else {
			// Offline Kana/Hangul fallback (never bursts HTTP on rate-limit)
			for _, orig := range chunk {
				rom := RomanizeOffline(orig)
				if rom != "" && !strings.EqualFold(rom, orig) {
					romMap[orig] = rom
				}
			}
		}
	}
	return romMap
}

// --- CACHE HELPERS ---

func CacheLrcPath(cacheDir, title, artist string) string {
	return filepath.Join(cacheDir, SafeFilename(artist, title)+".lrc")
}

func CacheRomanPath(cacheDir, title, artist string) string {
	return filepath.Join(cacheDir, SafeFilename(artist, title)+".rom.json")
}

func LoadRomanCache(cacheDir, title, artist string) map[string]string {
	raw, err := os.ReadFile(CacheRomanPath(cacheDir, title, artist))
	if err != nil {
		return nil
	}
	var m map[string]string
	if json.Unmarshal(raw, &m) == nil && len(m) > 0 {
		return m
	}
	return nil
}

func SaveRomanCache(cacheDir, title, artist string, m map[string]string) {
	if len(m) == 0 {
		return
	}
	// Do not cache partial fallback maps that still contain un-romanized Kanji/Han chars
	for _, v := range m {
		for _, r := range v {
			if r >= 0x4E00 && r <= 0x9FFF {
				return
			}
		}
	}
	if b, err := json.MarshalIndent(m, "", "  "); err == nil {
		_ = os.WriteFile(CacheRomanPath(cacheDir, title, artist), b, 0644)
	}
}
