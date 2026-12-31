// Package protocol defines the binary wire format shared by the game server,
// the browser client and the load bot.
//
// Every WebSocket frame carries exactly one message (no length prefix).
// All numbers are little-endian.
package protocol

import (
	"encoding/binary"
	"math"
	"sync"
)

// Snapshot buffers are recycled: the arena takes one per snapshot and the
// connection writer returns it after the frame is on the wire. At 10 000
// snapshots per second this removes most of the garbage the server makes.
var bufPool = sync.Pool{New: func() any {
	b := make([]byte, 0, 4096)
	return &b
}}

// GetBuffer returns an empty pooled buffer.
func GetBuffer() []byte { return (*bufPool.Get().(*[]byte))[:0] }

// PutBuffer recycles b. The caller must not use b afterwards.
func PutBuffer(b []byte) {
	if cap(b) == 0 || cap(b) > 64<<10 {
		return
	}
	b = b[:0]
	bufPool.Put(&b)
}

// IsPooled reports whether a message type is built on a pooled buffer and
// owned by exactly one receiver (snapshots only; broadcast messages are
// shared between sessions and must never be recycled).
func IsPooled(msg []byte) bool { return len(msg) > 0 && msg[0] == MsgSnapshot }

// ProtocolVersion is bumped on every incompatible wire change. The client
// sends it in Hello and the server announces it in Welcome; on mismatch the
// server closes the socket asking the player to reload the page.
const ProtocolVersion = 24

// Own-snake motion state in the snapshot's self record (v23): the client
// replays its unacknowledged ticks from it. Turn velocity is an int16 in
// rad/s × SelfTurnVelScale, speed a uint16 in units/s × SelfSpeedScale.
const (
	SelfTurnVelScale = 4096
	SelfSpeedScale   = 32
)

// Mouth table flags (snapshot mouth section).
const (
	// MouthGoneLeftView is the low bit of a gone entry (slot<<1 | flag): the
	// mouth only left the viewer's view; without it the mouth was removed.
	MouthGoneLeftView = 1
	// MouthEnteredView is set in a new entry's state byte when the mouth only
	// entered the viewer's view mid-phase; without it the mouth appeared (or
	// its warning started) in place since the viewer's previous snapshot.
	MouthEnteredView = 0x80
)

// Death cause codes in MsgDeath.
const (
	DeathCauseNone          uint8 = 0
	DeathCauseHeadOnSmaller uint8 = 1 // lost a head-on crash: victim mass < winner mass
	DeathCauseHeadOnEqual   uint8 = 2 // lost a head-on crash: equal masses
	DeathCauseMouth         uint8 = 3 // swallowed by a stationary ground mouth
	DeathCauseHeadOnLarger  uint8 = 4 // lost a head-on crash: victim mass > winner mass
)

// Client -> server message types.
const (
	MsgInput   = 0x01
	MsgPing    = 0x02
	MsgRespawn = 0x03
	MsgEat     = 0x04
	MsgStop    = 0x05
	// MsgHello must be the first frame on a new socket:
	// [0x06][version u8][token length u16][token bytes].
	MsgHello = 0x06
	// MsgEmote: [0x07][emote id u8 0..9] (keys 1..9, 0).
	MsgEmote = 0x07
)

// Server -> client message types.
const (
	MsgWelcome  = 0x81
	MsgSnapshot = 0x82
	// MsgLeaderboard (0x83) and MsgRemoteDeath (0x87) are no longer sent
	// since v19: both ride in the snapshot (SnapLeaderboard, SnapDeaths).
	MsgLeaderboard = 0x83
	MsgDeath       = 0x84
	MsgPong        = 0x85
	MsgError       = 0x86
	MsgRemoteDeath = 0x87
	// MsgOrbBoom: [0x88][f32 x][f32 y][f32 blastRadius].
	MsgOrbBoom = 0x88
	// MsgOrbReverse: [0x89][u16 netId][f32 x][f32 y][f32 angle][f32 freezeSec].
	MsgOrbReverse = 0x89
	// MsgKillNotice: [0x8A][str victimName] sent to the human killer.
	MsgKillNotice = 0x8A
	// MsgOrbPickup: [0x8B][u8 orbType][svarint scoreDelta] sent to the human
	// collector; scoreDelta is the actual score change for cake/poop, else 0.
	MsgOrbPickup = 0x8B
)

// Error codes.
const (
	ErrArenaFull  = 1
	ErrBadToken   = 2
	ErrBadMessage = 3
	ErrIdle       = 4
	ErrOutdated   = 5
	ErrReplaced   = 6
)

// Snake record flags in a snapshot (uvarint). The bits that are set on most
// records sit in the low seven bits so the common case costs one byte; rare
// ones (identity, emote, bind) live above.
const (
	FlagBoost   = 1 << 0
	FlagSelf    = 1 << 1
	FlagStopped = 1 << 2
	// FlagProtected: spawn invulnerability is still active.
	FlagProtected = 1 << 3
	// FlagPinned: the server's trail is shorter than the body (the tail is
	// pinned at its oldest point after fast growth). A uvarint trail length
	// (1/2 units) follows the body; the client cuts its trail to it.
	FlagPinned = 1 << 4
	// FlagSize: the record carries the mass (and, for remote snakes, the body
	// length); otherwise they are unchanged since the viewer's last snapshot.
	FlagSize = 1 << 5
	// FlagSeed: on a remote record the body is sent in full (outline seed)
	// instead of the trail points appended since the viewer's last snapshot,
	// and mass/length are absolute instead of deltas. On the self record it
	// marks absolute score and head (otherwise deltas from the last snapshot).
	FlagSeed = 1 << 6
	// FlagSpeedUp / FlagSpeedDown: active orb speed bonus (+/-20% base speed).
	FlagSpeedUp   = 1 << 7
	FlagSpeedDown = 1 << 8
	// FlagIdentity: the record carries skin and name. Otherwise the client
	// reuses what it cached for this net ID.
	FlagIdentity = 1 << 9
	// FlagInvisible: the snake is 98% transparent while the bonus is active.
	FlagInvisible = 1 << 10
	// FlagInverted: left/right control inversion bonus is active (the client
	// displays the 💫 icon above the snake's head).
	FlagInverted = 1 << 11
	// FlagEmote: the record carries a u8 emote id after the optional identity.
	FlagEmote = 1 << 12
	// FlagScore: a self record carries the player's score (absolute with
	// FlagSeed, else a delta). Sent when the score changes; the score keeps
	// growing past maxSnakeLength even when mass is at the size cap.
	FlagScore = 1 << 13
	// FlagBind: a remote record carries its u16 net ID after the slot byte;
	// the client binds the slot to it (slot SlotUnbound binds nothing).
	FlagBind = 1 << 14
	// FlagMagnet: the snake's magnet bonus is active (food within
	// orbMagnetRadius is being pulled in and eaten).
	FlagMagnet = 1 << 15
)

// SlotUnbound is the remote record slot used when every per-viewer slot is
// taken by snakes of the same snapshot: the net ID follows (FlagBind) and
// the client stores no mapping.
const SlotUnbound = 255

// Snapshot header flags (u8).
const (
	// SnapAbsolute: tick and ack are absolute (first snapshot or after a
	// reset); otherwise they are deltas from the viewer's previous snapshot.
	SnapAbsolute = 1 << 0
	// SnapReset: the client must drop all per-connection sync state (pellets,
	// remote bodies, orb slots) before applying this snapshot. Sent on the
	// first snapshot and after a snapshot was lost to backpressure.
	SnapReset = 1 << 1
	// SnapPlayRadius: an f32 playable radius follows.
	SnapPlayRadius = 1 << 2
	// SnapTimers: the timer block follows (otherwise every timer is zero).
	SnapTimers = 1 << 3
	// SnapRanks: rank, total and real-player counts follow.
	SnapRanks = 1 << 4
	// SnapOrbTotal: the arena-wide alive orb count follows.
	SnapOrbTotal = 1 << 5
	// SnapDeaths: net IDs of snakes from the viewer's previous snapshot that
	// died since follow (the client plays their pop animation).
	SnapDeaths = 1 << 6
	// SnapLeaderboard: the top list follows (once a second and on
	// join/respawn).
	SnapLeaderboard = 1 << 7
)

// Food add packing (u32 per grouped pellet, see the snapshot food block):
// bits 0-7 color/kind byte, bit 8 escape (absolute u16 x and y follow), then
// the low FoodPosBits of qx and of qy.
const (
	FoodPackEscape = 1 << 8
	FoodPackShift  = 9
	// FoodGroupMin is the smallest per-cell add count sent as a group; fewer
	// pellets go to the loose list with absolute positions.
	FoodGroupMin = 3
)

// SnapFoodReset is the v14 name of SnapReset.
const SnapFoodReset = SnapReset

// Leaderboard entry flags (u8).
const (
	// LeaderName: the entry carries the name (first time this viewer sees
	// this net ID/identity on the board).
	LeaderName = 1 << 0
	// LeaderHidden: no position (the snake is invisible); the minimap must
	// not show it.
	LeaderHidden = 1 << 1
)

// Q8 quantizes a world coordinate to 1/8 unit (remote body trail points).
func Q8(v float64) int32 { return int32(math.Round(v * 8)) }

// Q2 quantizes a world coordinate to 1/2 unit (body seed outline points).
func Q2(v float64) int32 { return int32(math.Round(v * 2)) }

// FloorDiv4 maps a Q8 value to the Q2 grid the same way the client does
// (Math.floor((q + 2) / 4)).
func FloorDiv4(q int32) int32 {
	v := q + 2
	if v >= 0 {
		return v / 4
	}
	return -((-v + 3) / 4)
}

// Writer is a small helper for building binary messages.
type Writer struct {
	B []byte
}

func New(t byte) *Writer {
	return &Writer{B: []byte{t}}
}

// NewPooled starts a message on a pooled buffer.
func NewPooled(t byte) *Writer {
	b := GetBuffer()
	return &Writer{B: append(b, t)}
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

// Uvarint appends an unsigned LEB128 varint.
func (w *Writer) Uvarint(v uint64) {
	w.B = binary.AppendUvarint(w.B, v)
}

// SignedVarint appends a zigzag-encoded signed LEB128 varint.
func (w *Writer) SignedVarint(v int32) {
	u := uint32(v) << 1
	if v < 0 {
		u = ^u
	}
	w.Uvarint(uint64(u))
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

// Uvarint reads an unsigned LEB128 varint.
func (r *Reader) Uvarint() uint64 {
	if r.Off >= len(r.B) {
		return 0
	}
	v, n := binary.Uvarint(r.B[r.Off:])
	if n <= 0 {
		r.Off = len(r.B)
		return 0
	}
	r.Off += n
	return v
}

// SignedVarint reads a zigzag-encoded signed LEB128 varint.
func (r *Reader) SignedVarint() int32 {
	u := uint32(r.Uvarint())
	v := int32(u >> 1)
	if u&1 != 0 {
		v = ^v
	}
	return v
}

// Str16 writes a string with a u16 length prefix.
func (w *Writer) Str16(s string) {
	if len(s) > 65535 {
		s = s[:65535]
	}
	w.U16(uint16(len(s)))
	w.B = append(w.B, s...)
}

func (r *Reader) Str16() string {
	n := int(r.U16())
	if r.Off+n > len(r.B) {
		n = len(r.B) - r.Off
	}
	s := string(r.B[r.Off : r.Off+n])
	r.Off += n
	return s
}

// Remaining reports how many unread bytes are left.
func (r *Reader) Remaining() int { return len(r.B) - r.Off }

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
//
// The client computes the same expression in float64; the explicit conversion
// stops the compiler from fusing the multiply and subtract (FMA), so both
// sides get bit-identical results (food cells depend on it).
func Dequantize(q uint16, radius float64) float64 {
	return float64(float64(q)/65535*(2*radius)) - radius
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
