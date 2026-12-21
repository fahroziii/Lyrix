package main

import (
	"encoding/binary"
	"errors"
	"math"
	"os"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
)

const (
	targetSampleRate   = 16000
	ringSeconds        = 12
	ringCap            = targetSampleRate * ringSeconds
	activeRMSThreshold = 0.0012
	silenceGapSeconds  = 0.8
)

type AudioCapture struct {
	mu            sync.Mutex
	ring          []int16
	writePos      int
	totalWritten  int64
	lastSampleTs  float64
	lastRMS       float64
	isActive      bool
	audioBlocked  bool
	silenceSince  time.Time
	hadLongSilent bool
	pendingTrans  bool

	stopCh   chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
}

func NewAudioCapture() *AudioCapture {
	ac := &AudioCapture{
		ring:   make([]int16, ringCap),
		stopCh: make(chan struct{}),
	}
	ac.wg.Add(1)
	go ac.loop()
	return ac
}

func (ac *AudioCapture) Close() {
	ac.stopOnce.Do(func() {
		close(ac.stopCh)
	})
	ac.wg.Wait()
}

func (ac *AudioCapture) IsAudioActive() bool {
	ac.mu.Lock()
	defer ac.mu.Unlock()
	return ac.isActive
}

func (ac *AudioCapture) IsAudioBlocked() bool {
	ac.mu.Lock()
	defer ac.mu.Unlock()
	return ac.audioBlocked
}

func (ac *AudioCapture) setBlocked(v bool) {
	ac.mu.Lock()
	ac.audioBlocked = v
	ac.mu.Unlock()
}

func (ac *AudioCapture) LastRMS() float64 {
	ac.mu.Lock()
	defer ac.mu.Unlock()
	return ac.lastRMS
}

func (ac *AudioCapture) ConsumeTransition() bool {
	ac.mu.Lock()
	defer ac.mu.Unlock()
	if ac.pendingTrans {
		ac.pendingTrans = false
		return true
	}
	return false
}

// Snapshot returns up to `dur` of recent 16kHz mono PCM samples along with
// the Unix timestamp corresponding to samples[0], current RMS, and ok.
func (ac *AudioCapture) Snapshot(dur time.Duration) ([]int16, float64, float64, bool) {
	need := int(dur.Seconds() * targetSampleRate)
	if need <= 0 {
		return nil, 0, 0, false
	}
	if need > ringCap {
		need = ringCap
	}

	ac.mu.Lock()
	defer ac.mu.Unlock()
	if ac.totalWritten < int64(need) || ac.lastSampleTs == 0 {
		return nil, 0, ac.lastRMS, false
	}
	out := make([]int16, need)
	start := (ac.writePos - need + ringCap) % ringCap
	if start+need <= ringCap {
		copy(out, ac.ring[start:start+need])
	} else {
		first := ringCap - start
		copy(out[:first], ac.ring[start:])
		copy(out[first:], ac.ring[:need-first])
	}
	startTs := ac.lastSampleTs - float64(need)/float64(targetSampleRate)
	return out, startTs, ac.lastRMS, true
}

func (ac *AudioCapture) ResetBuffer() {
	ac.mu.Lock()
	ac.writePos = 0
	ac.totalWritten = 0
	ac.lastSampleTs = 0
	ac.pendingTrans = false
	ac.mu.Unlock()
}

func (ac *AudioCapture) pushMono16k(samples []int16, rms float64, now time.Time) {
	ac.mu.Lock()
	defer ac.mu.Unlock()

	nowSec := float64(now.UnixNano()) / 1e9
	chunkDur := float64(len(samples)) / float64(targetSampleRate)
	if ac.lastSampleTs > 0 && (nowSec-ac.lastSampleTs-chunkDur) > 0.35 {
		ac.writePos = 0
		ac.totalWritten = 0
	}

	for _, s := range samples {
		ac.ring[ac.writePos] = s
		ac.writePos = (ac.writePos + 1) % ringCap
		ac.totalWritten++
	}
	ac.lastSampleTs = nowSec
	ac.lastRMS = rms

	active := rms >= activeRMSThreshold
	if !active {
		if ac.silenceSince.IsZero() {
			ac.silenceSince = now
		} else if now.Sub(ac.silenceSince).Seconds() >= silenceGapSeconds {
			ac.hadLongSilent = true
		}
		ac.isActive = false
	} else {
		if ac.hadLongSilent {
			ac.pendingTrans = true
			ac.hadLongSilent = false
		}
		ac.silenceSince = time.Time{}
		ac.isActive = true
		ac.audioBlocked = false
	}
}

func (ac *AudioCapture) markSilent(now time.Time) {
	ac.mu.Lock()
	defer ac.mu.Unlock()
	ac.lastRMS = 0
	ac.isActive = false
	if ac.silenceSince.IsZero() {
		ac.silenceSince = now
	} else if now.Sub(ac.silenceSince).Seconds() >= silenceGapSeconds {
		ac.hadLongSilent = true
	}
}

func (ac *AudioCapture) loop() {
	defer ac.wg.Done()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	_ = ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED)
	defer ole.CoUninitialize()

	for {
		select {
		case <-ac.stopCh:
			return
		default:
		}
		err := ac.runDeviceSession()
		if err == nil {
			return
		}
		ac.markSilent(time.Now())
		select {
		case <-ac.stopCh:
			return
		case <-time.After(1 * time.Second):
		}
	}
}

// --- Windows 10/11 Process Loopback (ActivateAudioInterfaceAsync + VAD\Process_Loopback) ---

var (
	modMmdevapi                      = syscall.NewLazyDLL("mmdevapi.dll")
	procActivateAudioInterfaceAsync  = modMmdevapi.NewProc("ActivateAudioInterfaceAsync")
	loopbackHandlerMap               sync.Map
	loopbackHandlerVtbl              [4]uintptr
)

type processLoopbackReq struct {
	ch  chan struct{}
	cli *wca.IAudioClient
	hr  int32
}

type processLoopbackHandler struct {
	vtbl *uintptr
}

func init() {
	loopbackHandlerVtbl[0] = syscall.NewCallback(func(this, riid, ppv uintptr) uintptr {
		if ppv != 0 {
			*(*uintptr)(unsafe.Pointer(ppv)) = this
		}
		return 0
	})
	loopbackHandlerVtbl[1] = syscall.NewCallback(func(this uintptr) uintptr { return 1 })
	loopbackHandlerVtbl[2] = syscall.NewCallback(func(this uintptr) uintptr { return 1 })
	loopbackHandlerVtbl[3] = syscall.NewCallback(func(this, op uintptr) uintptr {
		v, ok := loopbackHandlerMap.Load(this)
		if !ok || op == 0 {
			return 0
		}
		req := v.(*processLoopbackReq)
		vt := *(*[4]uintptr)(unsafe.Pointer(*(*uintptr)(unsafe.Pointer(op))))
		var actHr int32
		var unk uintptr
		_, _, _ = syscall.SyscallN(vt[3], op, uintptr(unsafe.Pointer(&actHr)), uintptr(unsafe.Pointer(&unk)))
		req.hr = actHr
		if actHr == 0 && unk != 0 {
			req.cli = (*wca.IAudioClient)(unsafe.Pointer(unk))
		}
		close(req.ch)
		return 0
	})
}

func activateProcessLoopbackClient() (*wca.IAudioClient, *wca.WAVEFORMATEX, error) {
	if err := procActivateAudioInterfaceAsync.Find(); err != nil {
		return nil, nil, err
	}

	type processLoopbackParams struct {
		TargetProcessId     uint32
		ProcessLoopbackMode uint32
	}
	type activationParams struct {
		ActivationType        uint32
		ProcessLoopbackParams processLoopbackParams
	}
	type propVariantBlob struct {
		Vt   uint16
		Res1 uint16
		Res2 uint16
		Res3 uint16
		Cb   uint32
		Pad  uint32
		Data uintptr
	}

	actParams := activationParams{
		ActivationType: 1, // AUDIOCLIENT_ACTIVATION_TYPE_PROCESS_LOOPBACK
		ProcessLoopbackParams: processLoopbackParams{
			TargetProcessId:     uint32(os.Getpid()),
			ProcessLoopbackMode: 1, // PROCESS_LOOPBACK_MODE_EXCLUDE_TARGET_PROCESS_TREE
		},
	}
	pv := propVariantBlob{
		Vt:   65, // VT_BLOB
		Cb:   uint32(unsafe.Sizeof(actParams)),
		Data: uintptr(unsafe.Pointer(&actParams)),
	}

	req := &processLoopbackReq{ch: make(chan struct{})}
	handler := &processLoopbackHandler{vtbl: &loopbackHandlerVtbl[0]}
	key := uintptr(unsafe.Pointer(handler))
	loopbackHandlerMap.Store(key, req)
	defer loopbackHandlerMap.Delete(key)

	devPath := syscall.StringToUTF16Ptr("VAD\\Process_Loopback")
	var asyncOp uintptr
	hr, _, _ := procActivateAudioInterfaceAsync.Call(
		uintptr(unsafe.Pointer(devPath)),
		uintptr(unsafe.Pointer(wca.IID_IAudioClient)),
		uintptr(unsafe.Pointer(&pv)),
		key,
		uintptr(unsafe.Pointer(&asyncOp)),
	)
	if int32(hr) < 0 {
		return nil, nil, ole.NewError(hr)
	}
	if asyncOp != 0 {
		defer func() {
			vt := *(*[3]uintptr)(unsafe.Pointer(*(*uintptr)(unsafe.Pointer(asyncOp))))
			_, _, _ = syscall.SyscallN(vt[2], asyncOp) // Release
		}()
	}

	select {
	case <-req.ch:
	case <-time.After(3 * time.Second):
		return nil, nil, errors.New("process loopback activation timeout")
	}
	if req.hr != 0 || req.cli == nil {
		return nil, nil, ole.NewError(uintptr(uint32(req.hr)))
	}

	wfx := &wca.WAVEFORMATEX{
		WFormatTag:      1,
		NChannels:       2,
		NSamplesPerSec:  48000,
		WBitsPerSample:  16,
		NBlockAlign:     4,
		NAvgBytesPerSec: 48000 * 4,
	}
	if err := req.cli.Initialize(wca.AUDCLNT_SHAREMODE_SHARED, wca.AUDCLNT_STREAMFLAGS_LOOPBACK, 10000000, 0, wfx, nil); err != nil {
		req.cli.Release()
		return nil, nil, err
	}
	return req.cli, wfx, nil
}

func activateEndpointLoopbackClient() (*wca.IAudioClient, *wca.WAVEFORMATEX, func(), error) {
	var enumerator *wca.IMMDeviceEnumerator
	if err := wca.CoCreateInstance(wca.CLSID_MMDeviceEnumerator, 0, wca.CLSCTX_ALL, wca.IID_IMMDeviceEnumerator, &enumerator); err != nil {
		return nil, nil, nil, err
	}
	defer enumerator.Release()

	var device *wca.IMMDevice
	if err := enumerator.GetDefaultAudioEndpoint(wca.ERender, wca.EMultimedia, &device); err != nil {
		return nil, nil, nil, err
	}
	defer device.Release()

	var client *wca.IAudioClient
	if err := device.Activate(wca.IID_IAudioClient, wca.CLSCTX_ALL, nil, &client); err != nil {
		return nil, nil, nil, err
	}

	var wfx *wca.WAVEFORMATEX
	if err := client.GetMixFormat(&wfx); err != nil {
		client.Release()
		return nil, nil, nil, err
	}
	if wfx == nil {
		client.Release()
		return nil, nil, nil, errors.New("nil mix format")
	}

	if err := client.Initialize(wca.AUDCLNT_SHAREMODE_SHARED, wca.AUDCLNT_STREAMFLAGS_LOOPBACK, 10000000, 0, wfx, nil); err != nil {
		ole.CoTaskMemFree(uintptr(unsafe.Pointer(wfx)))
		client.Release()
		return nil, nil, nil, err
	}
	return client, wfx, func() { ole.CoTaskMemFree(uintptr(unsafe.Pointer(wfx))) }, nil
}

func ProbeWASAPILoopback() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	_ = ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED)
	defer ole.CoUninitialize()

	if cli, _, cleanup, err := activateEndpointLoopbackClient(); err == nil {
		if cleanup != nil {
			cleanup()
		}
		cli.Release()
		return nil
	}
	cli, _, err := activateProcessLoopbackClient()
	if err == nil {
		cli.Release()
		return nil
	}
	return err
}

func detectFloatFormat(wfx *wca.WAVEFORMATEX) (isFloat bool, bytesPerSample int) {
	bytesPerSample = int(wfx.WBitsPerSample) / 8
	switch wfx.WFormatTag {
	case 3:
		return true, bytesPerSample
	case 1:
		return false, bytesPerSample
	case 0xFFFE:
		if wfx.CbSize >= 22 {
			subTag := *(*uint32)(unsafe.Add(unsafe.Pointer(wfx), 24))
			if subTag == 3 {
				return true, bytesPerSample
			}
			if subTag == 1 {
				return false, bytesPerSample
			}
		}
	}
	return wfx.WBitsPerSample == 32, bytesPerSample
}

func (ac *AudioCapture) runDeviceSession() error {
	var client *wca.IAudioClient
	var wfx *wca.WAVEFORMATEX
	var cleanupWfx func()
	var usingFallback bool
	var fallbackStarted time.Time

	var epErr error
	client, wfx, cleanupWfx, epErr = activateEndpointLoopbackClient()
	if epErr != nil {
		var fbErr error
		client, wfx, fbErr = activateProcessLoopbackClient()
		if fbErr != nil {
			ac.setBlocked(true)
			return fbErr
		}
		usingFallback = true
		fallbackStarted = time.Now()
	} else {
		ac.setBlocked(false)
	}
	defer func() {
		if cleanupWfx != nil {
			cleanupWfx()
		}
		client.Release()
	}()

	inRate := int(wfx.NSamplesPerSec)
	channels := int(wfx.NChannels)
	blockAlign := int(wfx.NBlockAlign)
	isFloat, bps := detectFloatFormat(wfx)

	var capClient *wca.IAudioCaptureClient
	if err := client.GetService(wca.IID_IAudioCaptureClient, &capClient); err != nil {
		return err
	}
	defer capClient.Release()

	if err := client.Start(); err != nil {
		return err
	}
	defer client.Stop()

	if inRate <= 0 || channels <= 0 || blockAlign <= 0 {
		return errors.New("invalid mix format dimensions")
	}

	step := float64(inRate) / float64(targetSampleRate)
	var resamplePos float64
	var monoBuf []float32
	var out16k []int16

	tick := time.NewTicker(8 * time.Millisecond)
	defer tick.Stop()

	lastActiveCheck := time.Now()

	for {
		select {
		case <-ac.stopCh:
			return nil
		case <-tick.C:
			var packetFrames uint32
			if err := capClient.GetNextPacketSize(&packetFrames); err != nil {
				return err
			}
			now := time.Now()
			if packetFrames == 0 {
				if now.Sub(lastActiveCheck) >= 150*time.Millisecond {
					ac.markSilent(now)
					lastActiveCheck = now
				}
				if usingFallback && !ac.IsAudioActive() && time.Since(fallbackStarted) >= 2*time.Second {
					ac.setBlocked(true)
				}
				continue
			}

			monoBuf = monoBuf[:0]
			var sumSq float64
			var sumCnt int

			for packetFrames > 0 {
				var dataPtr *byte
				var numFrames, flags uint32
				var dev64, qpc64 uint64
				if err := capClient.GetBuffer(&dataPtr, &numFrames, &flags, &dev64, &qpc64); err != nil {
					return err
				}

				if numFrames > 0 {
					if flags&wca.AUDCLNT_BUFFERFLAGS_SILENT != 0 || dataPtr == nil {
						for i := uint32(0); i < numFrames; i++ {
							monoBuf = append(monoBuf, 0)
							sumCnt++
						}
					} else {
						byteLen := int(numFrames) * blockAlign
						raw := unsafe.Slice(dataPtr, byteLen)
						for f := 0; f < int(numFrames); f++ {
							base := f * blockAlign
							var acc float32
							for c := 0; c < channels; c++ {
								off := base + c*bps
								if off+bps > len(raw) {
									break
								}
								var sample float32
								if isFloat && bps == 4 {
									bits := binary.LittleEndian.Uint32(raw[off : off+4])
									sample = math.Float32frombits(bits)
								} else if !isFloat && bps == 2 {
									v := int16(binary.LittleEndian.Uint16(raw[off : off+2]))
									sample = float32(v) / 32768.0
								} else if !isFloat && bps == 4 {
									v := int32(binary.LittleEndian.Uint32(raw[off : off+4]))
									sample = float32(v) / 2147483648.0
								}
								acc += sample
							}
							mono := acc / float32(channels)
							monoBuf = append(monoBuf, mono)
							sumSq += float64(mono) * float64(mono)
							sumCnt++
						}
					}
				}

				if err := capClient.ReleaseBuffer(numFrames); err != nil {
					return err
				}
				if err := capClient.GetNextPacketSize(&packetFrames); err != nil {
					return err
				}
			}

			if len(monoBuf) > 0 {
				out16k = out16k[:0]
				for resamplePos < float64(len(monoBuf)-1) {
					idx := int(resamplePos)
					frac := float32(resamplePos - float64(idx))
					val := monoBuf[idx]*(1-frac) + monoBuf[idx+1]*frac
					if val > 1.0 {
						val = 1.0
					} else if val < -1.0 {
						val = -1.0
					}
					out16k = append(out16k, int16(val*32767.0))
					resamplePos += step
				}
				resamplePos -= float64(len(monoBuf))
				if resamplePos < 0 {
					resamplePos = 0
				}

				rms := 0.0
				if sumCnt > 0 {
					rms = math.Sqrt(sumSq / float64(sumCnt))
				}
				if len(out16k) > 0 {
					ac.pushMono16k(out16k, rms, time.Now())
					lastActiveCheck = time.Now()
				}
			}
			if usingFallback && !ac.IsAudioActive() && time.Since(fallbackStarted) >= 2*time.Second {
				ac.setBlocked(true)
			}
		}
	}
}
