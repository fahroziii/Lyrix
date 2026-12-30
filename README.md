<div align="center">

<img src="docs/icon.png" alt="Lyrix" width="96"/>

# Lyrix

**Floating lyrics for your Windows desktop. Transparent, click-through, and in sync.**

[![Release](https://img.shields.io/github/v/release/fahroziii/Lyrix?style=flat-square)](https://github.com/fahroziii/Lyrix/releases/latest)
[![Downloads](https://img.shields.io/github/downloads/fahroziii/Lyrix/total?style=flat-square)](https://github.com/fahroziii/Lyrix/releases)
![Platform](https://img.shields.io/badge/Windows-10%20%7C%2011-0078D6?style=flat-square)
![Go](https://img.shields.io/badge/Go-1.27-00ADD8?style=flat-square&logo=go&logoColor=white)

<p>
  <a href="https://github.com/fahroziii/Lyrix/releases/latest">
    <img src="https://img.shields.io/badge/Download_Latest-Windows_x64-e2832b?style=for-the-badge&labelColor=24292e&logo=github&logoColor=white" alt="Download latest for Windows" height="38"/>
  </a>
  <br/>
  <sub>Ready-to-run <code>Lyrix.exe</code> is already inside the <code>.zip</code> — no <code>git clone</code> or build needed.</sub>
</p>

<b>English</b> · <a href="README.id.md">Bahasa Indonesia</a>

<p>
  <a href="#features">Features</a> ·
  <a href="#screenshots">Screenshots</a> ·
  <a href="#quick-start">Quick Start</a> ·
  <a href="#usage">Usage</a> ·
  <a href="#build-from-source">Build from Source</a> ·
  <a href="#privacy">Privacy</a> ·
  <a href="#troubleshooting">Troubleshooting</a>
</p>

</div>

https://github.com/user-attachments/assets/bf317525-d81e-49c8-b01a-bdca3bd8d516

---

Lyrix shows the lyrics of whatever you are playing on top of other apps without getting in your way. Empty space passes clicks through; click the lyric text to reveal the controls. Built with **Go** and **WebView2**, it ships as a single ~8 MB `.exe`, with no FFmpeg and no C compiler.
<br><br>
<p align="center">
  <a href="https://github.com/fahroziii/Lyrix/releases/latest">
    <img src="https://img.shields.io/badge/Download_Latest-Windows_x64-e2832b?style=for-the-badge&labelColor=24292e&logo=github&logoColor=white" alt="Download latest for Windows" height="38"/>
  </a>
  <br/>
  <sub>Ready-to-run <code>Lyrix.exe</code> is already inside the <code>.zip</code> — no <code>git clone</code> or build needed.</sub>
</p>

## Features

- 🎤 **Word-by-word karaoke** for word-timed lyrics, line-by-line for regular `.lrc` files.
- 🔄 **Switch lyrics**: cycle through other versions (up to 8 candidates) when the first match is wrong.
- 🌏 **Romanization** for Korean, Japanese, Chinese, and Arabic, shown below the original or in place of it.
- 🎧 **Audio recognition** (Shazam-style, pure Go) for YouTube compilations or radio.
- 🪟 **Taskbar integration**: title on hover, plus Previous, Play/Pause, and Next buttons.
- 🎨 **Customizable**: font, size, colors, optional outline, and per-song timing offset.
- 🌐 **Bilingual UI**: Bahasa Indonesia and English.
- ⬆️ **In-app updates** from GitHub Releases.
<!-- 
## Screenshots

<h3 align="center">✨ Transparent Overlay</h3>
<p align="center">Lyrics float above your desktop without blocking clicks behind them.</p>
<p align="center"><img src="docs/overlay-transparent.png" alt="Transparent Overlay" width="609"/></p>

<br/>

<h3 align="center">🎛️ On-Lyric Controls</h3>
<p align="center">Click the lyric text to adjust timing, switch lyrics, and control playback.</p>
<p align="center"><img src="docs/overlay-controls.png" alt="On-Lyric Controls" width="609"/></p>

<br/>

<h3 align="center">🪟 Taskbar Integration</h3>
<p align="center">Hover the taskbar icon to see the title and playback buttons.</p>
<p align="center"><img src="docs/taskbar-hover.png" alt="Taskbar Integration" width="360"/></p>

<br/>

<h3 align="center">⚙️ Settings</h3>
<p align="center">Tune fonts, colors, and lyrics to your taste.</p>
<p align="center"><img src="docs/settings.png" alt="Settings" width="420"/></p> -->

## Quick Start

**Requirements:** Windows 10/11 (64-bit) and [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/) (pre-installed on Windows 11).

1. Download the `windows-amd64.zip` file from [Releases](https://github.com/fahroziii/Lyrix/releases/latest) — **ready-to-run `Lyrix.exe` is already inside**, no `git clone` or Go installation needed.
2. Extract it into a writable folder, such as `Documents\Lyrix`.
3. Run `Lyrix.exe` and play a song.

> [!NOTE]
> `Lyrix.exe` is not code-signed, so Windows SmartScreen or your antivirus may show a warning.

## Usage

| Action | How |
|---|---|
| Show controls | Click the lyric text |
| Resize the window | Drag a bottom corner |
| Lyrics run early or late | **Faster (-)** / **Slower (+)** (default `-0.5s`) |
| Use your own lyrics | **Open .lrc** |
| Wrong lyrics | **Switch Lyrics** |
| Identify a song by audio | **Listen** |
| Change appearance or language | The ⚙️ Settings icon |

### Media sources

Spotify, YouTube, YouTube Music, and other players that support **Windows SMTC**, plus **Resona Desktop**. For YouTube compilations (8 minutes or longer), Lyrix reads chapters or description timestamps, and falls back to audio recognition if there are none.

### Lyrics lookup order

```mermaid
flowchart LR
    A[Track detected] --> B[LyricsPlus]
    B -->|no word timing| C[BetterLyrics]
    C -->|no result| D[LRCLIB]
```

If LyricsPlus or BetterLyrics only has line timing, that result is used before LRCLIB is tried.

### Local data

A `Lyrix/` folder is created next to the `.exe`, holding `settings.json`, `offsets.json`, and cached lyrics.

## Build from Source

Requires **Go 1.27.0**. Run in PowerShell:

```powershell
git clone https://github.com/fahroziii/Lyrix.git
cd Lyrix
$env:CGO_ENABLED = "0"
go test -count=1 -v ./...
go build -ldflags="-H windowsgui -s -w" -o Lyrix.exe .
```

The icon is embedded through `rsrc_windows_amd64.syso`, with no extra tools.

<details>
<summary><b>Project structure</b></summary>

```text
main.go            Main loop, media source selection, WebView2 bridge
lyrics.go          Lyrics fetching and romanization
smtc.go            Windows SMTC reader
resona.go          Resona Desktop state reader
yt_chapters.go     YouTube chapters and timestamps
audio_capture.go   WASAPI loopback capture
recognizer.go      Song recognition state machine
shazam_sig.go      Audio fingerprint generator
shazam_client.go   Recognition HTTP client
window.go          Transparent WebView2 window
taskbar.go         Taskbar icon and buttons
updater.go         Update check and install
config.go          Settings and offsets
lyrix_test.go      Tests
web/               Overlay and settings UI
docs/              Screenshots and icon
```

</details>

<details>
<summary><b>Publishing a release</b></summary>

So the in-app updater can pick up a release:

1. Bump `AppVersion` in `updater.go`.
2. Use a semver tag, such as `1.2.0`.
3. Attach `Lyrix-v1.2.0-windows-amd64.zip` containing `Lyrix.exe`.

</details>

## Privacy

Lyrix connects to these services, depending on the features in use:

| Service | Purpose |
|---|---|
| LyricsPlus, BetterLyrics, LRCLIB | Lyrics lookup (title and artist) |
| Google Translate | Romanization (lyric lines) |
| YouTube | Video chapters and descriptions |
| Shazam | Song recognition (audio fingerprint) |
| GitHub | Update check and download |

Audio capture can be turned off in **Settings**.

## Troubleshooting

<details>
<summary><b>Audio recognition fails on a work PC</b></summary>

Strict endpoint security (such as Kaspersky Endpoint Security) may block loopback capture for unsigned executables, so only silence is read. Lyrix shows a notice. Detection through SMTC, Resona, and YouTube chapters keeps working.

</details>

## Contributing

Report bugs and suggest features in [Issues](https://github.com/fahroziii/Lyrix/issues). For pull requests, please make sure `go test ./...` passes.

## Credits

[LRCLIB](https://lrclib.net) · LyricsPlus · BetterLyrics · [go-webview2](https://github.com/jchv/go-webview2) · [go-wca](https://github.com/moutend/go-wca) · [go-ole](https://github.com/go-ole/go-ole)

Lyrics belong to their respective owners. Lyrix is not affiliated with Spotify, YouTube, or Shazam.
