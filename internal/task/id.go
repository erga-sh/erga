package task

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"
)

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var (
	taskIDs   idGenerator
	idPattern = regexp.MustCompile(`^t_[0-7][0-9A-HJKMNP-TV-Za-hjkmnp-tv-z]{25}$`)
)

// ValidID reports whether id matches the task ID format.
func ValidID(id string) bool {
	return idPattern.MatchString(id)
}

// CanonicalID uppercases the ULID of a valid task ID. It leaves other values
// unchanged so older commit metadata can still be read.
func CanonicalID(id string) string {
	if !ValidID(id) {
		return id
	}
	return "t_" + strings.ToUpper(id[len("t_"):])
}

// NewID generates a task ID with a 48-bit Unix millisecond timestamp and
// 80 bits of entropy. IDs increase within the process even in the same millisecond.
func NewID() (string, error) {
	return taskIDs.next(time.Now(), rand.Reader)
}

type idGenerator struct {
	mu        sync.Mutex
	ms        int64
	entropy   [10]byte
	started   bool
	exhausted bool
}

func (g *idGenerator) next(now time.Time, source io.Reader) (string, error) {
	ms := now.UnixMilli()
	if ms < 0 || ms >= 1<<48 {
		return "", fmt.Errorf("timestamp outside ULID range")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.started || ms > g.ms {
		var entropy [10]byte
		if _, err := io.ReadFull(source, entropy[:]); err != nil {
			return "", fmt.Errorf("read ULID entropy: %w", err)
		}
		g.ms, g.entropy, g.started, g.exhausted = ms, entropy, true, false
	} else if g.exhausted || !incrementEntropy(&g.entropy) {
		g.exhausted = true
		return "", fmt.Errorf("ULID entropy overflow in one millisecond")
	}

	var raw [16]byte
	binary.BigEndian.PutUint64(raw[:8], uint64(g.ms)<<16)
	copy(raw[6:], g.entropy[:])
	// A ULID has 128 data bits and 26 base32 digits. Pad with two
	// leading zero bits so the first digit can never exceed 7.
	var id [28]byte
	copy(id[:2], "t_")
	var window uint16
	bits, pos := 2, 2
	for _, b := range raw {
		window = window<<8 | uint16(b)
		bits += 8
		for bits >= 5 {
			bits -= 5
			id[pos] = crockford[(window>>bits)&31]
			pos++
		}
	}
	return string(id[:]), nil
}

func incrementEntropy(entropy *[10]byte) bool {
	for i := len(entropy) - 1; i >= 0; i-- {
		entropy[i]++
		if entropy[i] != 0 {
			return true
		}
	}
	return false
}
