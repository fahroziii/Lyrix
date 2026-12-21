package main

import (
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

const (
	btnPrevID      uint32 = 1001
	btnPlayPauseID uint32 = 1002
	btnNextID      uint32 = 1003
	thbIcon        uint32 = 0x2
	thbTooltip     uint32 = 0x4
	thbFlags       uint32 = 0x8
	thbfEnabled    uint32 = 0x0
	thbnClicked    uint32 = 0x1800
)

type ThumbButton struct {
	DwMask  uint32
	ID      uint32
	Bitmap  uint32
	Icon    uintptr
	Tip     [260]uint16
	Flags   uint32
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

var (
	modOle32Tb               = syscall.NewLazyDLL("ole32.dll")
	modGdi32Tb               = syscall.NewLazyDLL("gdi32.dll")
	modUser32Tb              = syscall.NewLazyDLL("user32.dll")
	modShell32Tb             = syscall.NewLazyDLL("shell32.dll")
	procCoInitializeEx       = modOle32Tb.NewProc("CoInitializeEx")
	procCoCreateInstance     = modOle32Tb.NewProc("CoCreateInstance")
	procCreateDIBSection     = modGdi32Tb.NewProc("CreateDIBSection")
	procCreateBitmap         = modGdi32Tb.NewProc("CreateBitmap")
	procDeleteObject         = modGdi32Tb.NewProc("DeleteObject")
	procCreateIconIndirect   = modUser32Tb.NewProc("CreateIconIndirect")
	procDestroyIcon          = modUser32Tb.NewProc("DestroyIcon")
	procExtractIconExW       = modShell32Tb.NewProc("ExtractIconExW")
	procRtlMoveMemory        = modKernel32.NewProc("RtlMoveMemory")

	clsidTaskbarList = winGUID{0x56FDF344, 0xFD6D, 0x11d0, [8]byte{0x95, 0x8A, 0x00, 0x60, 0x97, 0xC9, 0xA0, 0x90}}
	iidITaskbarList3 = winGUID{0xea1afb91, 0x9e28, 0x4b86, [8]byte{0x90, 0xe9, 0x9e, 0x9f, 0x8a, 0x5e, 0xef, 0xaf}}
)

func parseHexRGB(hexStr string) (r, g, b uint8) {
	s := strings.TrimPrefix(strings.TrimSpace(hexStr), "#")
	if len(s) != 6 {
		return 226, 131, 43
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 226, 131, 43
	}
	return uint8((v >> 16) & 0xFF), uint8((v >> 8) & 0xFF), uint8(v & 0xFF)
}

// 2x2 supersampled icon rasterizer -> 32x32 BGRA
func renderIconBGRA(kind string, hexColor string) []byte {
	const sz = 32
	const ss = 64
	rCol, gCol, bCol := parseHexRGB(hexColor)
	buf := make([]byte, ss*ss)

	setPx := func(x, y int) {
		if x >= 0 && x < ss && y >= 0 && y < ss {
			buf[y*ss+x] = 255
		}
	}
	fillRect := func(x0, y0, x1, y1 int) {
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				setPx(x, y)
			}
		}
	}
	fillCircle := func(cx, cy, rad float64) {
		r2 := rad * rad
		for y := int(cy-rad) - 1; y <= int(cy+rad)+1; y++ {
			for x := int(cx-rad) - 1; x <= int(cx+rad)+1; x++ {
				dx := float64(x) - cx
				dy := float64(y) - cy
				if dx*dx+dy*dy <= r2 {
					setPx(x, y)
				}
			}
		}
	}
	drawThickLine := func(x0, y0, x1, y1, rad float64) {
		steps := int(math.Hypot(x1-x0, y1-y0)*2) + 1
		for i := 0; i <= steps; i++ {
			t := float64(i) / float64(steps)
			fillCircle(x0+(x1-x0)*t, y0+(y1-y0)*t, rad)
		}
	}
	fillTriangle := func(ax, ay, bx, by, cx, cy float64) {
		minX := int(math.Min(ax, math.Min(bx, cx))) - 1
		maxX := int(math.Max(ax, math.Max(bx, cx))) + 1
		minY := int(math.Min(ay, math.Min(by, cy))) - 1
		maxY := int(math.Max(ay, math.Max(by, cy))) + 1
		sign := func(px, py, x1, y1, x2, y2 float64) float64 {
			return (px-x2)*(y1-y2) - (x1-x2)*(py-y2)
		}
		for y := minY; y <= maxY; y++ {
			for x := minX; x <= maxX; x++ {
				px, py := float64(x)+0.5, float64(y)+0.5
				d1 := sign(px, py, ax, ay, bx, by)
				d2 := sign(px, py, bx, by, cx, cy)
				d3 := sign(px, py, cx, cy, ax, ay)
				hasNeg := (d1 < 0) || (d2 < 0) || (d3 < 0)
				hasPos := (d1 > 0) || (d2 > 0) || (d3 > 0)
				if !(hasNeg && hasPos) {
					setPx(x, y)
				}
			}
		}
	}

	switch kind {
	case "play":
		fillTriangle(16, 10, 52, 32, 16, 54)
	case "pause":
		fillRect(16, 12, 26, 52)
		fillRect(38, 12, 48, 52)
	case "prev":
		fillRect(12, 14, 17, 50)
		fillTriangle(50, 12, 22, 32, 50, 52)
	case "next":
		fillTriangle(14, 12, 42, 32, 14, 52)
		fillRect(47, 14, 52, 50)
	case "app":
		// Music note (two circles + stems + beam)
		for y := 40; y <= 56; y++ {
			for x := 8; x <= 26; x++ {
				if (float64(x)-17)*(float64(x)-17) + (float64(y)-48)*(float64(y)-48) <= 64 {
					setPx(x, y)
				}
			}
		}
		for y := 34; y <= 52; y++ {
			for x := 38; x <= 56; x++ {
				if (float64(x)-47)*(float64(x)-47) + (float64(y)-43)*(float64(y)-43) <= 64 {
					setPx(x, y)
				}
			}
		}
		drawThickLine(23, 47, 23, 14, 3.0)
		drawThickLine(53, 42, 53, 9, 3.0)
		drawThickLine(23, 14, 53, 9, 4.2)
	}

	// Downsample 64x64 -> 32x32 premultiplied-safe BGRA
	out := make([]byte, sz*sz*4)
	for y := 0; y < sz; y++ {
		for x := 0; x < sz; x++ {
			a := (int(buf[(y*2)*ss+(x*2)]) +
				int(buf[(y*2)*ss+(x*2+1)]) +
				int(buf[(y*2+1)*ss+(x*2)]) +
				int(buf[(y*2+1)*ss+(x*2+1)])) / 4
			idx := (y*sz + x) * 4
			out[idx+0] = bCol
			out[idx+1] = gCol
			out[idx+2] = rCol
			out[idx+3] = uint8(a)
		}
	}
	return out
}

func CreateHICONFromSVGKind(kind, hexColor string) uintptr {
	const sz = 32
	bgra := renderIconBGRA(kind, hexColor)
	bmi := bitmapInfoHeader{
		Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		Width:       sz,
		Height:      -sz,
		Planes:      1,
		BitCount:    32,
		Compression: 0,
	}
	var bitsPtr uintptr
	hcolor, _, _ := procCreateDIBSection.Call(0, uintptr(unsafe.Pointer(&bmi)), 0, uintptr(unsafe.Pointer(&bitsPtr)), 0, 0)
	if hcolor == 0 || bitsPtr == 0 {
		return 0
	}
	procRtlMoveMemory.Call(bitsPtr, uintptr(unsafe.Pointer(&bgra[0])), uintptr(len(bgra)))
	hmask, _, _ := procCreateBitmap.Call(sz, sz, 1, 1, 0)

	ii := iconInfo{
		FIcon:    1,
		HbmMask:  hmask,
		HbmColor: hcolor,
	}
	hicon, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	procDeleteObject.Call(hcolor)
	if hmask != 0 {
		procDeleteObject.Call(hmask)
	}
	return hicon
}

func LoadExeIcons() (uintptr, uintptr) {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return 0, 0
	}
	p, err := syscall.UTF16PtrFromString(exe)
	if err != nil {
		return 0, 0
	}
	var big, small uintptr
	n, _, _ := procExtractIconExW.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&big)), uintptr(unsafe.Pointer(&small)), 1)
	if n == 0 || n == ^uintptr(0) {
		return 0, 0
	}
	return big, small
}

type TaskbarControls struct {
	ptr         uintptr
	added       bool
	icons       map[string]uintptr
	lastPlaying *bool
	lastColor   string
	lastTip     string
}

func NewTaskbarControls() *TaskbarControls {
	t := &TaskbarControls{icons: make(map[string]uintptr)}
	_, _, _ = procCoInitializeEx.Call(0, 2) // COINIT_APARTMENTTHREADED
	var ptr uintptr
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidTaskbarList)),
		0,
		1, // CLSCTX_INPROC_SERVER
		uintptr(unsafe.Pointer(&iidITaskbarList3)),
		uintptr(unsafe.Pointer(&ptr)),
	)
	if hr == 0 && ptr != 0 {
		if comCall(ptr, 3) == 0 { // HrInit
			t.ptr = ptr
		} else {
			comRelease(ptr)
		}
	}
	return t
}

func (t *TaskbarControls) destroyIcons() {
	for _, h := range t.icons {
		if h != 0 {
			procDestroyIcon.Call(h)
		}
	}
	t.icons = make(map[string]uintptr)
}

func (t *TaskbarControls) rebuildIcons(color string) {
	t.destroyIcons()
	t.icons["prev"] = CreateHICONFromSVGKind("prev", color)
	t.icons["play"] = CreateHICONFromSVGKind("play", color)
	t.icons["pause"] = CreateHICONFromSVGKind("pause", color)
	t.icons["next"] = CreateHICONFromSVGKind("next", color)
}

func setTipUTF16(dst *[260]uint16, s string) {
	u16 := syscall.StringToUTF16(s)
	n := len(u16)
	if n > len(dst) {
		n = len(dst)
	}
	copy(dst[:], u16[:n])
	dst[len(dst)-1] = 0
}

func (t *TaskbarControls) makeButtons(isPlaying bool) [3]ThumbButton {
	var btns [3]ThumbButton
	ppIcon := t.icons["play"]
	ppTip := "Putar"
	if isPlaying {
		ppIcon = t.icons["pause"]
		ppTip = "Jeda"
	}
	mask := thbIcon | thbTooltip | thbFlags

	btns[0].DwMask = mask
	btns[0].ID = btnPrevID
	btns[0].Icon = t.icons["prev"]
	setTipUTF16(&btns[0].Tip, "Sebelumnya")
	btns[0].Flags = thbfEnabled

	btns[1].DwMask = mask
	btns[1].ID = btnPlayPauseID
	btns[1].Icon = ppIcon
	setTipUTF16(&btns[1].Tip, ppTip)
	btns[1].Flags = thbfEnabled

	btns[2].DwMask = mask
	btns[2].ID = btnNextID
	btns[2].Icon = t.icons["next"]
	setTipUTF16(&btns[2].Tip, "Selanjutnya")
	btns[2].Flags = thbfEnabled

	return btns
}

func (t *TaskbarControls) EnsureAdded(hwnd uintptr, isPlaying bool, color string) bool {
	if t.ptr == 0 || hwnd == 0 {
		return false
	}
	if t.added {
		return true
	}
	if len(t.icons) == 0 || t.lastColor != color {
		t.rebuildIcons(color)
	}
	btns := t.makeButtons(isPlaying)
	hr := comCall(t.ptr, 15, hwnd, 3, uintptr(unsafe.Pointer(&btns[0]))) // ThumbBarAddButtons
	if hr == 0 {
		t.added = true
		p := isPlaying
		t.lastPlaying = &p
		t.lastColor = color
		return true
	}
	return false
}

func (t *TaskbarControls) ResetAdded() {
	t.added = false
	t.lastTip = ""
}

func (t *TaskbarControls) UpdateState(hwnd uintptr, isPlaying bool, color string) {
	if !t.added || t.ptr == 0 || hwnd == 0 {
		return
	}
	if t.lastPlaying != nil && *t.lastPlaying == isPlaying && t.lastColor == color {
		return
	}
	if len(t.icons) == 0 || t.lastColor != color {
		t.rebuildIcons(color)
	}
	btns := t.makeButtons(isPlaying)
	if comCall(t.ptr, 16, hwnd, 3, uintptr(unsafe.Pointer(&btns[0]))) == 0 { // ThumbBarUpdateButtons
		p := isPlaying
		t.lastPlaying = &p
		t.lastColor = color
	}
}

func (t *TaskbarControls) SetTooltip(hwnd uintptr, text string) {
	if !t.added || t.ptr == 0 || hwnd == 0 || text == t.lastTip {
		return
	}
	tip, _ := syscall.UTF16PtrFromString(text)
	if comCall(t.ptr, 19, hwnd, uintptr(unsafe.Pointer(tip))) == 0 { // SetThumbnailTooltip
		t.lastTip = text
	}
}

func (t *TaskbarControls) Cleanup() {
	t.destroyIcons()
	if t.ptr != 0 {
		comRelease(t.ptr)
		t.ptr = 0
	}
	t.added = false
}
