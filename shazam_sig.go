package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"math"
	"math/cmplx"
	"sort"
)

const (
	shazamDataURIPrefix = "data:audio/vnd.shazam.sig;base64,"
	shazamFFTSize       = 2048
	shazamHopSize       = 128
	shazamRingBufLen    = 256
	shazamNumBins       = 1025
)

var hannWindow [shazamFFTSize]float64

func init() {
	// Equivalent to np.hanning(2050)[1:-1]
	for i := 0; i < shazamFFTSize; i++ {
		hannWindow[i] = 0.5 * (1.0 - math.Cos(2.0*math.Pi*float64(i+1)/2049.0))
	}
}

func fftInPlace(buf []complex128) {
	n := len(buf)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			buf[i], buf[j] = buf[j], buf[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		half := size >> 1
		angle := -2.0 * math.Pi / float64(size)
		wStep := cmplx.Rect(1, angle)
		for start := 0; start < n; start += size {
			w := complex(1, 0)
			for k := 0; k < half; k++ {
				u := buf[start+k]
				t := w * buf[start+k+half]
				buf[start+k] = u + t
				buf[start+k+half] = u - t
				w *= wStep
			}
		}
	}
}

type shazamPeak struct {
	fftPass  uint32
	mag      uint16
	corrBin  uint16
}

type ShazamSignatureGenerator struct {
	sampleRing    [shazamFFTSize]int16
	samplePos     int
	sampleWritten int

	fftOutputs    [shazamRingBufLen][shazamNumBins]float64
	fftPos        int
	fftWritten    int

	spreadOutputs [shazamRingBufLen][shazamNumBins]float64
	spreadPos     int
	spreadWritten int

	numSamples uint32
	bands      [4][]shazamPeak
	totalPeaks int
	fftScratch []complex128
}

func NewShazamSignatureGenerator() *ShazamSignatureGenerator {
	return &ShazamSignatureGenerator{
		fftScratch: make([]complex128, shazamFFTSize),
	}
}

func (g *ShazamSignatureGenerator) Feed(samples16k []int16, maxSeconds float64, maxPeaks int) {
	if maxSeconds <= 0 {
		maxSeconds = 4.5
	}
	if maxPeaks <= 0 {
		maxPeaks = 255
	}
	for off := 0; off+shazamHopSize <= len(samples16k); off += shazamHopSize {
		secs := float64(g.numSamples) / float64(targetSampleRate)
		if secs >= maxSeconds && g.totalPeaks >= maxPeaks {
			break
		}
		g.processChunk(samples16k[off : off+shazamHopSize])
	}
}

func (g *ShazamSignatureGenerator) PeakCount() int {
	return g.totalPeaks
}

func (g *ShazamSignatureGenerator) DurationMs() int {
	return int(float64(g.numSamples) * 1000.0 / float64(targetSampleRate))
}

func (g *ShazamSignatureGenerator) processChunk(chunk []int16) {
	g.numSamples += uint32(len(chunk))
	g.doFFT(chunk)
	g.doPeakSpreading()
	if g.spreadWritten >= 46 {
		g.doPeakRecognition()
	}
}

func (g *ShazamSignatureGenerator) doFFT(chunk []int16) {
	for _, s := range chunk {
		g.sampleRing[g.samplePos] = s
		g.samplePos = (g.samplePos + 1) % shazamFFTSize
	}
	g.sampleWritten += len(chunk)

	for i := 0; i < shazamFFTSize; i++ {
		s := g.sampleRing[(g.samplePos+i)%shazamFFTSize]
		g.fftScratch[i] = complex(float64(s)*hannWindow[i], 0)
	}
	fftInPlace(g.fftScratch)

	slot := &g.fftOutputs[g.fftPos]
	for b := 0; b < shazamNumBins; b++ {
		c := g.fftScratch[b]
		mag2 := (real(c)*real(c) + imag(c)*imag(c)) / float64(1<<17)
		if mag2 < 1e-10 {
			mag2 = 1e-10
		}
		slot[b] = mag2
	}
	g.fftPos = (g.fftPos + 1) % shazamRingBufLen
	g.fftWritten++
}

func (g *ShazamSignatureGenerator) doPeakSpreading() {
	origin := g.fftOutputs[(g.fftPos-1+shazamRingBufLen)%shazamRingBufLen]
	var spread [shazamNumBins]float64
	spread = origin

	for pos := 0; pos < shazamNumBins; pos++ {
		if pos < shazamNumBins-2 {
			m := spread[pos]
			if spread[pos+1] > m {
				m = spread[pos+1]
			}
			if spread[pos+2] > m {
				m = spread[pos+2]
			}
			spread[pos] = m
		}

		maxVal := spread[pos]
		for _, off := range []int{-1, -3, -6} {
			idx := (g.spreadPos + off + shazamRingBufLen) % shazamRingBufLen
			if g.spreadOutputs[idx][pos] > maxVal {
				maxVal = g.spreadOutputs[idx][pos]
			} else {
				g.spreadOutputs[idx][pos] = maxVal
			}
		}
	}

	g.spreadOutputs[g.spreadPos] = spread
	g.spreadPos = (g.spreadPos + 1) % shazamRingBufLen
	g.spreadWritten++
}

func (g *ShazamSignatureGenerator) doPeakRecognition() {
	fftM46 := &g.fftOutputs[(g.fftPos-46+shazamRingBufLen)%shazamRingBufLen]
	sprM49 := &g.spreadOutputs[(g.spreadPos-49+shazamRingBufLen)%shazamRingBufLen]

	freqOffsets := []int{-10, -7, -4, -3, 1, 2, 5, 8}
	timeOffsets := []int{-53, -45, 165, 172, 179, 186, 193, 200, 214, 221, 228, 235, 242, 249}

	const minPeak = 1.0 / 64.0
	for bin := 10; bin < 1015; bin++ {
		v := fftM46[bin]
		if v < minPeak || v < sprM49[bin-1] {
			continue
		}

		maxNbr := 0.0
		for _, noff := range freqOffsets {
			if sprM49[bin+noff] > maxNbr {
				maxNbr = sprM49[bin+noff]
			}
		}
		if v <= maxNbr {
			continue
		}

		maxAdj := maxNbr
		for _, toff := range timeOffsets {
			idx := (g.spreadPos + toff + shazamRingBufLen) % shazamRingBufLen
			if g.spreadOutputs[idx][bin-1] > maxAdj {
				maxAdj = g.spreadOutputs[idx][bin-1]
			}
		}
		if v <= maxAdj {
			continue
		}

		fftNum := uint32(g.spreadWritten - 46)
		pm := math.Log(math.Max(minPeak, v))*1477.3 + 6144.0
		pmBefore := math.Log(math.Max(minPeak, fftM46[bin-1]))*1477.3 + 6144.0
		pmAfter := math.Log(math.Max(minPeak, fftM46[bin+1]))*1477.3 + 6144.0

		pv1 := pm*2.0 - pmBefore - pmAfter
		if pv1 <= 0 {
			continue
		}
		pv2 := (pmAfter - pmBefore) * 32.0 / pv1
		corrBin := float64(bin*64) + pv2
		if corrBin < 0 || corrBin > 65535 {
			continue
		}

		freqHz := corrBin * (float64(targetSampleRate) / 2.0 / 1024.0 / 64.0)
		var bandIdx int
		switch {
		case freqHz < 250:
			continue
		case freqHz < 520:
			bandIdx = 0
		case freqHz < 1450:
			bandIdx = 1
		case freqHz < 3500:
			bandIdx = 2
		case freqHz <= 5500:
			bandIdx = 3
		default:
			continue
		}

		magU16 := uint16(0)
		if pm > 0 {
			if pm > 65535 {
				magU16 = 65535
			} else {
				magU16 = uint16(pm)
			}
		}

		g.bands[bandIdx] = append(g.bands[bandIdx], shazamPeak{
			fftPass: fftNum,
			mag:     magU16,
			corrBin: uint16(corrBin),
		})
		g.totalPeaks++
	}
}

func (g *ShazamSignatureGenerator) EncodeBinary() []byte {
	var contents bytes.Buffer

	for band := 0; band < 4; band++ {
		peaks := g.bands[band]
		if len(peaks) == 0 {
			continue
		}
		sort.SliceStable(peaks, func(i, j int) bool {
			return peaks[i].fftPass < peaks[j].fftPass
		})

		var pbuf bytes.Buffer
		var curPass uint32
		for _, pk := range peaks {
			if pk.fftPass < curPass {
				continue
			}
			if pk.fftPass-curPass >= 255 {
				pbuf.WriteByte(0xFF)
				_ = binary.Write(&pbuf, binary.LittleEndian, pk.fftPass)
				curPass = pk.fftPass
			}
			pbuf.WriteByte(byte(pk.fftPass - curPass))
			_ = binary.Write(&pbuf, binary.LittleEndian, pk.mag)
			_ = binary.Write(&pbuf, binary.LittleEndian, pk.corrBin)
			curPass = pk.fftPass
		}

		_ = binary.Write(&contents, binary.LittleEndian, uint32(0x60030040+band))
		_ = binary.Write(&contents, binary.LittleEndian, uint32(pbuf.Len()))
		contents.Write(pbuf.Bytes())
		if rem := pbuf.Len() % 4; rem != 0 {
			for k := 0; k < 4-rem; k++ {
				contents.WriteByte(0)
			}
		}
	}

	sizeMinusHeader := uint32(contents.Len() + 8)
	shiftedSampleRateID := uint32(3) << 27 // 16000 Hz = enum value 3
	fixedVal := uint32((15 << 19) + 0x40000)
	numSamplesAdj := uint32(float64(g.numSamples) + float64(targetSampleRate)*0.24)

	var out bytes.Buffer
	writeHeader := func(crcVal uint32) {
		_ = binary.Write(&out, binary.LittleEndian, uint32(0xCAFE2580)) // magic1
		_ = binary.Write(&out, binary.LittleEndian, crcVal)              // crc32
		_ = binary.Write(&out, binary.LittleEndian, sizeMinusHeader)     // size_minus_header
		_ = binary.Write(&out, binary.LittleEndian, uint32(0x94119C00))  // magic2
		_ = binary.Write(&out, binary.LittleEndian, uint32(0))           // void1[0]
		_ = binary.Write(&out, binary.LittleEndian, uint32(0))           // void1[1]
		_ = binary.Write(&out, binary.LittleEndian, uint32(0))           // void1[2]
		_ = binary.Write(&out, binary.LittleEndian, shiftedSampleRateID) // shifted_sample_rate_id
		_ = binary.Write(&out, binary.LittleEndian, uint32(0))           // void2[0]
		_ = binary.Write(&out, binary.LittleEndian, uint32(0))           // void2[1]
		_ = binary.Write(&out, binary.LittleEndian, numSamplesAdj)       // number_samples_plus_divided_sample_rate
		_ = binary.Write(&out, binary.LittleEndian, fixedVal)            // fixed_value
	}

	writeHeader(0)
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x40000000))
	_ = binary.Write(&out, binary.LittleEndian, sizeMinusHeader)
	out.Write(contents.Bytes())

	raw := out.Bytes()
	sum := crc32.ChecksumIEEE(raw[8:])
	binary.LittleEndian.PutUint32(raw[4:8], sum)
	return raw
}

func (g *ShazamSignatureGenerator) EncodeURI() string {
	return shazamDataURIPrefix + base64.StdEncoding.EncodeToString(g.EncodeBinary())
}
