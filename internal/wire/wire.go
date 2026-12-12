// Package wire implements the RUFT frame formats (proposal §4, Table 4).
//
// Every datagram starts with a 24-byte common header:
//
//	Type 1 · Flags 1 · Payload length 2 · Connection ID 8 · Packet number 8 · CRC32 4
//
// All multi-byte fields are big-endian. The CRC32 (IEEE) covers the header,
// with the CRC field set to zero, and the payload. The payload of a DATA frame
// is capped at 1,200 bytes so a datagram stays below the IPv4/IPv6 minimum-MTU
// limits without fragmentation.
package wire

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
)

// Frame types.
const (
	TypeSYN    uint8 = 1
	TypeSYNACK uint8 = 2
	TypeDATA   uint8 = 3
	TypeACK    uint8 = 4
	TypeFIN    uint8 = 5
	TypeFINACK uint8 = 6
)

// Flags.
const (
	// FlagRetx marks a DATA frame that carries a chunk sent before. The
	// receiver uses it to count retransmissions that arrive for data it
	// already holds (spurious retransmissions, measured at the receiver).
	FlagRetx uint8 = 0x01
)

// Sizes and limits.
const (
	HeaderLen   = 24
	ChunkSize   = 1200 // data bytes per DATA frame
	MaxDatagram = HeaderLen + 4 + ChunkSize
	Version     = 1
	MaxRanges   = 32 // ACK ranges per ACK frame
	MaxNameLen  = 255
)

// FIN-ACK status codes.
const (
	StatusOK       uint8 = 0
	StatusMismatch uint8 = 1
)

// Errors returned by Decode and the frame parsers.
var (
	ErrShort    = errors.New("wire: datagram too short")
	ErrLength   = errors.New("wire: payload length does not match datagram")
	ErrCRC      = errors.New("wire: CRC32 mismatch")
	ErrBadFrame = errors.New("wire: malformed frame")
)

var crcTable = crc32.MakeTable(crc32.IEEE)

// Header is the decoded common header.
type Header struct {
	Type   uint8
	Flags  uint8
	ConnID uint64
	PN     uint64 // packet number: new for every transmission, retransmissions included
}

// seal writes the header for a payload of plen bytes already placed at
// b[HeaderLen:] and fills in the CRC. It returns the datagram length.
func seal(b []byte, h Header, plen int) int {
	b[0] = h.Type
	b[1] = h.Flags
	binary.BigEndian.PutUint16(b[2:4], uint16(plen))
	binary.BigEndian.PutUint64(b[4:12], h.ConnID)
	binary.BigEndian.PutUint64(b[12:20], h.PN)
	binary.BigEndian.PutUint32(b[20:24], 0)
	n := HeaderLen + plen
	binary.BigEndian.PutUint32(b[20:24], crc32.Checksum(b[:n], crcTable))
	return n
}

// Decode checks a datagram's length and CRC and returns its header and payload.
// The payload aliases b.
func Decode(b []byte) (Header, []byte, error) {
	if len(b) < HeaderLen {
		return Header{}, nil, ErrShort
	}
	plen := int(binary.BigEndian.Uint16(b[2:4]))
	if HeaderLen+plen != len(b) {
		return Header{}, nil, ErrLength
	}
	want := binary.BigEndian.Uint32(b[20:24])
	c := crc32.Update(0, crcTable, b[:20])
	c = crc32.Update(c, crcTable, []byte{0, 0, 0, 0})
	c = crc32.Update(c, crcTable, b[HeaderLen:])
	if c != want {
		return Header{}, nil, ErrCRC
	}
	h := Header{
		Type:   b[0],
		Flags:  b[1],
		ConnID: binary.BigEndian.Uint64(b[4:12]),
		PN:     binary.BigEndian.Uint64(b[12:20]),
	}
	return h, b[HeaderLen:], nil
}

// ---------------------------------------------------------------- SYN

// SYN opens a transfer: Version 1 · chunk size 2 · file size 8 · name length 1 · name.
type SYN struct {
	Version   uint8
	ChunkSize uint16
	FileSize  uint64
	Name      string
}

// PutSYN encodes a SYN frame into b and returns its length.
func PutSYN(b []byte, h Header, s SYN) int {
	h.Type = TypeSYN
	p := b[HeaderLen:]
	p[0] = s.Version
	binary.BigEndian.PutUint16(p[1:3], s.ChunkSize)
	binary.BigEndian.PutUint64(p[3:11], s.FileSize)
	name := s.Name
	if len(name) > MaxNameLen {
		name = name[:MaxNameLen]
	}
	p[11] = uint8(len(name))
	copy(p[12:], name)
	return seal(b, h, 12+len(name))
}

// ParseSYN decodes a SYN payload.
func ParseSYN(p []byte) (SYN, error) {
	if len(p) < 12 {
		return SYN{}, ErrBadFrame
	}
	n := int(p[11])
	if len(p) != 12+n {
		return SYN{}, ErrBadFrame
	}
	return SYN{
		Version:   p[0],
		ChunkSize: binary.BigEndian.Uint16(p[1:3]),
		FileSize:  binary.BigEndian.Uint64(p[3:11]),
		Name:      string(p[12 : 12+n]),
	}, nil
}

// ---------------------------------------------------------------- SYN-ACK

// SYNACK accepts a transfer: flow-control limit 4 · echoed SYN packet number 8.
// The echo lets the sender take an unambiguous RTT sample from the handshake
// even when the SYN was retransmitted.
type SYNACK struct {
	FlowLimit uint32 // highest chunk index (exclusive) the receiver will accept
	EchoPN    uint64
}

// PutSYNACK encodes a SYN-ACK frame.
func PutSYNACK(b []byte, h Header, s SYNACK) int {
	h.Type = TypeSYNACK
	p := b[HeaderLen:]
	binary.BigEndian.PutUint32(p[0:4], s.FlowLimit)
	binary.BigEndian.PutUint64(p[4:12], s.EchoPN)
	return seal(b, h, 12)
}

// ParseSYNACK decodes a SYN-ACK payload.
func ParseSYNACK(p []byte) (SYNACK, error) {
	if len(p) != 12 {
		return SYNACK{}, ErrBadFrame
	}
	return SYNACK{
		FlowLimit: binary.BigEndian.Uint32(p[0:4]),
		EchoPN:    binary.BigEndian.Uint64(p[4:12]),
	}, nil
}

// ---------------------------------------------------------------- DATA

// PutDATA encodes a DATA frame (chunk index 4 · payload ≤ 1,200). The caller
// may pass data that already sits at b[HeaderLen+4:] (zero-copy), in which
// case the copy is skipped.
func PutDATA(b []byte, h Header, chunk uint32, data []byte) int {
	h.Type = TypeDATA
	p := b[HeaderLen:]
	binary.BigEndian.PutUint32(p[0:4], chunk)
	if len(data) > 0 && &p[4] != &data[0] {
		copy(p[4:], data)
	}
	return seal(b, h, 4+len(data))
}

// ParseDATA decodes a DATA payload. data aliases p.
func ParseDATA(p []byte) (chunk uint32, data []byte, err error) {
	if len(p) < 4 || len(p) > 4+ChunkSize {
		return 0, nil, ErrBadFrame
	}
	return binary.BigEndian.Uint32(p[0:4]), p[4:], nil
}

// ---------------------------------------------------------------- ACK

// Range is an inclusive interval of acknowledged packet numbers.
type Range struct{ Lo, Hi uint64 }

// ACK acknowledges packet numbers (QUIC-style ranges) and carries flow control.
//
// Layout: largest acknowledged 8 · ACK delay (µs) 4 · flow-control limit 4 ·
// cumulative chunk index 4 · range count 1 · first range length 4 ·
// (range count − 1) × (gap 4 · length 4).
//
// The first range ends at Largest and covers "first range length" packets.
// Each later range lies below the previous one: gap is the number of missing
// packet numbers between them (≥ 1) and length is the number of packets in it.
type ACK struct {
	Largest   uint64
	DelayUs   uint32
	FlowLimit uint32
	CumChunk  uint32  // every chunk below this index has been received
	Ranges    []Range // descending, non-overlapping; Ranges[0].Hi == Largest
}

// PutACK encodes an ACK frame. At most MaxRanges ranges are written.
func PutACK(b []byte, h Header, a ACK) int {
	h.Type = TypeACK
	p := b[HeaderLen:]
	rs := a.Ranges
	if len(rs) > MaxRanges {
		rs = rs[:MaxRanges]
	}
	binary.BigEndian.PutUint64(p[0:8], a.Largest)
	binary.BigEndian.PutUint32(p[8:12], a.DelayUs)
	binary.BigEndian.PutUint32(p[12:16], a.FlowLimit)
	binary.BigEndian.PutUint32(p[16:20], a.CumChunk)
	p[20] = uint8(len(rs))
	off := 21
	if len(rs) > 0 {
		binary.BigEndian.PutUint32(p[off:], uint32(rs[0].Hi-rs[0].Lo+1))
		off += 4
		for i := 1; i < len(rs); i++ {
			gap := rs[i-1].Lo - rs[i].Hi - 1
			binary.BigEndian.PutUint32(p[off:], uint32(gap))
			binary.BigEndian.PutUint32(p[off+4:], uint32(rs[i].Hi-rs[i].Lo+1))
			off += 8
		}
	}
	return seal(b, h, off)
}

// ParseACK decodes an ACK payload and validates its ranges.
func ParseACK(p []byte) (ACK, error) {
	if len(p) < 21 {
		return ACK{}, ErrBadFrame
	}
	a := ACK{
		Largest:   binary.BigEndian.Uint64(p[0:8]),
		DelayUs:   binary.BigEndian.Uint32(p[8:12]),
		FlowLimit: binary.BigEndian.Uint32(p[12:16]),
		CumChunk:  binary.BigEndian.Uint32(p[16:20]),
	}
	n := int(p[20])
	if n == 0 {
		if len(p) != 21 {
			return ACK{}, ErrBadFrame
		}
		return a, nil
	}
	if n > MaxRanges || len(p) != 21+4+8*(n-1) {
		return ACK{}, ErrBadFrame
	}
	a.Ranges = make([]Range, 0, n)
	first := uint64(binary.BigEndian.Uint32(p[21:25]))
	if first == 0 || first > a.Largest+1 {
		return ACK{}, ErrBadFrame
	}
	hi := a.Largest
	lo := hi - first + 1
	a.Ranges = append(a.Ranges, Range{lo, hi})
	off := 25
	for i := 1; i < n; i++ {
		gap := uint64(binary.BigEndian.Uint32(p[off:]))
		length := uint64(binary.BigEndian.Uint32(p[off+4:]))
		off += 8
		// next hi = lo − gap − 1, must not underflow; length ≥ 1 and fits.
		if gap == 0 || length == 0 || lo < gap+1 {
			return ACK{}, ErrBadFrame
		}
		hi = lo - gap - 1
		if length > hi+1 {
			return ACK{}, ErrBadFrame
		}
		lo = hi - length + 1
		a.Ranges = append(a.Ranges, Range{lo, hi})
	}
	return a, nil
}

// Contains reports whether pn is acknowledged by the ACK's ranges.
func (a *ACK) Contains(pn uint64) bool {
	// Ranges are descending; binary search.
	lo, hi := 0, len(a.Ranges)
	for lo < hi {
		m := (lo + hi) / 2
		r := a.Ranges[m]
		switch {
		case pn > r.Hi:
			hi = m
		case pn < r.Lo:
			lo = m + 1
		default:
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- FIN / FIN-ACK

// FIN closes a transfer: SHA-256 32 · total chunks 4.
type FIN struct {
	Digest      [32]byte
	TotalChunks uint32
}

// PutFIN encodes a FIN frame.
func PutFIN(b []byte, h Header, f FIN) int {
	h.Type = TypeFIN
	p := b[HeaderLen:]
	copy(p[0:32], f.Digest[:])
	binary.BigEndian.PutUint32(p[32:36], f.TotalChunks)
	return seal(b, h, 36)
}

// ParseFIN decodes a FIN payload.
func ParseFIN(p []byte) (FIN, error) {
	if len(p) != 36 {
		return FIN{}, ErrBadFrame
	}
	var f FIN
	copy(f.Digest[:], p[0:32])
	f.TotalChunks = binary.BigEndian.Uint32(p[32:36])
	return f, nil
}

// PutFINACK encodes a FIN-ACK frame (status 1).
func PutFINACK(b []byte, h Header, status uint8) int {
	h.Type = TypeFINACK
	b[HeaderLen] = status
	return seal(b, h, 1)
}

// ParseFINACK decodes a FIN-ACK payload.
func ParseFINACK(p []byte) (uint8, error) {
	if len(p) != 1 {
		return 0, ErrBadFrame
	}
	return p[0], nil
}
