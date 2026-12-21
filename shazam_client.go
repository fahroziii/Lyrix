package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type ShazamMatch struct {
	Title    string
	Artist   string
	Offset   float64
	Timeskew float64
}

var errShazamRateLimited = errors.New("shazam rate limited")

func newUUIDUpper() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0F) | 0x40
	b[8] = (b[8] & 0x3F) | 0x80
	return fmt.Sprintf("%08X-%04X-%04X-%04X-%012X", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func RecognizeShazam(sigURI string, sampleMs int) (*ShazamMatch, error) {
	if sigURI == "" || sampleMs <= 0 {
		return nil, errors.New("empty signature")
	}

	u := fmt.Sprintf(
		"https://amp.shazam.com/discovery/v5/en/US/android/-/tag/%s/%s?sync=true&webv3=true&sampling=true&connected=&shazamapiversion=v3&sharehub=true&video=v3",
		newUUIDUpper(), newUUIDUpper(),
	)

	nowMs := time.Now().UnixMilli()
	payload := map[string]interface{}{
		"geolocation": map[string]interface{}{
			"altitude":  300,
			"latitude":  45,
			"longitude": 2,
		},
		"signature": map[string]interface{}{
			"samplems":  sampleMs,
			"timestamp": nowMs,
			"uri":       sigURI,
		},
		"timestamp": nowMs,
		"timezone":  "Asia/Jakarta",
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest("POST", u, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Dalvik/2.1.0 (Linux; U; Android 10; Pixel 4 Build/QQ3A.200805.001)")
	req.Header.Set("Content-Language", "en_US")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == 429 || resp.StatusCode == 403 {
		return nil, errShazamRateLimited
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("shazam HTTP %d", resp.StatusCode)
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Matches []struct {
			Offset   float64 `json:"offset"`
			Timeskew float64 `json:"timeskew"`
		} `json:"matches"`
		Track struct {
			Title    string `json:"title"`
			Subtitle string `json:"subtitle"`
		} `json:"track"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	if len(parsed.Matches) == 0 || strings.TrimSpace(parsed.Track.Title) == "" {
		return nil, nil
	}
	return &ShazamMatch{
		Title:    strings.TrimSpace(parsed.Track.Title),
		Artist:   strings.TrimSpace(parsed.Track.Subtitle),
		Offset:   parsed.Matches[0].Offset,
		Timeskew: parsed.Matches[0].Timeskew,
	}, nil
}
