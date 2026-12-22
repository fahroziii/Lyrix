# Lyrix

[Bahasa Indonesia](#bahasa-indonesia) | [English](#english)

Overlay lirik desktop melayang dan transparan untuk Windows 10/11 yang dibangun dengan Go (`CGO_ENABLED=0`) dan WebView2. Aplikasi ini dikompilasi menjadi satu file `.exe` berukuran sekitar 8 MB tanpa FFmpeg dan tanpa compiler C.

A transparent, click-through desktop lyrics overlay for Windows 10/11 built with Go (`CGO_ENABLED=0`) and WebView2. It compiles into a single ~8 MB `.exe` without FFmpeg or a C compiler.

## Screenshots

<table>
  <tr>
    <td align="center" width="100%" style="margin-bottom:20px">
      <img src="docs/overlay-transparent.png" alt="Overlay transparan"/>
      <br />
      <sub>Overlay transparan / Transparent overlay</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="100%">
      <img src="docs/overlay-controls.png" alt="Kontrol aktif" />
      <br />
      <sub>Kontrol aktif / Active controls</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="100%">
      <img src="docs/settings.png" alt="Pengaturan Lyrix" />
      <br />
      <sub>Pengaturan / Settings</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="100%">
      <img src="docs/taskbar-hover.png" alt="Hover taskbar"/>
      <br />
      <sub>Hover taskbar / Taskbar hover</sub>
    </td>
  </tr>
</table>

---

## Bahasa Indonesia

Lyrix menampilkan lirik lagu langsung di atas jendela aplikasi lain tanpa menutupi ruang kerja. Bagian kosong pada jendela bersifat tembus klik (click-through), sementara mengklik langsung pada teks lirik mengaktifkan kontrol pemutaran, pengaturan, dan pergeseran posisi.

### Fitur

- Menampilkan lirik transparan di atas jendela lain dengan teks tanpa garis tepi secara default (garis tepi tetap bisa diaktifkan di pengaturan).
- Menjalankan efek karaoke per kata untuk lirik bertag kata dari sumber LyricsPlus dan BetterLyrics, serta menyalakan baris penuh sesuai timestamp untuk file `.lrc` per baris dari LRCLIB atau file `.lrc` lokal.
- Menampilkan teks romanisasi di bawah lirik beraksara non-Latin (Revised Romanization offline untuk Hangul Korea, serta romanisasi untuk bahasa Jepang dan Mandarin yang disimpan ke cache lokal).
- Membaca status pemutaran dari Windows SMTC (Spotify, YouTube, YouTube Music di browser, dan aplikasi media lainnya) serta Resona Desktop.
- Menangani video kompilasi YouTube berdurasi panjang (8 menit ke atas) melalui dua jalur: membaca chapter atau timestamp pada deskripsi video lewat HTTPS untuk sinkronisasi langsung, dan berpindah ke pengenalan audio Shazam murni Go lewat Windows WASAPI loopback jika video tidak memiliki timestamp.
- Menampilkan `Judul - Artis` saat kursor diarahkan ke ikon taskbar lengkap dengan tombol thumbnail Previous, Play/Pause, dan Next.
- Menyimpan offset waktu per lagu (default `-0.5s`), cache file `.lrc`, dan preferensi tampilan (font, ukuran, warna, garis tepi opsional, mode romanisasi, dan mode dengar audio) di dalam folder `Lyrix/`.
- Menyediakan jendela pengaturan terpisah yang bisa digeser bebas di layar.

### Kebutuhan

- Windows 10 atau Windows 11 (64-bit).
- Microsoft Edge WebView2 Runtime (sudah terpasang bawaan di Windows 11).
- Go `1.27.0` untuk melakukan kompilasi dari source code.

### Unduh dan Jalankan

1. Unduh `Lyrix-v1.0.0-windows-amd64.zip` dari halaman [Releases](https://github.com/fahroziii/Lyrix/releases).
2. Ekstrak seluruh isi arsip ke folder yang memiliki izin tulis (misalnya `Documents\Lyrix` atau folder pribadi lain).
3. Jalankan `Lyrix.exe`. Aplikasi otomatis membuat folder `Lyrix/` di sebelah file `.exe` untuk menyimpan `settings.json`, `offsets.json`, dan cache lirik.

### Pengujian dan Build

Jalankan perintah berikut di PowerShell dari dalam folder `lyrix-go`:

```powershell
$env:CGO_ENABLED = "0"
go test -count=1 -v ./...
go build -ldflags="-H windowsgui -s -w" -o Lyrix.exe .
```

File `icon.ico` dan `rsrc_windows_amd64.syso` sudah disertakan agar `go build` langsung menanamkan ikon ke file `Lyrix.exe` dan taskbar tanpa alat tambahan.

### Catatan Antivirus dan Pengenalan Audio

File `Lyrix.exe` hasil build sendiri tidak bertanda tangan digital (unsigned). Pada komputer dengan Windows Defender standar, penangkapan audio WASAPI loopback berjalan langsung tanpa pengaturan tambahan.

Pada komputer kantor dengan kebijakan antivirus ketat (misalnya Kaspersky Endpoint Security), akses loopback audio untuk `.exe` unsigned dapat diblokir sehingga sampel suara terbaca nol. Lyrix mendeteksi kondisi ini dan menampilkan status di layar. Pembacaan lirik lewat SMTC, Resona Desktop, dan YouTube chapters tetap berjalan normal karena tidak merekam audio.

### Struktur Folder

```text
lyrix-go/
  audio_capture.go         Pengambilan audio sistem Windows WASAPI loopback dan deteksi jeda
  config.go                Penyimpanan settings.json dan offsets.json di folder Lyrix/
  icon.ico                 Ikon aplikasi multi-ukuran
  lyrics.go                Pengambilan lirik LyricsPlus, BetterLyrics, LRCLIB, dan romanisasi
  lyrix_test.go            Pengujian unit dan integrasi
  main.go                  Loop utama, pemilihan sumber media, dan jembatan WebView2
  recognizer.go            State machine pengenalan lagu berbasis audio dan deteksi seek
  resona.go                Pembaca state Resona Desktop
  rsrc_windows_amd64.syso  Resource ikon Windows yang tertanam saat go build
  shazam_client.go         Klien HTTP pengenalan sidik jari lagu
  shazam_sig.go            Generator signature audio murni Go (tanpa FFmpeg)
  smtc.go                  Pembaca Windows SMTC dan timestamp timeline
  taskbar.go               Ikon taskbar dan tombol kontrol thumbnail Windows
  window.go                Wrapper jendela WebView2 transparan
  yt_chapters.go           Pencari chapter dan timestamp deskripsi video YouTube
  docs/                    Screenshot aplikasi untuk README
  web/                     Antarmuka overlay (index.html) dan pengaturan (settings.html)
```
### Download

Download `Lyrix-v1.0.0-windows-amd64.zip` from [Releases](https://github.com/fahroziii/Lyrix/releases).

---

## English

Lyrix floats song lyrics directly above other desktop windows. Empty space inside the window passes mouse clicks through to whatever sits behind it, while clicking directly on the lyric text activates playback controls, settings, and window dragging.

### Features

- Renders transparent always-on-top lyrics with text outline turned off by default (you can enable it in settings).
- Plays word-by-word karaoke fills for word-timed lyrics from LyricsPlus and BetterLyrics, and lights up full lines on their timestamp for line-synced `.lrc` files from LRCLIB or local `.lrc` files.
- Shows romanization below non-Latin lyrics (offline Revised Romanization for Korean Hangul, plus cached romanization for Japanese and Chinese).
- Reads playback metadata and timeline state from Windows SMTC (Spotify, YouTube, YouTube Music in browsers, and desktop media players) and Resona Desktop.
- Handles long YouTube compilation videos (8 minutes or longer) in two ways: it fetches YouTube chapters or description timestamps over HTTPS to calculate the song-relative position, and falls back to pure-Go Shazam audio recognition over Windows WASAPI loopback when a video has no timestamps.
- Displays `Title - Artist` on taskbar hover with Windows thumbnail Previous, Play/Pause, and Next controls.
- Saves per-song timing offsets (default `-0.5s`), cached `.lrc` files, and UI settings (font, size, colors, optional outline, romanization mode, and audio listen mode) inside the `Lyrix/` directory.
- Opens settings in a separate opaque window that you can drag around the screen.

### Requirements

- Windows 10 or Windows 11 (64-bit).
- Microsoft Edge WebView2 Runtime (pre-installed on Windows 11).
- Go `1.27.0` if building from source.

### Download and Run

1. Download `Lyrix-v1.0.0-windows-amd64.zip` from the [Releases](https://github.com/fahroziii/Lyrix/releases) page.
2. Extract the archive into a writable folder (for example `Documents\Lyrix`).
3. Run `Lyrix.exe`. Lyrix creates a `Lyrix/` folder next to the executable for `settings.json`, `offsets.json`, and cached lyrics.

### Test and Build

Run these PowerShell commands inside the `lyrix-go` folder:

```powershell
$env:CGO_ENABLED = "0"
go test -count=1 -v ./...
go build -ldflags="-H windowsgui -s -w" -o Lyrix.exe .
```

The repository includes `icon.ico` and `rsrc_windows_amd64.syso` so `go build` embeds the application and taskbar icon automatically without extra build tools.

### Antivirus and Audio Recognition Note

A locally built `Lyrix.exe` is unsigned. On PCs running standard Windows Defender, WASAPI loopback capture runs with no extra configuration.

Managed corporate environments running strict endpoint security (such as Kaspersky Endpoint Security) may block loopback audio capture for unsigned executables, feeding silence to the recognizer. Lyrix detects this state and displays a notice instead of waiting silently. Playback detection through SMTC, Resona Desktop, and YouTube chapters continues to work because none of them record audio.

### Folder Layout

```text
lyrix-go/
  audio_capture.go         Windows WASAPI loopback capture and packet-gap reset
  config.go                settings.json and offsets.json persistence inside Lyrix/
  icon.ico                 Multi-size application icon
  lyrics.go                LyricsPlus, BetterLyrics, LRCLIB fetchers and romanization
  lyrix_test.go            Unit and integration tests
  main.go                  Main loop, media source selection, and WebView2 bridge
  recognizer.go            Audio recognition state machine and seek handling
  resona.go                Resona Desktop state reader
  rsrc_windows_amd64.syso  Embedded Windows icon resource for go build
  shazam_client.go         HTTP client for audio fingerprint lookup
  shazam_sig.go            Pure-Go audio fingerprint generator (no FFmpeg)
  smtc.go                  Windows SMTC reader and timeline timestamp handling
  taskbar.go               Taskbar icon and Windows thumbnail toolbar buttons
  window.go                Transparent WebView2 window wrapper
  yt_chapters.go           YouTube chapter and description timestamp resolver
  docs/                    Application screenshots for README
  web/                     Overlay UI (index.html) and settings window (settings.html)
```

## Download

Download `Lyrix-v1.0.0-windows-amd64.zip` from [Releases](https://github.com/fahroziii/Lyrix/releases).
