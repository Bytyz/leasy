package protocol

import (
	"math"
	"testing"
)

func TestQuantizeRoundTrip(t *testing.T) {
	const radius = 10000.0
	values := []float64{-9999, -1234.5, 0, 4321.25, 9999}
	for _, v := range values {
		got := Dequantize(Quantize(v, radius), radius)
		if math.Abs(got-v) > radius/65535+0.001 {
			t.Fatalf("quantize %v -> %v", v, got)
		}
	}
}

func TestQuantizeAngle(t *testing.T) {
	for _, a := range []float64{0, 0.5, 3.14, 6.28, -1} {
		got := DequantizeAngle(QuantizeAngle(a))
		want := math.Mod(a+2*math.Pi, 2*math.Pi)
		d := math.Abs(got - want)
		if d > 0.001 && math.Abs(d-2*math.Pi) > 0.001 {
			t.Fatalf("angle %v -> %v", a, got)
		}
	}
}

func TestWriterReader(t *testing.T) {
	w := New(0x42)
	w.U8(7)
	w.U16(65000)
	w.U32(123456789)
	w.F32(3.5)
	w.F64(-12.25)
	w.Str("snake")

	r := &Reader{B: w.B}
	if got := r.U8(); got != 0x42 {
		t.Fatalf("type = %d", got)
	}
	if got := r.U8(); got != 7 {
		t.Fatalf("u8 = %d", got)
	}
	if got := r.U16(); got != 65000 {
		t.Fatalf("u16 = %d", got)
	}
	if got := r.U32(); got != 123456789 {
		t.Fatalf("u32 = %d", got)
	}
	if got := r.F32(); got != 3.5 {
		t.Fatalf("f32 = %v", got)
	}
	if got := r.F64(); got != -12.25 {
		t.Fatalf("f64 = %v", got)
	}
	if got := r.Str(); got != "snake" {
		t.Fatalf("str = %q", got)
	}
}
