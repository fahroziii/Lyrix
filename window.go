package main

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"reflect"
	"strconv"
	"sync"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
)

func init() {
	_ = os.Setenv("WEBVIEW2_DEFAULT_BACKGROUND_COLOR", "00000000")
}

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type wndMsg struct {
	Hwnd     uintptr
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	PtX      int32
	PtY      int32
	LPrivate uint32
}

type paintStruct struct {
	HDC         uintptr
	FErase      int32
	RcPaint     rect
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

var (
	modKernel32Win          = syscall.NewLazyDLL("kernel32.dll")
	procGetCurrentThreadID  = modKernel32Win.NewProc("GetCurrentThreadId")
	procGetModuleHandleW    = modKernel32Win.NewProc("GetModuleHandleW")
	procRegisterClassExW    = modUser32Main.NewProc("RegisterClassExW")
	procCreateWindowExW     = modUser32Main.NewProc("CreateWindowExW")
	procDestroyWindow       = modUser32Main.NewProc("DestroyWindow")
	procShowWindow          = modUser32Main.NewProc("ShowWindow")
	procUpdateWindow        = modUser32Main.NewProc("UpdateWindow")
	procSetFocus            = modUser32Main.NewProc("SetFocus")
	procDefWindowProcW      = modUser32Main.NewProc("DefWindowProcW")
	procBeginPaint          = modUser32Main.NewProc("BeginPaint")
	procEndPaint            = modUser32Main.NewProc("EndPaint")
	procGetMessageW         = modUser32Main.NewProc("GetMessageW")
	procTranslateMessage    = modUser32Main.NewProc("TranslateMessage")
	procDispatchMessageW    = modUser32Main.NewProc("DispatchMessageW")
	procPostQuitMessage     = modUser32Main.NewProc("PostQuitMessage")
	procPostMessageW        = modUser32Main.NewProc("PostMessageW")
	procPostThreadMessageW  = modUser32Main.NewProc("PostThreadMessageW")
	procIsDialogMessageW    = modUser32Main.NewProc("IsDialogMessageW")
	procLoadCursorW         = modUser32Main.NewProc("LoadCursorW")
	procGetWindowThreadPID  = modUser32Main.NewProc("GetWindowThreadProcessId")
	procGetWindow           = modUser32Main.NewProc("GetWindow")
	procGetCursorPos        = modUser32Main.NewProc("GetCursorPos")
	procScreenToClient      = modUser32Main.NewProc("ScreenToClient")
	procGetClientRect       = modUser32Main.NewProc("GetClientRect")
	procSetForegroundWindow = modUser32Main.NewProc("SetForegroundWindow")
	procGetDpiForWindow     = modUser32Main.NewProc("GetDpiForWindow")
	procSetWindowTextW      = modUser32Main.NewProc("SetWindowTextW")
)

func GetWindowDPI(hwnd uintptr) int {
	if hwnd != 0 && procGetDpiForWindow.Find() == nil {
		d, _, _ := procGetDpiForWindow.Call(hwnd)
		if d >= 72 && d <= 480 {
			return int(d)
		}
	}
	return 96
}

const (
	wmDestroy    = 0x0002
	wmMove       = 0x0003
	wmSize       = 0x0005
	wmActivate   = 0x0006
	wmPaint      = 0x000F
	wmQuit       = 0x0012
	wmEraseBkgnd = 0x0014
	wmMoving     = 0x0216
	wmApp        = 0x8000
	swShowNoAct  = 4
	swShow       = 5
	gwOwner      = 4
	idcArrow     = 32512
)

type ptPoint struct {
	X, Y int32
}

var (
	winCtxMu     sync.RWMutex
	winCtx       = map[uintptr]*WebWindow{}
	uiDispatchMu sync.Mutex
	uiDispatchQ  []func()
)

func getWebWindow(hwnd uintptr) *WebWindow {
	winCtxMu.RLock()
	defer winCtxMu.RUnlock()
	return winCtx[hwnd]
}

func setWebWindow(hwnd uintptr, w *WebWindow) {
	winCtxMu.Lock()
	defer winCtxMu.Unlock()
	if w == nil {
		delete(winCtx, hwnd)
	} else {
		winCtx[hwnd] = w
	}
}

type WebWindowOptions struct {
	Title         string
	X, Y          int
	Width, Height int
	DataPath      string
	BigIcon       uintptr
	SmallIcon     uintptr
	Owner         uintptr
	Transparent   bool
	QuitOnDestroy bool
}

type WebWindow struct {
	hwnd             uintptr
	mainThread       uintptr
	chromium         *edge.Chromium
	tbCreatedMsg     uintptr
	quitOnDestroy    bool
	clickThrough     bool
	lastTitle        string
	mu               sync.Mutex
	bindings         map[string]interface{}
	OnTaskbarCreated func()
	OnThumbClick     func(id uint32)
	OnRectChanged    func()
	OnActivate       func(active bool)
	OnClose          func()
	OnDestroy        func()
}

type rpcReq struct {
	ID     int               `json:"id"`
	Method string            `json:"method"`
	Params []json.RawMessage `json:"params"`
}

func jsonEscape(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

var webWindowWndProc = syscall.NewCallback(func(hwnd, msg, wp, lp uintptr) uintptr {
	w := getWebWindow(hwnd)
	if w != nil {
		if w.tbCreatedMsg != 0 && msg == w.tbCreatedMsg {
			if w.OnTaskbarCreated != nil {
				w.OnTaskbarCreated()
			}
			return 0
		}
		switch msg {
		case wmEraseBkgnd:
			return 1
		case wmPaint:
			var ps paintStruct
			_, _, _ = procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			_, _, _ = procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			return 0
		case wmMove, wmMoving:
			if w.chromium != nil {
				_ = w.chromium.NotifyParentWindowPositionChanged()
			}
			return 0
		case wmSize:
			if w.chromium != nil {
				w.chromium.Resize()
			}
			return 0
		case wmActivate:
			if w.OnActivate != nil {
				active := (wp & 0xFFFF) != 0
				go w.OnActivate(active)
			}
			return 0
		case wmNcLButtonDown:
			_, _, _ = procSetFocus.Call(hwnd)
			r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
			return r
		case wmExitSizeMove:
			if w.OnRectChanged != nil {
				go w.OnRectChanged()
			}
			return 0
		case wmCommand:
			hi := (wp >> 16) & 0xFFFF
			lo := wp & 0xFFFF
			if uintptr(hi) == uintptr(thbnClicked) && w.OnThumbClick != nil {
				w.OnThumbClick(uint32(lo))
				return 0
			}
		case wmClose:
			if w.OnClose != nil {
				w.OnClose()
			}
			_, _, _ = procDestroyWindow.Call(hwnd)
			return 0
		case wmDestroy:
			setWebWindow(hwnd, nil)
			if w.OnDestroy != nil {
				w.OnDestroy()
			}
			if w.quitOnDestroy {
				_, _, _ = procPostQuitMessage.Call(0)
			}
			return 0
		}
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
})

func NewWebWindow(opts WebWindowOptions) *WebWindow {
	smallIcon := opts.SmallIcon
	if smallIcon == 0 {
		smallIcon = opts.BigIcon
	}
	w := &WebWindow{
		quitOnDestroy: opts.QuitOnDestroy,
		clickThrough:  opts.Transparent,
		bindings:      map[string]interface{}{},
	}
	w.mainThread, _, _ = procGetCurrentThreadID.Call()
	w.tbCreatedMsg, _, _ = procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(syscall.StringToUTF16Ptr("TaskbarButtonCreated"))))

	var hInstance uintptr
	hInstance, _, _ = procGetModuleHandleW.Call(0)
	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)

	clsStr := "LyrixDialogWindow"
	if opts.Transparent {
		clsStr = "LyrixWebWindow"
	}
	className := syscall.StringToUTF16Ptr(clsStr)
	wc := wndClassExW{
		CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		LpfnWndProc:   webWindowWndProc,
		HInstance:     hInstance,
		HIcon:         opts.BigIcon,
		HIconSm:       smallIcon,
		HCursor:       cursor,
		HbrBackground: 0,
		LpszClassName: className,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	winName := syscall.StringToUTF16Ptr(opts.Title)
	exStyle := uintptr(wsExTopmost)
	if opts.Transparent {
		exStyle = uintptr(wsExTopmost | wsExLayered | wsExTransparent)
	}
	style := uintptr(wsPopup | wsClipChildren)

	hwnd, _, _ := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(winName)),
		style,
		uintptr(opts.X),
		uintptr(opts.Y),
		uintptr(opts.Width),
		uintptr(opts.Height),
		opts.Owner,
		0,
		hInstance,
		0,
	)
	if hwnd == 0 {
		return nil
	}
	w.hwnd = hwnd
	setWebWindow(hwnd, w)

	if opts.Transparent {
		_, _, _ = procSetLayeredWindowAttributes.Call(hwnd, 0, 255, lwaAlpha)
		margins := dwmMargins{-1, -1, -1, -1}
		_, _, _ = procDwmExtendFrame.Call(hwnd, uintptr(unsafe.Pointer(&margins)))
		_, _, _ = procShowWindow.Call(hwnd, swShowNoAct)
	} else {
		_, _, _ = procShowWindow.Call(hwnd, swShow)
		_, _, _ = procSetForegroundWindow.Call(hwnd)
	}
	_, _, _ = procUpdateWindow.Call(hwnd)

	chromium := edge.NewChromium()
	chromium.DataPath = opts.DataPath
	chromium.MessageCallback = w.handleMessage
	w.chromium = chromium

	if !chromium.Embed(hwnd) {
		_, _, _ = procDestroyWindow.Call(hwnd)
		return nil
	}

	if ctrl := chromium.GetController(); ctrl != nil {
		if ctrl2 := ctrl.GetICoreWebView2Controller2(); ctrl2 != nil {
			if opts.Transparent {
				_ = ctrl2.PutDefaultBackgroundColor(edge.COREWEBVIEW2_COLOR{A: 0, R: 0, G: 0, B: 0})
			} else {
				_ = ctrl2.PutDefaultBackgroundColor(edge.COREWEBVIEW2_COLOR{A: 255, R: 30, G: 30, B: 30})
			}
		}
	}
	if settings, err := chromium.GetSettings(); err == nil && settings != nil {
		_ = settings.PutAreDefaultContextMenusEnabled(false)
		_ = settings.PutAreDevToolsEnabled(false)
	}
	chromium.Resize()

	return w
}

func (w *WebWindow) HWND() uintptr {
	return w.hwnd
}

func (w *WebWindow) SetTitle(title string) {
	if w.hwnd == 0 || title == w.lastTitle {
		return
	}
	w.lastTitle = title
	p, err := syscall.UTF16PtrFromString(title)
	if err == nil {
		_, _, _ = procSetWindowTextW.Call(w.hwnd, uintptr(unsafe.Pointer(p)))
	}
}

func (w *WebWindow) BringToFront() {
	if w.hwnd != 0 {
		_, _, _ = procSetForegroundWindow.Call(w.hwnd)
	}
}

func (w *WebWindow) IsCursorInRects(rects []rect) bool {
	if len(rects) == 0 || w.hwnd == 0 {
		return false
	}
	var pt ptPoint
	ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	if ok == 0 {
		return false
	}
	ok, _, _ = procScreenToClient.Call(w.hwnd, uintptr(unsafe.Pointer(&pt)))
	if ok == 0 {
		return false
	}
	var cli rect
	ok, _, _ = procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&cli)))
	if ok == 0 || pt.X < cli.Left || pt.X >= cli.Right || pt.Y < cli.Top || pt.Y >= cli.Bottom {
		return false
	}
	for _, r := range rects {
		if pt.X >= r.Left && pt.X <= r.Right && pt.Y >= r.Top && pt.Y <= r.Bottom {
			return true
		}
	}
	return false
}

func (w *WebWindow) SetClickThrough(enable bool) {
	if w.clickThrough == enable {
		return
	}
	w.clickThrough = enable
	ex := getWindowLongPtr(w.hwnd, gwlExStyle)
	if enable {
		ex |= wsExTransparent
	} else {
		ex &^= wsExTransparent
	}
	setWindowLongPtr(w.hwnd, gwlExStyle, ex)
}

func (w *WebWindow) SetHtml(html string) {
	w.chromium.NavigateToString(html)
}

func (w *WebWindow) Eval(js string) {
	w.chromium.Eval(js)
}

func (w *WebWindow) Dispatch(f func()) {
	uiDispatchMu.Lock()
	uiDispatchQ = append(uiDispatchQ, f)
	uiDispatchMu.Unlock()
	_, _, _ = procPostThreadMessageW.Call(w.mainThread, wmApp, 0, 0)
}

func (w *WebWindow) Terminate() {
	_, _, _ = procPostQuitMessage.Call(0)
}

func (w *WebWindow) Close() {
	_, _, _ = procPostMessageW.Call(w.hwnd, wmClose, 0, 0)
}

func (w *WebWindow) Run() {
	var msg wndMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			return
		}
		if msg.Message == wmApp {
			uiDispatchMu.Lock()
			q := append([]func(){}, uiDispatchQ...)
			uiDispatchQ = nil
			uiDispatchMu.Unlock()
			for _, fn := range q {
				fn()
			}
			continue
		}
		if msg.Message == wmQuit {
			return
		}
		root, _, _ := procGetAncestor.Call(msg.Hwnd, gaRoot)
		if r, _, _ := procIsDialogMessageW.Call(root, uintptr(unsafe.Pointer(&msg))); r != 0 {
			continue
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func (w *WebWindow) Bind(name string, f interface{}) error {
	v := reflect.ValueOf(f)
	if v.Kind() != reflect.Func {
		return errors.New("only functions can be bound")
	}
	if n := v.Type().NumOut(); n > 2 {
		return errors.New("function may only return a value or a value+error")
	}
	w.mu.Lock()
	w.bindings[name] = f
	w.mu.Unlock()

	w.chromium.Init("(function() { var name = " + jsonEscape(name) + ";" + `
		var RPC = window._rpc = (window._rpc || {nextSeq: 1});
		window[name] = function() {
		  var seq = RPC.nextSeq++;
		  var promise = new Promise(function(resolve, reject) {
			RPC[seq] = {
			  resolve: resolve,
			  reject: reject,
			};
		  });
		  window.external.invoke(JSON.stringify({
			id: seq,
			method: name,
			params: Array.prototype.slice.call(arguments),
		  }));
		  return promise;
		}
	})()`)
	return nil
}

func (w *WebWindow) handleMessage(msg string) {
	var d rpcReq
	if err := json.Unmarshal([]byte(msg), &d); err != nil {
		log.Printf("invalid RPC message: %v", err)
		return
	}
	id := strconv.Itoa(d.ID)
	if res, err := w.callBinding(d); err != nil {
		w.Dispatch(func() {
			w.Eval("window._rpc[" + id + "].reject(" + jsonEscape(err.Error()) + "); window._rpc[" + id + "] = undefined")
		})
	} else if b, err := json.Marshal(res); err != nil {
		w.Dispatch(func() {
			w.Eval("window._rpc[" + id + "].reject(" + jsonEscape(err.Error()) + "); window._rpc[" + id + "] = undefined")
		})
	} else {
		w.Dispatch(func() {
			w.Eval("window._rpc[" + id + "].resolve(" + string(b) + "); window._rpc[" + id + "] = undefined")
		})
	}
}

func (w *WebWindow) callBinding(d rpcReq) (interface{}, error) {
	w.mu.Lock()
	f, ok := w.bindings[d.Method]
	w.mu.Unlock()
	if !ok {
		return nil, nil
	}

	v := reflect.ValueOf(f)
	isVariadic := v.Type().IsVariadic()
	numIn := v.Type().NumIn()
	if (isVariadic && len(d.Params) < numIn-1) || (!isVariadic && len(d.Params) != numIn) {
		return nil, errors.New("function arguments mismatch")
	}
	args := make([]reflect.Value, 0, len(d.Params))
	for i := range d.Params {
		var arg reflect.Value
		if isVariadic && i >= numIn-1 {
			arg = reflect.New(v.Type().In(numIn - 1).Elem())
		} else {
			arg = reflect.New(v.Type().In(i))
		}
		if err := json.Unmarshal(d.Params[i], arg.Interface()); err != nil {
			return nil, err
		}
		args = append(args, arg.Elem())
	}

	errorType := reflect.TypeOf((*error)(nil)).Elem()
	res := v.Call(args)
	switch len(res) {
	case 0:
		return nil, nil
	case 1:
		if res[0].Type().Implements(errorType) {
			if res[0].Interface() != nil {
				return nil, res[0].Interface().(error)
			}
			return nil, nil
		}
		return res[0].Interface(), nil
	case 2:
		if !res[1].Type().Implements(errorType) {
			return nil, errors.New("second return value must be an error")
		}
		if res[1].Interface() == nil {
			return res[0].Interface(), nil
		}
		return res[0].Interface(), res[1].Interface().(error)
	default:
		return nil, errors.New("unexpected number of return values")
	}
}
