package daemon

import (
	"bytes"
	"testing"
)

func TestRingAppendReadsBack(t *testing.T) {
	r := NewRing(64)
	if got := r.Capacity(); got != 64 {
		t.Fatalf("capacity: got %d, want 64", got)
	}
	if got := r.Len(); got != 0 {
		t.Fatalf("len: got %d, want 0", got)
	}

	r.Append([]byte("hello "))
	r.Append([]byte("world"))
	got := r.Read()
	if string(got) != "hello world" {
		t.Fatalf("read: got %q, want %q", got, "hello world")
	}
	if got := r.Len(); got != len("hello world") {
		t.Fatalf("len after append: got %d, want %d", got, len("hello world"))
	}
}

func TestRingOverflowKeepsLimit(t *testing.T) {
	size := 32
	r := NewRing(size)

	// Overfill the ring by a wide margin.
	payload := bytes.Repeat([]byte("abcdefgh"), size/8+4)
	r.Append(payload)

	if got := r.Len(); got != size {
		t.Fatalf("len after overflow: got %d, want %d", got, size)
	}
	if got := r.Capacity(); got != size {
		t.Fatalf("capacity: got %d, want %d", got, size)
	}

	// The ring should still contain exactly the most recent `size` bytes.
	got := r.Read()
	if len(got) != size {
		t.Fatalf("read length after overflow: got %d, want %d", len(got), size)
	}
	want := payload[len(payload)-size:]
	if !bytes.Equal(got, want) {
		t.Fatalf("read after overflow: got %q, want %q", got, want)
	}
}

func TestRingNonPowerOfTwoCapacity(t *testing.T) {
	size := 24
	r := NewRing(size)
	if got := r.Capacity(); got != size {
		t.Fatalf("capacity: got %d, want %d", got, size)
	}

	payload := bytes.Repeat([]byte("0123456789abcdef"), size+5)
	r.Append(payload)

	if got := r.Len(); got != size {
		t.Fatalf("len after overflow: got %d, want %d", got, size)
	}
	got := r.Read()
	if len(got) != size {
		t.Fatalf("read length: got %d, want %d", len(got), size)
	}
	want := payload[len(payload)-size:]
	if !bytes.Equal(got, want) {
		t.Fatalf("read: got %q, want %q", got, want)
	}
}

func TestRingDefaultSize(t *testing.T) {
	r := NewRing(0)
	if got := r.Capacity(); got != DefaultRingSize {
		t.Fatalf("default capacity: got %d, want %d", got, DefaultRingSize)
	}

	r2 := NewRing(-1)
	if got := r2.Capacity(); got != DefaultRingSize {
		t.Fatalf("negative capacity: got %d, want %d", got, DefaultRingSize)
	}
}

func TestRingReadFromEmpty(t *testing.T) {
	r := NewRing(16)
	if got := r.Read(); got != nil {
		t.Fatalf("read from empty ring: got %q, want nil", got)
	}
}

func TestRingReset(t *testing.T) {
	r := NewRing(16)
	r.Append([]byte("abc"))
	if got := r.Len(); got != 3 {
		t.Fatalf("len before reset: got %d, want 3", got)
	}
	r.Reset()
	if got := r.Len(); got != 0 {
		t.Fatalf("len after reset: got %d, want 0", got)
	}
	if got := r.Read(); got != nil {
		t.Fatalf("read after reset: got %q, want nil", got)
	}
}

func TestRingNilSafe(t *testing.T) {
	var r *Ring
	if got := r.Capacity(); got != 0 {
		t.Fatalf("nil capacity: got %d, want 0", got)
	}
	if got := r.Len(); got != 0 {
		t.Fatalf("nil len: got %d, want 0", got)
	}
	r.Append([]byte("x"))
	if got := r.Read(); got != nil {
		t.Fatalf("nil read: got %q, want nil", got)
	}
	r.Reset()
}

func appendRingThousand(r *Ring) {
	for i := 0; i < 1000; i++ {
		r.Append([]byte{byte(i % 256)})
	}
}

func appendRingThousandAndClose(r *Ring, done chan<- struct{}) {
	appendRingThousand(r)
	close(done)
}

func readRingThousand(r *Ring) {
	for i := 0; i < 1000; i++ {
		_ = r.Read()
	}
}

func TestRingConcurrentAppendRead(t *testing.T) {
	r := NewRing(128)
	done := make(chan struct{})
	go appendRingThousandAndClose(r, done)
	readRingThousand(r)
	<-done
	readRingThousand(r)
}
