package ruft

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
)

const (
	PktSYN    byte = 1
	PktSYNACK byte = 2
	PktDATA   byte = 3
	PktACK    byte = 4
	PktFIN    byte = 5
	PktFINACK byte = 6

	DefaultChunkSize = 1200

	synHdrSize    = 1 + 8 + 8 + 4 + 4 + 32 + 2 // 59 bytes + filename
	synAckHdrSize = 1 + 8                      // 9 bytes
	dataHdrSize   = 1 + 8 + 8 + 4              // 21 bytes + payload
	ackHdrSize    = 1 + 8 + 8                  // 17 bytes
	finHdrSize    = 1 + 8 + 8                  // 17 bytes
	finAckHdrSize = 1 + 8 + 1 + 8 + 8          // 26 bytes
)

var ErrShortPacket = errors.New("short packet")

func NewConnID() (uint64, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, err
	}
	v := binary.BigEndian.Uint64(b[:])
	if v == 0 {
		v = 1
	}
	return v, nil
}

type SynMsg struct {
	ConnID      uint64
	FileSize    uint64
	ChunkSize   uint32
	TotalChunks uint32
	SHA256      [32]byte
	Filename    string
}

func EncodeSYN(m SynMsg) []byte {
	nameBytes := []byte(m.Filename)
	buf := make([]byte, synHdrSize+len(nameBytes))
	buf[0] = PktSYN
	binary.BigEndian.PutUint64(buf[1:9], m.ConnID)
	binary.BigEndian.PutUint64(buf[9:17], m.FileSize)
	binary.BigEndian.PutUint32(buf[17:21], m.ChunkSize)
	binary.BigEndian.PutUint32(buf[21:25], m.TotalChunks)
	copy(buf[25:57], m.SHA256[:])
	binary.BigEndian.PutUint16(buf[57:59], uint16(len(nameBytes)))
	copy(buf[59:], nameBytes)
	return buf
}

func DecodeSYN(b []byte) (SynMsg, error) {
	if len(b) < synHdrSize || b[0] != PktSYN {
		return SynMsg{}, ErrShortPacket
	}
	nameLen := int(binary.BigEndian.Uint16(b[57:59]))
	if len(b) < synHdrSize+nameLen {
		return SynMsg{}, ErrShortPacket
	}
	var m SynMsg
	m.ConnID = binary.BigEndian.Uint64(b[1:9])
	m.FileSize = binary.BigEndian.Uint64(b[9:17])
	m.ChunkSize = binary.BigEndian.Uint32(b[17:21])
	m.TotalChunks = binary.BigEndian.Uint32(b[21:25])
	copy(m.SHA256[:], b[25:57])
	m.Filename = string(b[59 : 59+nameLen])
	return m, nil
}

func EncodeSYNACK(connID uint64) []byte {
	buf := make([]byte, synAckHdrSize)
	buf[0] = PktSYNACK
	binary.BigEndian.PutUint64(buf[1:9], connID)
	return buf
}

func DecodeSYNACK(b []byte) (uint64, error) {
	if len(b) < synAckHdrSize || b[0] != PktSYNACK {
		return 0, ErrShortPacket
	}
	return binary.BigEndian.Uint64(b[1:9]), nil
}

func EncodeDATA(buf []byte, connID, pn uint64, chunkIdx uint32, payload []byte) []byte {
	need := dataHdrSize + len(payload)
	if cap(buf) < need {
		buf = make([]byte, need)
	} else {
		buf = buf[:need]
	}
	buf[0] = PktDATA
	binary.BigEndian.PutUint64(buf[1:9], connID)
	binary.BigEndian.PutUint64(buf[9:17], pn)
	binary.BigEndian.PutUint32(buf[17:21], chunkIdx)
	copy(buf[21:], payload)
	return buf
}

func DecodeDATA(b []byte) (connID, pn uint64, chunkIdx uint32, payload []byte, err error) {
	if len(b) < dataHdrSize || b[0] != PktDATA {
		return 0, 0, 0, nil, ErrShortPacket
	}
	connID = binary.BigEndian.Uint64(b[1:9])
	pn = binary.BigEndian.Uint64(b[9:17])
	chunkIdx = binary.BigEndian.Uint32(b[17:21])
	payload = b[21:]
	return connID, pn, chunkIdx, payload, nil
}

func EncodeACK(connID, pn uint64) []byte {
	buf := make([]byte, ackHdrSize)
	buf[0] = PktACK
	binary.BigEndian.PutUint64(buf[1:9], connID)
	binary.BigEndian.PutUint64(buf[9:17], pn)
	return buf
}

func DecodeACK(b []byte) (connID, pn uint64, err error) {
	if len(b) < ackHdrSize || b[0] != PktACK {
		return 0, 0, ErrShortPacket
	}
	return binary.BigEndian.Uint64(b[1:9]), binary.BigEndian.Uint64(b[9:17]), nil
}

func EncodeFIN(connID, totalPktsSent uint64) []byte {
	buf := make([]byte, finHdrSize)
	buf[0] = PktFIN
	binary.BigEndian.PutUint64(buf[1:9], connID)
	binary.BigEndian.PutUint64(buf[9:17], totalPktsSent)
	return buf
}

func DecodeFIN(b []byte) (connID, totalPktsSent uint64, err error) {
	if len(b) < finHdrSize || b[0] != PktFIN {
		return 0, 0, ErrShortPacket
	}
	return binary.BigEndian.Uint64(b[1:9]), binary.BigEndian.Uint64(b[9:17]), nil
}

func EncodeFINACK(connID uint64, ok bool, arrivals, reordered uint64) []byte {
	buf := make([]byte, finAckHdrSize)
	buf[0] = PktFINACK
	binary.BigEndian.PutUint64(buf[1:9], connID)
	if ok {
		buf[9] = 1
	}
	binary.BigEndian.PutUint64(buf[10:18], arrivals)
	binary.BigEndian.PutUint64(buf[18:26], reordered)
	return buf
}

func DecodeFINACK(b []byte) (connID uint64, ok bool, arrivals, reordered uint64, err error) {
	if len(b) < finAckHdrSize || b[0] != PktFINACK {
		return 0, false, 0, 0, ErrShortPacket
	}
	connID = binary.BigEndian.Uint64(b[1:9])
	ok = b[9] == 1
	arrivals = binary.BigEndian.Uint64(b[10:18])
	reordered = binary.BigEndian.Uint64(b[18:26])
	return connID, ok, arrivals, reordered, nil
}
