package game

import (
	"fmt"
	"math"
	"testing"

	"leasy/server/internal/protocol"
)

// wireDecoder is the reference decoder for protocol v19, written the way the
// browser client decodes (client/src/net/protocol.ts): it keeps the
// per-connection state the delta encoding relies on and rebuilds remote
// bodies from their head trails.

type wireBody struct {
	xs, ys []float64 // trail oldest -> newest (head)
	arc    []float64 // arc[i]: length of the segment ending at point i
	q0     [2]int32  // Q8 of the point before the head
	q1     [2]int32  // Q8 of the head
	ok     bool
}

type wireSnake struct {
	mass    float64
	score   uint32
	bodyLen float64
	body    wireBody
}

type wireFood struct {
	cell  int32
	value uint16
}

type wireOrb struct {
	used  bool
	id    uint32
	typ   uint8
	x, y  uint16
	dir   uint16
	speed uint8
}

type wireMouth struct {
	used   bool
	id     uint32
	x, y   uint16
	state  uint8
	remain uint32
	chew   uint8
}

type wireDecoder struct {
	cfg        Config
	welcomed   bool
	playerID   uint16
	tickRate   float64
	radius     float64
	origin     float64
	cellSize   float64
	cellsN     int
	tick       uint32
	ack        uint32
	rank       uint16
	total      uint16
	real       uint16
	orbTotal   uint16
	identities map[uint16]string
	snakes     map[uint16]*wireSnake
	foods      map[uint32]wireFood
	orbs       []wireOrb
	mouths     []wireMouth
	lbNames    map[uint16]string
}

func newWireDecoder(cfg Config) *wireDecoder {
	return &wireDecoder{
		cfg:        cfg,
		tickRate:   float64(cfg.TickRate),
		identities: map[uint16]string{},
		snakes:     map[uint16]*wireSnake{},
		foods:      map[uint32]wireFood{},
		lbNames:    map[uint16]string{},
	}
}

type decodedSnake struct {
	id       uint32
	flags    uint64
	name     string
	identity bool
	emote    uint8
	hasEmote bool
	seed     bool
	mass     float64
	score    uint32
	bodyLen  float64
	angle    float64
	head     Vec2
	pts      []Vec2 // rebuilt spine after the head (remote only)
	points   int
}

type decodedOrb struct {
	id  uint32
	x   uint16
	y   uint16
	typ uint8
	vx  float64
	vy  float64
}

type decodedMouth struct {
	id     uint32
	x, y   uint16
	state  uint8
	remain uint32
	chew   uint8
}

type decodedSnapshot struct {
	flags             uint8
	tick              uint32
	rank              uint16
	total             uint16
	realPlayers       uint16
	bonusRemaining    float32
	invisRemaining    float32
	zoomRemaining     float32
	antiZoomRemaining float32
	invertRemaining   float32
	magnetRemaining   float32
	snakes            []decodedSnake
	adds              []uint32
	addValues         map[uint32]uint16
	removes           []uint32
	updates           []foodRef
	orbs              []decodedOrb
	mouths            []decodedMouth
	orbTotal          uint16
	size              int
}

type decodedLeader struct {
	id     uint16
	score  uint32
	hidden bool
	x, y   uint16
	name   string
}

func (d *wireDecoder) welcome(msg []byte) error {
	r := &protocol.Reader{B: msg, Off: 1}
	d.playerID = r.U16()
	r.U32()
	d.tickRate = float64(r.U8())
	r.U8()
	r.U8()
	r.Str()
	d.radius = r.F64()
	d.origin = r.F64()
	d.cellSize = r.F64()
	d.cellsN = int(r.U16())
	for i := 0; i < 10; i++ { // startMass .. segmentsPerMass
		r.F32()
	}
	r.U16()
	r.U16()
	r.F32()
	if v := r.U8(); v != protocol.ProtocolVersion {
		return fmt.Errorf("welcome version %d", v)
	}
	if r.Remaining() != 0 {
		return fmt.Errorf("welcome has %d trailing bytes", r.Remaining())
	}
	d.welcomed = true
	d.reset()
	return nil
}

func (d *wireDecoder) reset() {
	clear(d.snakes)
	clear(d.foods)
	d.orbs = d.orbs[:0]
	d.mouths = d.mouths[:0]
}

func (d *wireDecoder) quantRadius() float64 {
	if d.radius > 0 {
		return d.radius
	}
	return d.cfg.ArenaRadius * arenaMaxRadiusRatio
}

// foodCell is the client's derivation of a pellet's grid cell from its wire
// position (same float64 expressions as gridGeom.index on the server).
func (d *wireDecoder) foodCell(qx, qy uint16) int32 {
	r := d.quantRadius()
	x := protocol.Dequantize(qx, r)
	y := protocol.Dequantize(qy, r)
	coord := func(v float64) int {
		c := int(math.Floor((v - d.origin) / d.cellSize))
		return clampInt(c, 0, d.cellsN-1)
	}
	return int32(coord(y)*d.cellsN + coord(x))
}

func (d *wireDecoder) decode(msg []byte) (out decodedSnapshot, err error) {
	if len(msg) == 0 || msg[0] != protocol.MsgSnapshot {
		return out, fmt.Errorf("not a snapshot")
	}
	out.size = len(msg)
	r := &protocol.Reader{B: msg, Off: 1}
	flags := r.U8()
	out.flags = flags
	if flags&protocol.SnapReset != 0 {
		d.reset()
	}
	if flags&protocol.SnapAbsolute != 0 {
		d.tick = uint32(r.Uvarint())
		d.ack = uint32(r.Uvarint())
	} else {
		d.tick += uint32(r.Uvarint())
		d.ack += uint32(r.SignedVarint())
	}
	out.tick = d.tick
	if flags&protocol.SnapPlayRadius != 0 {
		r.F32()
	}
	var timers [timerCount]float32
	if flags&protocol.SnapTimers != 0 {
		mask := r.U8()
		for i := range timers {
			if mask&(1<<uint(i)) != 0 {
				timers[i] = float32(float64(r.Uvarint()) / d.tickRate)
			}
		}
	}
	out.bonusRemaining = timers[timerBonus]
	out.invisRemaining = timers[timerInvis]
	out.zoomRemaining = timers[timerZoom]
	out.antiZoomRemaining = timers[timerAntiZoom]
	out.invertRemaining = timers[timerInvert]
	out.magnetRemaining = timers[timerMagnet]
	if flags&protocol.SnapRanks != 0 {
		d.rank = uint16(r.Uvarint())
		d.total = uint16(r.Uvarint())
		d.real = uint16(r.Uvarint())
	}
	if flags&protocol.SnapOrbTotal != 0 {
		d.orbTotal = uint16(r.Uvarint())
	}
	out.rank, out.total, out.realPlayers, out.orbTotal = d.rank, d.total, d.real, d.orbTotal

	n := int(r.Uvarint())
	present := make(map[uint16]bool, n)
	for i := 0; i < n; i++ {
		s, err := d.decodeSnake(r)
		if err != nil {
			return out, err
		}
		present[uint16(s.id)] = true
		out.snakes = append(out.snakes, s)
	}
	// State of snakes absent from this snapshot is gone (the server only
	// sends deltas against the previous snapshot).
	for id := range d.snakes {
		if !present[id] {
			delete(d.snakes, id)
		}
	}

	adds := int(r.Uvarint())
	out.addValues = make(map[uint32]uint16, adds)
	prev := uint32(0)
	for i := 0; i < adds; i++ {
		prev += uint32(r.Uvarint())
		qx, qy := r.U16(), r.U16()
		r.U8()
		v := uint16(r.Uvarint())
		out.adds = append(out.adds, prev)
		out.addValues[prev] = v
		d.foods[prev] = wireFood{cell: d.foodCell(qx, qy), value: v}
	}
	drops := int(r.Uvarint())
	cell := int32(0)
	dropSet := map[int32]bool{}
	for i := 0; i < drops; i++ {
		cell += int32(r.Uvarint())
		dropSet[cell] = true
	}
	if len(dropSet) > 0 {
		for id, f := range d.foods {
			if dropSet[f.cell] {
				out.removes = append(out.removes, id)
				delete(d.foods, id)
			}
		}
	}
	rem := int(r.Uvarint())
	prev = 0
	for i := 0; i < rem; i++ {
		prev += uint32(r.Uvarint())
		out.removes = append(out.removes, prev)
		delete(d.foods, prev)
	}

	gone := int(r.Uvarint())
	for i := 0; i < gone; i++ {
		si := int(r.Uvarint())
		if si >= len(d.orbs) || !d.orbs[si].used {
			return out, fmt.Errorf("orb slot %d removed but unused", si)
		}
		d.orbs[si].used = false
	}
	upd := int(r.Uvarint())
	for i := 0; i < upd; i++ {
		si := int(r.Uvarint())
		if si >= len(d.orbs) || !d.orbs[si].used {
			return out, fmt.Errorf("orb slot %d updated but unused", si)
		}
		o := &d.orbs[si]
		o.x = uint16(int32(o.x) + r.SignedVarint())
		o.y = uint16(int32(o.y) + r.SignedVarint())
		o.dir = uint16(int32(o.dir) + r.SignedVarint())
		o.speed = uint8(int32(o.speed) + r.SignedVarint())
	}
	added := int(r.Uvarint())
	for i := 0; i < added; i++ {
		si := int(r.Uvarint())
		for len(d.orbs) <= si {
			d.orbs = append(d.orbs, wireOrb{})
		}
		if d.orbs[si].used {
			return out, fmt.Errorf("orb slot %d reused while in use", si)
		}
		d.orbs[si] = wireOrb{used: true, id: uint32(r.Uvarint()), x: r.U16(), y: r.U16(), typ: r.U8(), dir: r.U16(), speed: r.U8()}
	}
	for _, o := range d.orbs {
		if !o.used {
			continue
		}
		angle := protocol.DequantizeAngle(o.dir)
		speed := float64(o.speed) / 255 * orbSpeedMax
		out.orbs = append(out.orbs, decodedOrb{
			id: o.id, x: o.x, y: o.y, typ: o.typ,
			vx: math.Cos(angle) * speed, vy: math.Sin(angle) * speed,
		})
	}

	gones := int(r.Uvarint())
	for i := 0; i < gones; i++ {
		si := int(r.Uvarint())
		if si >= len(d.mouths) || !d.mouths[si].used {
			return out, fmt.Errorf("mouth slot %d removed but unused", si)
		}
		d.mouths[si].used = false
	}
	mupd := int(r.Uvarint())
	for i := 0; i < mupd; i++ {
		si := int(r.Uvarint())
		if si >= len(d.mouths) || !d.mouths[si].used {
			return out, fmt.Errorf("mouth slot %d updated but unused", si)
		}
		m := &d.mouths[si]
		m.x = uint16(int32(m.x) + r.SignedVarint())
		m.y = uint16(int32(m.y) + r.SignedVarint())
		m.state = r.U8()
		m.remain = uint32(r.Uvarint())
		m.chew = r.U8()
	}
	madded := int(r.Uvarint())
	for i := 0; i < madded; i++ {
		si := int(r.Uvarint())
		for len(d.mouths) <= si {
			d.mouths = append(d.mouths, wireMouth{})
		}
		if d.mouths[si].used {
			return out, fmt.Errorf("mouth slot %d reused while in use", si)
		}
		d.mouths[si] = wireMouth{
			used: true, id: uint32(r.Uvarint()), x: r.U16(), y: r.U16(),
			state: r.U8(), remain: uint32(r.Uvarint()), chew: r.U8(),
		}
	}
	for _, m := range d.mouths {
		if m.used {
			out.mouths = append(out.mouths, decodedMouth{id: m.id, x: m.x, y: m.y, state: m.state, remain: m.remain, chew: m.chew})
		}
	}
	if r.Remaining() != 0 {
		return out, fmt.Errorf("snapshot has %d trailing bytes", r.Remaining())
	}
	return out, nil
}

func (d *wireDecoder) decodeSnake(r *protocol.Reader) (decodedSnake, error) {
	var s decodedSnake
	id := r.U16()
	s.id = uint32(id)
	s.flags = r.Uvarint()
	if s.flags&protocol.FlagIdentity != 0 {
		s.identity = true
		r.U8()
		d.identities[id] = r.Str()
	}
	s.name = d.identities[id]
	if s.flags&protocol.FlagEmote != 0 {
		s.hasEmote = true
		s.emote = r.U8()
	}
	st := d.snakes[id]
	if st == nil {
		st = &wireSnake{}
		d.snakes[id] = st
	}
	self := s.flags&protocol.FlagSelf != 0
	if s.flags&protocol.FlagSize != 0 {
		if self {
			st.mass = float64(r.F32())
		} else {
			st.mass = float64(r.Uvarint()) / 10
			st.bodyLen = float64(r.Uvarint()) / 2
		}
	}
	if s.flags&protocol.FlagScore != 0 {
		st.score = uint32(r.Uvarint())
	}
	s.mass, s.score, s.bodyLen = st.mass, st.score, st.bodyLen
	s.angle = protocol.DequantizeAngle(r.U16())
	if self {
		radius := d.quantRadius()
		s.head = Vec2{protocol.Dequantize(r.U16(), radius), protocol.Dequantize(r.U16(), radius)}
		return s, nil
	}
	b := &st.body
	if s.flags&protocol.FlagSeed != 0 {
		s.seed = true
		hx, hy := r.SignedVarint(), r.SignedVarint()
		px, py := hx+r.SignedVarint(), hy+r.SignedVarint()
		arc := float64(r.Uvarint()) / 2
		k := int(r.Uvarint())
		ox := make([]int32, k)
		oy := make([]int32, k)
		cx, cy := protocol.FloorDiv4(px), protocol.FloorDiv4(py)
		for i := 0; i < k; i++ {
			cx += r.SignedVarint()
			cy += r.SignedVarint()
			ox[i], oy[i] = cx, cy
		}
		b.seed(ox, oy, arc, [2]int32{px, py}, [2]int32{hx, hy})
	} else {
		n := int(r.Uvarint())
		if !b.ok && n > 0 {
			return s, fmt.Errorf("body delta for unknown snake %d", id)
		}
		for i := 0; i < n; i++ {
			rx, ry := r.SignedVarint(), r.SignedVarint()
			qx := 2*b.q1[0] - b.q0[0] + rx
			qy := 2*b.q1[1] - b.q0[1] + ry
			b.push(qx, qy)
		}
	}
	if s.flags&protocol.FlagPinned != 0 {
		b.cut(float64(r.Uvarint()) / 2)
	}
	if b.ok {
		b.trim(st.bodyLen*1.25 + 200)
		last := len(b.xs) - 1
		s.head = Vec2{b.xs[last], b.ys[last]}
		s.pts = b.sample(d.spacing(st.mass), st.bodyLen, d.cfg.MaxSegments)
		s.points = len(s.pts)
	}
	return s, nil
}

func (d *wireDecoder) spacing(mass float64) float64 {
	sp := radiusForMass(d.cfg, mass) * d.cfg.SpacingFactor
	if sp < 4 {
		sp = 4
	}
	return sp
}

// seed replaces the trail: outline (newest first on the wire) reversed, then
// the previous point and the head. The outline chords are stretched to the
// true arc length they stand for.
func (b *wireBody) seed(ox, oy []int32, arc float64, prev, head [2]int32) {
	k := len(ox)
	b.xs = b.xs[:0]
	b.ys = b.ys[:0]
	b.arc = b.arc[:0]
	for i := k - 1; i >= 0; i-- {
		b.xs = append(b.xs, float64(ox[i])/2)
		b.ys = append(b.ys, float64(oy[i])/2)
	}
	b.xs = append(b.xs, float64(prev[0])/8, float64(head[0])/8)
	b.ys = append(b.ys, float64(prev[1])/8, float64(head[1])/8)
	n := len(b.xs)
	b.arc = append(b.arc, 0)
	chords := 0.0
	for i := 1; i < n; i++ {
		dx, dy := b.xs[i]-b.xs[i-1], b.ys[i]-b.ys[i-1]
		c := math.Sqrt(dx*dx + dy*dy)
		b.arc = append(b.arc, c)
		if i <= k {
			chords += c
		}
	}
	if chords > 1e-9 && arc > 0 {
		scale := arc / chords
		for i := 1; i <= k; i++ {
			b.arc[i] *= scale
		}
	}
	b.q0, b.q1 = prev, head
	b.ok = true
}

func (b *wireBody) push(qx, qy int32) {
	x, y := float64(qx)/8, float64(qy)/8
	last := len(b.xs) - 1
	dx, dy := x-b.xs[last], y-b.ys[last]
	b.arc = append(b.arc, math.Sqrt(dx*dx+dy*dy))
	b.xs = append(b.xs, x)
	b.ys = append(b.ys, y)
	b.q0, b.q1 = b.q1, [2]int32{qx, qy}
}

// cut shortens the trail to exactly length (from the head), moving the
// oldest kept point onto the trail at that distance.
func (b *wireBody) cut(length float64) {
	if !b.ok {
		return
	}
	acc := 0.0
	for j := len(b.xs) - 1; j > 0; j-- {
		d := b.arc[j]
		if acc+d >= length {
			t := 0.0
			if d > 1e-9 {
				t = (length - acc) / d
			}
			x := b.xs[j] + (b.xs[j-1]-b.xs[j])*t
			y := b.ys[j] + (b.ys[j-1]-b.ys[j])*t
			b.xs = b.xs[j-1:]
			b.ys = b.ys[j-1:]
			b.arc = b.arc[j-1:]
			b.xs[0], b.ys[0] = x, y
			b.arc[0] = 0
			b.arc[1] = length - acc
			return
		}
		acc += d
	}
}

// trim drops the oldest points while the rest still spans keep.
func (b *wireBody) trim(keep float64) {
	total := 0.0
	for i := 1; i < len(b.arc); i++ {
		total += b.arc[i]
	}
	drop := 0
	for len(b.xs)-drop > 2 && total-b.arc[drop+1] >= keep {
		total -= b.arc[drop+1]
		drop++
	}
	if drop > 0 {
		b.xs = b.xs[drop:]
		b.ys = b.ys[drop:]
		b.arc = b.arc[drop:]
		b.arc[0] = 0
	}
}

// sample places spine points along the trail like Snake.sampleBody: at every
// spacing from the head, plus a tail point at bodyLen, pinned at the oldest
// point when the trail is shorter.
func (b *wireBody) sample(spacing, bodyLen float64, maxSegments int) []Vec2 {
	maxInterior := max(1, maxSegments-2)
	k := int(math.Floor(bodyLen / spacing))
	k = min(max(k, 1), maxInterior)
	hasTail := bodyLen-float64(k)*spacing > 1e-6
	out := make([]Vec2, 0, k+1)
	j := len(b.xs) - 1
	acc := 0.0
	count := k
	if hasTail {
		count++
	}
	for i := 1; i <= count; i++ {
		target := float64(i) * spacing
		if hasTail && i == count {
			target = bodyLen
		}
		placed := false
		for j > 0 {
			d := b.arc[j]
			if d < 1e-9 {
				j--
				continue
			}
			if acc+d >= target {
				t := (target - acc) / d
				out = append(out, Vec2{
					X: b.xs[j] + (b.xs[j-1]-b.xs[j])*t,
					Y: b.ys[j] + (b.ys[j-1]-b.ys[j])*t,
				})
				placed = true
				break
			}
			acc += d
			j--
		}
		if !placed {
			for ; i <= count; i++ {
				out = append(out, Vec2{b.xs[0], b.ys[0]})
			}
			break
		}
	}
	return out
}

func (d *wireDecoder) leaderboard(msg []byte) ([]decodedLeader, error) {
	r := &protocol.Reader{B: msg, Off: 1}
	n := int(r.U8())
	out := make([]decodedLeader, 0, n)
	for i := 0; i < n; i++ {
		e := decodedLeader{id: r.U16()}
		flags := r.U8()
		e.score = uint32(r.Uvarint())
		e.hidden = flags&protocol.LeaderHidden != 0
		if !e.hidden {
			e.x, e.y = r.U16(), r.U16()
		}
		if flags&protocol.LeaderName != 0 {
			d.lbNames[e.id] = r.Str()
		}
		e.name = d.lbNames[e.id]
		out = append(out, e)
	}
	if r.Remaining() != 0 {
		return out, fmt.Errorf("leaderboard has %d trailing bytes", r.Remaining())
	}
	return out, nil
}

// decodeConn replays every message a fakeConn received through one decoder
// and returns the decoded snapshots in order.
func decodeConn(t *testing.T, cfg Config, msgs [][]byte) (*wireDecoder, []decodedSnapshot) {
	t.Helper()
	d := newWireDecoder(cfg)
	var snaps []decodedSnapshot
	for i, m := range msgs {
		if len(m) == 0 {
			continue
		}
		switch m[0] {
		case protocol.MsgWelcome:
			if err := d.welcome(m); err != nil {
				t.Fatalf("message %d: %v", i, err)
			}
		case protocol.MsgSnapshot:
			s, err := d.decode(m)
			if err != nil {
				t.Fatalf("message %d: %v", i, err)
			}
			snaps = append(snaps, s)
		case protocol.MsgLeaderboard:
			if _, err := d.leaderboard(m); err != nil {
				t.Fatalf("message %d: %v", i, err)
			}
		}
	}
	return d, snaps
}
