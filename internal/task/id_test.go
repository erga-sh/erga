package task

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestULIDSpecVectors(t *testing.T) {
	// Binary order, overflow limit and carry example from https://github.com/ulid/spec.
	for _, tt := range []struct {
		ms      int64
		entropy []byte
		want    string
	}{
		{0, make([]byte, 10), "00000000000000000000000000"},
		{1, append(make([]byte, 9), 1), "00000000010000000000000001"},
		{1469922850259, []byte{0xd6, 0x76, 0x4c, 0x61, 0xef, 0xb9, 0x93, 0x02, 0xbd, 0x5b}, "01ARZ3NDEKTSV4RRFFQ69G5FAV"},
		{281474976710655, bytes.Repeat([]byte{0xff}, 10), "7ZZZZZZZZZZZZZZZZZZZZZZZZZ"},
	} {
		var gen idGenerator
		got, err := gen.next(time.UnixMilli(tt.ms), bytes.NewReader(tt.entropy))
		if err != nil || got != "t_"+tt.want {
			t.Errorf("timestamp %d: got %q (%v), want t_%s", tt.ms, got, err, tt.want)
		}
		if !validID(got) || !validID(strings.ToLower(got)) {
			t.Errorf("valid ULID rejected: %q", got)
		}
	}
	for _, ms := range []int64{-1, 281474976710656} {
		var gen idGenerator
		if _, err := gen.next(time.UnixMilli(ms), bytes.NewReader(make([]byte, 10))); err == nil {
			t.Errorf("timestamp outside 48-bit range accepted: %d", ms)
		}
	}
}

func TestULIDCarryAndOverflow(t *testing.T) {
	now := time.UnixMilli(1)
	var gen idGenerator
	source := bytes.NewReader(append(bytes.Repeat([]byte{0xff}, 9), 0xfe))
	for _, want := range []string{"t_0000000001ZZZZZZZZZZZZZZZY", "t_0000000001ZZZZZZZZZZZZZZZZ"} {
		got, err := gen.next(now, source)
		if got != want || err != nil {
			t.Fatalf("got %q (%v), want %q", got, err, want)
		}
	}
	for range 2 {
		if _, err := gen.next(now, source); err == nil {
			t.Fatal("overflow should fail for the rest of the millisecond")
		}
	}
}

func TestULIDSpecMonotonicSequence(t *testing.T) {
	// Published same-millisecond sequence from https://github.com/ulid/spec.
	now := time.UnixMilli(1508808576371)
	var gen idGenerator
	source := bytes.NewReader([]byte{0x53, 0x34, 0xad, 0xa7, 0x8e, 0xdc, 0x1d, 0x4a, 0x6f, 0x1e})
	for _, want := range []string{
		"t_01BX5ZZKBKACTAV9WEVGEMMVRY",
		"t_01BX5ZZKBKACTAV9WEVGEMMVRZ",
		"t_01BX5ZZKBKACTAV9WEVGEMMVS0",
	} {
		got, err := gen.next(now, source)
		if got != want || err != nil {
			t.Fatalf("got %q (%v), want %q", got, err, want)
		}
	}
}

func TestGeneratedIDs(t *testing.T) {
	seen := make(map[string]bool, 100000)
	var previous string
	for range 100000 {
		id, err := NewID()
		if err != nil {
			t.Fatal(err)
		}
		if !validID(id) || seen[id] || id <= previous {
			t.Fatalf("invalid, repeated or out-of-order id %q after %q", id, previous)
		}
		seen[id] = true
		previous = id
	}
}
