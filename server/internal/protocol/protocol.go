// Package protocol defines the binary wire format shared by the game server,
// the browser client and the load bot.
//
// Every WebSocket frame carries exactly one message (no length prefix).
// All numbers are little-endian.
package protocol

import (
	"encoding/binary"
	"math"
)

// Client -> server message types.
const (
	MsgInput   = 0x01
	MsgPing    = 0x02
	MsgRespawn = 0x03
	MsgEat     = 0x04
	MsgStop    = 0x05
)

// Server -> client message types.
const (
	MsgWelcome     = 0x81
	MsgSnapshot    = 0x82
	MsgLeaderboard = 0x83
	MsgDeath       = 0x84
	MsgPong        = 0x85
	MsgError       = 0x86
	MsgRemoteDeath = 0x87
)

// Error codes.
const (
	ErrArenaFull  = 1
	ErrBadToken   = 2
	ErrBadMessage = 3
)

// Snake flags in a snapshot.
const (
	FlagBoost   = 1 << 0
	FlagSelf    = 1 << 1
	FlagStopped = 1 << 2
)

// Writer is a small helper for building binary messages.
type Writer struct {
	B []byte
}

func New(t byte) *Writer {
	return &Writer{B: []byte{t}}
}

// NewCap preallocates the message buffer. Snapshots are large and frequent;
// avoiding repeated slice growth is measurable at 1000 CCU.
func NewCap(t byte, capacity int) *Writer {
	b := make([]byte, 1, capacity)
	b[0] = t
	return &Writer{B: b}
}

func (w *Writer) U8(v uint8) { w.B = append(w.B, v) }

func (w *Writer) U16(v uint16) {
	w.B = binary.LittleEndian.AppendUint16(w.B, v)
}

func (w *Writer) U32(v uint32) {
	w.B = binary.LittleEndian.AppendUint32(w.B, v)
}

func (w *Writer) F32(v float32) {
	w.U32(math.Float32bits(v))
}

func (w *Writer) F64(v float64) {
	w.B = binary.LittleEndian.AppendUint64(w.B, math.Float64bits(v))
}

// Str writes a length-prefixed UTF-8 string (max 255 bytes).
func (w *Writer) Str(s string) {
	if len(s) > 255 {
		// Do not split a UTF-8 rune in half.
		cut := 255
		for cut > 0 && (s[cut]&0xC0) == 0x80 {
			cut--
		}
		s = s[:cut]
	}
	w.U8(uint8(len(s)))
	w.B = append(w.B, s...)
}

// Reader is used by tests and the load bot.
type Reader struct {
	B   []byte
	Off int
}

func (r *Reader) U8() uint8 {
	if r.Off >= len(r.B) {
		return 0
	}
	v := r.B[r.Off]
	r.Off++
	return v
}

func (r *Reader) U16() uint16 {
	if r.Off+2 > len(r.B) {
		r.Off = len(r.B)
		return 0
	}
	v := binary.LittleEndian.Uint16(r.B[r.Off:])
	r.Off += 2
	return v
}

func (r *Reader) U32() uint32 {
	if r.Off+4 > len(r.B) {
		r.Off = len(r.B)
		return 0
	}
	v := binary.LittleEndian.Uint32(r.B[r.Off:])
	r.Off += 4
	return v
}

func (r *Reader) F32() float32 {
	return math.Float32frombits(r.U32())
}

func (r *Reader) F64() float64 {
	if r.Off+8 > len(r.B) {
		r.Off = len(r.B)
		return 0
	}
	v := binary.LittleEndian.Uint64(r.B[r.Off:])
	r.Off += 8
	return math.Float64frombits(v)
}

func (r *Reader) Str() string {
	n := int(r.U8())
	if r.Off+n > len(r.B) {
		n = len(r.B) - r.Off
	}
	s := string(r.B[r.Off : r.Off+n])
	r.Off += n
	return s
}

// Quantize maps a world coordinate in [-radius, radius] to uint16.
func Quantize(v, radius float64) uint16 {
	if radius <= 0 {
		return 0
	}
	t := (v + radius) / (2 * radius)
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return uint16(t*65535 + 0.5)
}

// Dequantize maps a uint16 back to a world coordinate.
func Dequantize(q uint16, radius float64) float64 {
	return float64(q)/65535*(2*radius) - radius
}

// QuantizeAngle maps an angle in radians to uint16.
func QuantizeAngle(a float64) uint16 {
	a = math.Mod(a, 2*math.Pi)
	if a < 0 {
		a += 2 * math.Pi
	}
	return uint16(a/(2*math.Pi)*65535 + 0.5)
}

// DequantizeAngle maps a uint16 back to radians.
func DequantizeAngle(q uint16) float64 {
	return float64(q) / 65535 * 2 * math.Pi
}

// NormalizeAngle returns an angle in [0, 2*pi).
func NormalizeAngle(a float64) float64 {
	a = math.Mod(a, 2*math.Pi)
	if a < 0 {
		a += 2 * math.Pi
	}
	return a
}
