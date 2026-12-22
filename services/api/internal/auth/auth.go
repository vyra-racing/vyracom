// Package auth creates and digests guest credentials and limits guessing.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"net/netip"
	"strings"
	"sync"
	"time"
)

var crockford = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ")

// Digester keys every stored digest, so a database leak alone cannot be used to brute-force short codes.
type Digester []byte

func (d Digester) Digest(kind, secret string) []byte {
	mac := hmac.New(sha256.New, d)
	mac.Write([]byte(kind + ":" + secret))
	return mac.Sum(nil)
}

// NewToken returns a high-entropy secret for sessions and invitation links.
func NewToken() string { return rand.Text() }

// NewCode returns an 8-character (40-bit) invitation code that can be read aloud.
func NewCode() string {
	b := make([]byte, 5)
	rand.Read(b)
	return crockford.EncodeToString(b)
}

// NormalizeCode undoes the usual typing variations of a code.
func NormalizeCode(s string) string {
	return strings.NewReplacer("-", "", " ", "", "O", "0", "I", "1", "L", "1").Replace(strings.ToUpper(s))
}

// Limiter allows a fixed number of attempts per client address each minute.
// shortcut: counts are per process, move them to Redis when running several API replicas.
type Limiter struct {
	Max    int
	mu     sync.Mutex
	window time.Time
	counts map[netip.Prefix]int
}

func (l *Limiter) Allow(addr netip.Addr) bool {
	addr = addr.Unmap()
	bits := 32
	if addr.Is6() {
		bits = 64 // one subscriber usually controls a whole /64
	}
	key, _ := addr.Prefix(bits)
	l.mu.Lock()
	defer l.mu.Unlock()
	if now := time.Now(); now.Sub(l.window) > time.Minute {
		l.window, l.counts = now, map[netip.Prefix]int{}
	}
	l.counts[key]++
	return l.counts[key] <= l.Max
}
