package main

import (
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	modCombase                   = syscall.NewLazyDLL("combase.dll")
	procRoInitialize             = modCombase.NewProc("RoInitialize")
	procRoUninitialize           = modCombase.NewProc("RoUninitialize")
	procRoGetActivationFactory   = modCombase.NewProc("RoGetActivationFactory")
	procWindowsCreateString      = modCombase.NewProc("WindowsCreateString")
	procWindowsDeleteString      = modCombase.NewProc("WindowsDeleteString")
	procWindowsGetStringRawBuf   = modCombase.NewProc("WindowsGetStringRawBuffer")
)

type winGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	iidIAsyncInfo          = winGUID{0x00000036, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidSessionMgrStatics   = winGUID{0x2050c4ee, 0x11a0, 0x57de, [8]byte{0xae, 0xd7, 0xc9, 0x7c, 0x70, 0x33, 0x82, 0x45}}
)

func comCall(obj uintptr, slot int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Pointer(vtbl + uintptr(slot)*unsafe.Sizeof(uintptr(0))))
	all := make([]uintptr, 0, len(args)+1)
	all = append(all, obj)
	all = append(all, args...)
	ret, _, _ := syscall.SyscallN(fn, all...)
	return ret
}

func comRelease(obj uintptr) {
	if obj != 0 {
		comCall(obj, 2)
	}
}

func createHString(s string) uintptr {
	u16 := syscall.StringToUTF16(s)
	var hs uintptr
	// exclude trailing NUL
	hr, _, _ := procWindowsCreateString.Call(uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1), uintptr(unsafe.Pointer(&hs)))
	if hr != 0 {
		return 0
	}
	return hs
}

func deleteHString(hs uintptr) {
	if hs != 0 {
		_, _, _ = procWindowsDeleteString.Call(hs)
	}
}

func hstringToGo(hs uintptr) string {
	if hs == 0 {
		return ""
	}
	var length uint32
	ptr, _, _ := procWindowsGetStringRawBuf.Call(hs, uintptr(unsafe.Pointer(&length)))
	if ptr == 0 || length == 0 {
		return ""
	}
	buf := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), length)
	return syscall.UTF16ToString(buf)
}

func awaitAsyncOp(op uintptr) (uintptr, bool) {
	if op == 0 {
		return 0, false
	}
	defer comRelease(op)

	var asyncInfo uintptr
	hr := comCall(op, 0, uintptr(unsafe.Pointer(&iidIAsyncInfo)), uintptr(unsafe.Pointer(&asyncInfo)))
	if hr != 0 || asyncInfo == 0 {
		return 0, false
	}
	defer func() {
		comCall(asyncInfo, 10) // Close
		comRelease(asyncInfo)
	}()

	deadline := time.Now().Add(2500 * time.Millisecond)
	for {
		var status int32
		hr = comCall(asyncInfo, 7, uintptr(unsafe.Pointer(&status))) // get_Status
		if hr != 0 {
			return 0, false
		}
		if status != 0 { // 0 = Started
			if status != 1 { // 1 = Completed
				return 0, false
			}
			break
		}
		if time.Now().After(deadline) {
			return 0, false
		}
		time.Sleep(5 * time.Millisecond)
	}

	var result uintptr
	hr = comCall(op, 8, uintptr(unsafe.Pointer(&result))) // GetResults
	if hr != 0 {
		return 0, false
	}
	return result, true
}

func awaitAsyncActionBool(op uintptr) bool {
	if op == 0 {
		return false
	}
	defer comRelease(op)

	var asyncInfo uintptr
	hr := comCall(op, 0, uintptr(unsafe.Pointer(&iidIAsyncInfo)), uintptr(unsafe.Pointer(&asyncInfo)))
	if hr != 0 || asyncInfo == 0 {
		return false
	}
	defer func() {
		comCall(asyncInfo, 10)
		comRelease(asyncInfo)
	}()

	deadline := time.Now().Add(2000 * time.Millisecond)
	for {
		var status int32
		hr = comCall(asyncInfo, 7, uintptr(unsafe.Pointer(&status)))
		if hr != 0 {
			return false
		}
		if status != 0 {
			return status == 1
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type smtcReqKind int

const (
	smtcPollReq smtcReqKind = iota
	smtcCmdReq
	smtcStopReq
)

type smtcReq struct {
	kind  smtcReqKind
	cmd   string
	reply chan *MediaState
}

type SMTCClient struct {
	reqCh chan smtcReq
}

func NewSMTCClient() *SMTCClient {
	c := &SMTCClient{
		reqCh: make(chan smtcReq, 8),
	}
	go c.worker()
	return c
}

func (c *SMTCClient) Poll() *MediaState {
	ch := make(chan *MediaState, 1)
	c.reqCh <- smtcReq{kind: smtcPollReq, reply: ch}
	return <-ch
}

func (c *SMTCClient) Command(cmd string) {
	c.reqCh <- smtcReq{kind: smtcCmdReq, cmd: cmd}
}

func (c *SMTCClient) Close() {
	c.reqCh <- smtcReq{kind: smtcStopReq}
}

func (c *SMTCClient) worker() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	_, _, _ = procRoInitialize.Call(1) // RO_INIT_MULTITHREADED
	defer procRoUninitialize.Call()

	var (
		mgr             uintptr
		session         uintptr
		currentAppID    string
		cachedTitle     string
		cachedArtist    string
		lastPropsCheck  time.Time
		lastSessionScan time.Time
		lastPosTicks    int64 = -1
		anchorTs        float64
	)

	const propsInterval = 1 * time.Second

	cleanupAll := func() {
		comRelease(session)
		session = 0
		comRelease(mgr)
		mgr = 0
	}
	defer cleanupAll()

	requestMgr := func() uintptr {
		hs := createHString("Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager")
		if hs == 0 {
			return 0
		}
		defer deleteHString(hs)

		var factory uintptr
		hr, _, _ := procRoGetActivationFactory.Call(hs, uintptr(unsafe.Pointer(&iidSessionMgrStatics)), uintptr(unsafe.Pointer(&factory)))
		if hr != 0 || factory == 0 {
			return 0
		}
		defer comRelease(factory)

		var op uintptr
		hr = comCall(factory, 6, uintptr(unsafe.Pointer(&op))) // RequestAsync
		if hr != 0 || op == 0 {
			return 0
		}
		res, ok := awaitAsyncOp(op)
		if !ok {
			return 0
		}
		return res
	}

	isSessionPlaying := func(sess uintptr) bool {
		if sess == 0 {
			return false
		}
		var pb uintptr
		hr := comCall(sess, 9, uintptr(unsafe.Pointer(&pb))) // GetPlaybackInfo
		if hr != 0 || pb == 0 {
			return false
		}
		defer comRelease(pb)
		var status int32
		hr = comCall(pb, 7, uintptr(unsafe.Pointer(&status))) // get_PlaybackStatus
		if hr != 0 {
			return false
		}
		return status == 4
	}

	getSessionAppID := func(sess uintptr) string {
		if sess == 0 {
			return ""
		}
		var hs uintptr
		hr := comCall(sess, 6, uintptr(unsafe.Pointer(&hs))) // get_SourceAppUserModelId
		if hr != 0 || hs == 0 {
			return ""
		}
		defer deleteHString(hs)
		return hstringToGo(hs)
	}

	pickSession := func(m uintptr) uintptr {
		if m == 0 {
			return 0
		}
		var vec uintptr
		hr := comCall(m, 7, uintptr(unsafe.Pointer(&vec))) // GetSessions
		if hr == 0 && vec != 0 {
			defer comRelease(vec)
			var size uint32
			if comCall(vec, 7, uintptr(unsafe.Pointer(&size))) == 0 { // get_Size
				for i := uint32(0); i < size; i++ {
					var s uintptr
					if comCall(vec, 6, uintptr(i), uintptr(unsafe.Pointer(&s))) == 0 && s != 0 { // GetAt
						if isSessionPlaying(s) {
							return s
						}
						comRelease(s)
					}
				}
			}
		}
		var cur uintptr
		if comCall(m, 6, uintptr(unsafe.Pointer(&cur))) == 0 && cur != 0 { // GetCurrentSession
			return cur
		}
		return 0
	}

	pollOnce := func() *MediaState {
		now := time.Now()
		needScan := session == 0
		if !needScan && now.Sub(lastSessionScan) >= time.Second {
			if !isSessionPlaying(session) {
				needScan = true
			}
		}

		if needScan {
			lastSessionScan = now
			if mgr == 0 {
				mgr = requestMgr()
			}
			if mgr != 0 {
				newSess := pickSession(mgr)
				newAppID := getSessionAppID(newSess)
				if newAppID != currentAppID || (newSess == 0) != (session == 0) {
					cachedTitle = ""
					cachedArtist = ""
					lastPropsCheck = time.Time{}
					lastPosTicks = -1
					anchorTs = 0
					currentAppID = newAppID
				}
				comRelease(session)
				session = newSess
			}
		}

		if session == 0 {
			return nil
		}

		// Read timestamp + timeline + playback synchronously BEFORE any async metadata wait
		tsNow := float64(time.Now().UnixNano()) / 1e9

		var tl uintptr
		if comCall(session, 8, uintptr(unsafe.Pointer(&tl))) != 0 || tl == 0 { // GetTimelineProperties
			comRelease(session)
			session = 0
			mgr = 0
			currentAppID = ""
			cachedTitle = ""
			cachedArtist = ""
			lastPropsCheck = time.Time{}
			lastPosTicks = -1
			anchorTs = 0
			return nil
		}
		const winEpochDiffTicks int64 = 116444736000000000
		var posTicks, endTicks, lastUpdTicks int64
		comCall(tl, 10, uintptr(unsafe.Pointer(&posTicks)))              // get_Position
		comCall(tl, 7, uintptr(unsafe.Pointer(&endTicks)))               // get_EndTime
		updHr := comCall(tl, 11, uintptr(unsafe.Pointer(&lastUpdTicks))) // get_LastUpdatedTime
		comRelease(tl)

		isPlaying := isSessionPlaying(session)
		posSec := float64(posTicks) / 1e7
		durSec := int(endTicks / 1e7)

		if !isPlaying {
			lastPosTicks = posTicks
			anchorTs = tsNow
		} else if updHr == 0 && lastUpdTicks > winEpochDiffTicks {
			updSec := float64(lastUpdTicks-winEpochDiffTicks) / 1e7
			if updSec <= tsNow+2.0 && tsNow-updSec < 14400 {
				lastPosTicks = posTicks
				anchorTs = updSec
			} else if lastPosTicks < 0 || posTicks != lastPosTicks {
				lastPosTicks = posTicks
				anchorTs = tsNow
			}
		} else if lastPosTicks < 0 || posTicks != lastPosTicks {
			lastPosTicks = posTicks
			anchorTs = tsNow
		}

		title := cachedTitle
		artist := cachedArtist
		if time.Since(lastPropsCheck) >= propsInterval {
			var op uintptr
			hr := comCall(session, 7, uintptr(unsafe.Pointer(&op))) // TryGetMediaPropertiesAsync
			lastPropsCheck = time.Now()
			if hr == 0 && op != 0 {
				if props, ok := awaitAsyncOp(op); ok && props != 0 {
					var hTitle, hArtist uintptr
					if comCall(props, 6, uintptr(unsafe.Pointer(&hTitle))) == 0 && hTitle != 0 {
						title = hstringToGo(hTitle)
						deleteHString(hTitle)
					}
					if comCall(props, 9, uintptr(unsafe.Pointer(&hArtist))) == 0 && hArtist != 0 {
						artist = hstringToGo(hArtist)
						deleteHString(hArtist)
					}
					comRelease(props)
					if title != cachedTitle || artist != cachedArtist {
						anchorTs = tsNow
					}
					cachedTitle = title
					cachedArtist = artist
				}
			}
		}

		if title == "" {
			return nil
		}

		lat := 0.0
		if strings.Contains(strings.ToLower(currentAppID), "spotify") {
			lat = SpotifyLatency
		}

		return &MediaState{
			HasSession: true,
			IsPlaying:  isPlaying,
			Title:      title,
			Artist:     artist,
			Duration:   durSec,
			Position:   posSec,
			Timestamp:  anchorTs,
			Source:     "smtc",
			Latency:    lat,
		}
	}

	runCmd := func(cmd string) {
		if mgr == 0 {
			mgr = requestMgr()
		}
		s := pickSession(mgr)
		if s == 0 {
			return
		}
		defer comRelease(s)

		var slot int
		switch cmd {
		case "pp":
			slot = 20 // TryTogglePlayPauseAsync
		case "n":
			slot = 16 // TrySkipNextAsync
		case "p":
			slot = 17 // TrySkipPreviousAsync
		default:
			return
		}
		var op uintptr
		if comCall(s, slot, uintptr(unsafe.Pointer(&op))) == 0 && op != 0 {
			_ = awaitAsyncActionBool(op)
		}
	}

	for req := range c.reqCh {
		switch req.kind {
		case smtcPollReq:
			req.reply <- pollOnce()
		case smtcCmdReq:
			runCmd(req.cmd)
		case smtcStopReq:
			return
		}
	}
}
