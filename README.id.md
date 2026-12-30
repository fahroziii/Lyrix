<div align="center">

<img src="docs/icon.png" alt="Lyrix" width="96"/>

# Lyrix

**Lirik melayang di atas desktop Windows kamu. Transparan, tembus klik, dan sinkron.**

[![Release](https://img.shields.io/github/v/release/fahroziii/Lyrix?style=flat-square)](https://github.com/fahroziii/Lyrix/releases/latest)
[![Downloads](https://img.shields.io/github/downloads/fahroziii/Lyrix/total?style=flat-square)](https://github.com/fahroziii/Lyrix/releases)
![Platform](https://img.shields.io/badge/Windows-10%20%7C%2011-0078D6?style=flat-square)
![Go](https://img.shields.io/badge/Go-1.27-00ADD8?style=flat-square&logo=go&logoColor=white)

<p>
  <a href="https://github.com/fahroziii/Lyrix/releases/latest">
    <img src="https://img.shields.io/badge/Unduh_Versi_Terbaru-Windows_x64-e2832b?style=for-the-badge&labelColor=24292e&logo=github&logoColor=white" alt="Unduh versi terbaru untuk Windows" height="38"/>
  </a>
  <br/>
  <sub><code>Lyrix.exe</code> siap pakai sudah ada di dalam <code>.zip</code> — tidak perlu <code>git clone</code> atau build.</sub>
</p>

<a href="README.md">English</a> · <b>Bahasa Indonesia</b>

<p>
  <a href="#fitur">Fitur</a> ·
  <a href="#screenshot">Screenshot</a> ·
  <a href="#mulai-cepat">Mulai Cepat</a> ·
  <a href="#cara-pakai">Cara Pakai</a> ·
  <a href="#build-dari-source">Build dari Source</a> ·
  <a href="#privasi">Privasi</a> ·
  <a href="#troubleshooting">Troubleshooting</a>
</p>

</div>

https://github.com/user-attachments/assets/bf317525-d81e-49c8-b01a-bdca3bd8d516

---

Lyrix menampilkan lirik lagu yang sedang diputar di atas aplikasi lain tanpa mengganggu kerja. Area kosong bisa diklik tembus; klik teks liriknya untuk memunculkan kontrol. Dibuat dengan **Go** dan **WebView2**, hasilnya satu file `.exe` sekitar 8 MB, tanpa FFmpeg dan tanpa compiler C.
<br><br>
<p align="center">
  <a href="https://github.com/fahroziii/Lyrix/releases/latest">
    <img src="https://img.shields.io/badge/Unduh_Versi_Terbaru-Windows_x64-e2832b?style=for-the-badge&labelColor=24292e&logo=github&logoColor=white" alt="Unduh versi terbaru untuk Windows" height="38"/>
  </a>
  <br/>
  <sub><code>Lyrix.exe</code> siap pakai sudah ada di dalam <code>.zip</code> — tidak perlu <code>git clone</code> atau build.</sub>
</p>

## Fitur

- 🎤 **Karaoke per kata** untuk lirik bertag kata, dan per baris untuk `.lrc` biasa.
- 🔄 **Ganti Lirik**: pindah ke versi lain (hingga 8 kandidat) kalau lirik yang muncul kurang pas.
- 🌏 **Romanisasi** Korea, Jepang, Mandarin, dan Arab; tampil di bawah lirik asli atau menggantikannya.
- 🎧 **Pengenalan audio** ala Shazam (murni Go) untuk kompilasi YouTube atau radio.
- 🪟 **Integrasi taskbar**: judul saat hover, plus tombol Previous, Play/Pause, dan Next.
- 🎨 **Bisa dikustomisasi**: font, ukuran, warna, garis tepi opsional, dan offset waktu per lagu.
- 🌐 **Antarmuka dua bahasa**: Bahasa Indonesia dan English.
- ⬆️ **Update dari dalam aplikasi** lewat GitHub Releases.

## Screenshot

<h3 align="center">✨ Overlay Transparan</h3>
<p align="center">Lirik melayang di atas desktop tanpa menghalangi klik di belakangnya.</p>
<p align="center"><img src="docs/overlay-transparent.png" alt="Overlay Transparan" width="609"/></p>

<br/>

<h3 align="center">🎛️ Kontrol di Atas Lirik</h3>
<p align="center">Klik teks lirik untuk mengatur offset, mengganti lirik, dan memutar lagu.</p>
<p align="center"><img src="docs/overlay-controls.png" alt="Kontrol di Atas Lirik" width="609"/></p>

<br/>

<h3 align="center">🪟 Integrasi Taskbar</h3>
<p align="center">Arahkan kursor ke ikon taskbar untuk melihat judul dan tombol pemutaran.</p>
<p align="center"><img src="docs/taskbar-hover.png" alt="Integrasi Taskbar" width="360"/></p>

<br/>

<h3 align="center">⚙️ Pengaturan</h3>
<p align="center">Atur font, warna, dan lirik sesuai selera.</p>
<p align="center"><img src="docs/settings.png" alt="Pengaturan" width="420"/></p>

## Mulai Cepat

**Kebutuhan:** Windows 10/11 (64-bit) dan [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/) (sudah bawaan di Windows 11).

1. Unduh file `windows-amd64.zip` dari [Releases](https://github.com/fahroziii/Lyrix/releases/latest) — **`Lyrix.exe` siap pakai sudah ada di dalamnya**, tidak perlu `git clone` atau instal Go.
2. Ekstrak ke folder yang bisa ditulisi, misalnya `Documents\Lyrix`.
3. Jalankan `Lyrix.exe`, lalu putar lagu.

> [!NOTE]
> `Lyrix.exe` tidak bertanda tangan digital, jadi Windows SmartScreen atau antivirus bisa menampilkan peringatan.

## Cara Pakai

| Aksi | Caranya |
|---|---|
| Tampilkan kontrol | Klik teks lirik |
| Ubah ukuran jendela | Tarik sudut bawah |
| Lirik terlalu cepat/lambat | Tombol **Cepat (-)** / **Lambat (+)** (default `-0.5s`) |
| Pakai file lirik sendiri | **Open .lrc** |
| Lirik salah | **Ganti Lirik** |
| Kenali lagu dari audio | **Dengarkan** |
| Ganti tampilan atau bahasa | Ikon ⚙️ Pengaturan |

### Sumber media

Spotify, YouTube, YouTube Music, dan pemutar lain yang mendukung **Windows SMTC**, serta **Resona Desktop**. Untuk video kompilasi YouTube (8 menit ke atas), Lyrix membaca chapter atau timestamp di deskripsi; kalau tidak ada, beralih ke pengenalan audio.

### Urutan pencarian lirik

```mermaid
flowchart LR
    A[Lagu terdeteksi] --> B[LyricsPlus]
    B -->|tanpa timing per kata| C[BetterLyrics]
    C -->|tidak ada hasil| D[LRCLIB]
```

Jika LyricsPlus atau BetterLyrics hanya punya timing per baris, hasil itu dipakai sebelum mencoba LRCLIB.

### Data lokal

Folder `Lyrix/` dibuat di sebelah `.exe`, berisi `settings.json`, `offsets.json`, dan cache lirik.

## Build dari Source

Butuh **Go 1.27.0**. Jalankan di PowerShell:

```powershell
git clone https://github.com/fahroziii/Lyrix.git
cd Lyrix
$env:CGO_ENABLED = "0"
go test -count=1 -v ./...
go build -ldflags="-H windowsgui -s -w" -o Lyrix.exe .
```

Ikon sudah tertanam lewat `rsrc_windows_amd64.syso`, tanpa alat tambahan.

<details>
<summary><b>Struktur proyek</b></summary>

```text
main.go            Loop utama, pemilihan sumber media, jembatan WebView2
lyrics.go          Pengambilan lirik dan romanisasi
smtc.go            Pembaca Windows SMTC
resona.go          Pembaca state Resona Desktop
yt_chapters.go     Chapter dan timestamp YouTube
audio_capture.go   Tangkap audio WASAPI loopback
recognizer.go      State machine pengenalan lagu
shazam_sig.go      Generator sidik jari audio
shazam_client.go   Klien HTTP pengenalan lagu
window.go          Jendela WebView2 transparan
taskbar.go         Ikon dan tombol taskbar
updater.go         Cek dan pasang update
config.go          Pengaturan dan offset
lyrix_test.go      Pengujian
web/               UI overlay dan pengaturan
docs/              Screenshot dan ikon
```

</details>

<details>
<summary><b>Merilis versi baru</b></summary>

Agar update otomatis mengenali rilis:

1. Naikkan `AppVersion` di `updater.go`.
2. Pakai tag semver, misalnya `1.2.0`.
3. Lampirkan `Lyrix-v1.2.0-windows-amd64.zip` yang berisi `Lyrix.exe`.

</details>

## Privasi

Lyrix terhubung ke layanan berikut sesuai fitur yang dipakai:

| Layanan | Untuk |
|---|---|
| LyricsPlus, BetterLyrics, LRCLIB | Mencari lirik (judul dan artis) |
| Google Translate | Romanisasi (baris lirik) |
| YouTube | Chapter dan deskripsi video |
| Shazam | Pengenalan lagu (sidik jari audio) |
| GitHub | Cek dan unduh update |

Penangkapan audio bisa dimatikan di **Pengaturan**.

## Troubleshooting

<details>
<summary><b>Pengenalan audio tidak jalan di komputer kantor</b></summary>

Antivirus yang ketat (misalnya Kaspersky Endpoint Security) bisa memblokir loopback audio untuk `.exe` unsigned, sehingga yang terbaca hanya hening. Lyrix akan menampilkan pemberitahuan. Deteksi lewat SMTC, Resona, dan chapter YouTube tetap berjalan.

</details>

## Kontribusi

Laporan bug dan ide fitur silakan lewat [Issues](https://github.com/fahroziii/Lyrix/issues). Untuk pull request, pastikan `go test ./...` lolos.

## Kredit

[LRCLIB](https://lrclib.net) · LyricsPlus · BetterLyrics · [go-webview2](https://github.com/jchv/go-webview2) · [go-wca](https://github.com/moutend/go-wca) · [go-ole](https://github.com/go-ole/go-ole)

Hak cipta lirik milik pemiliknya masing-masing. Lyrix tidak berafiliasi dengan Spotify, YouTube, atau Shazam.
