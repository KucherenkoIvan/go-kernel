package ddd

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

// IDGenerator is the port for generating entity identifiers. Use-cases take
// an IDGenerator instead of generating ids inline — this keeps them
// deterministic in tests.
type IDGenerator interface {
	NewID() string
}

// UUIDv7Generator is the production IDGenerator backed by NewEntityID.
type UUIDv7Generator struct{}

func (UUIDv7Generator) NewID() string { return NewEntityID() }

// NewEntityID generates a UUIDv7 (RFC 9562): a 48-bit unix-millisecond
// timestamp followed by random bits, so ids sort by creation time.
//
// Ids made by one process are strictly increasing, also within one
// millisecond: an id made in the same millisecond as the previous one (or
// after the clock stepped back) is the previous id plus a random step, per
// RFC 9562 section 6.2. Ids made by different processes sort by their clocks,
// so across processes the order within a few milliseconds means nothing.
// Ids are not secrets: two made in the same millisecond are close together.
func NewEntityID() string {
	var r [14]byte
	if _, err := rand.Read(r[:]); err != nil {
		panic(fmt.Sprintf("ddd: crypto/rand is unavailable: %v", err))
	}
	randA := binary.BigEndian.Uint16(r[0:2]) & maxRandA
	randB := binary.BigEndian.Uint64(r[2:10]) & maxRandB
	step := uint64(binary.BigEndian.Uint32(r[10:14])) + 1

	ms := uint64(time.Now().UnixMilli())

	lastID.Lock()
	if ms > lastID.ms {
		lastID.ms, lastID.randA, lastID.randB = ms, randA, randB
	} else {
		lastID.randB += step
		if lastID.randB > maxRandB { // carry into randA
			lastID.randB &= maxRandB
			lastID.randA++
		}
		if lastID.randA > maxRandA { // 74 bits used up: move to the next millisecond
			lastID.ms, lastID.randA, lastID.randB = lastID.ms+1, randA, randB
		}
	}
	ms, randA, randB = lastID.ms, lastID.randA, lastID.randB
	lastID.Unlock()

	var b [16]byte
	b[0] = byte(ms >> 40)
	b[1] = byte(ms >> 32)
	b[2] = byte(ms >> 24)
	b[3] = byte(ms >> 16)
	b[4] = byte(ms >> 8)
	b[5] = byte(ms)
	b[6] = 0x70 | byte(randA>>8) // version 7
	b[7] = byte(randA)
	binary.BigEndian.PutUint64(b[8:], randB|1<<63) // variant 10

	dst := make([]byte, 36)
	hex.Encode(dst[0:8], b[0:4])
	dst[8] = '-'
	hex.Encode(dst[9:13], b[4:6])
	dst[13] = '-'
	hex.Encode(dst[14:18], b[6:8])
	dst[18] = '-'
	hex.Encode(dst[19:23], b[8:10])
	dst[23] = '-'
	hex.Encode(dst[24:36], b[10:16])
	return string(dst)
}

// The random part of a UUIDv7: 12 bits after the version, 62 after the
// variant.
const (
	maxRandA = 1<<12 - 1
	maxRandB = 1<<62 - 1
)

// lastID is the id NewEntityID handed out last, which the next one must
// exceed.
var lastID struct {
	sync.Mutex
	ms    uint64
	randA uint16
	randB uint64
}
