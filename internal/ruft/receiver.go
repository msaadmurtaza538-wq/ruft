package ruft

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"
)

const (
	lingerDuration = 600 * time.Millisecond
	recvIdleWait   = 120 * time.Second
)

type RecvConfig struct {
	Listen string
	OutDir string
}

type RecvStats struct {
	OutPath   string
	Bytes     uint64
	Arrivals  uint64
	Reordered uint64
	SHA256OK  bool
}

func RecvFile(cfg RecvConfig) (RecvStats, error) {
	if err := os.MkdirAll(cfg.OutDir, 0o755); err != nil {
		return RecvStats{}, err
	}

	laddr, err := net.ResolveUDPAddr("udp", cfg.Listen)
	if err != nil {
		return RecvStats{}, err
	}
	conn, err := net.ListenUDP("udp", laddr)
	if err != nil {
		return RecvStats{}, err
	}
	defer conn.Close()
	_ = conn.SetReadBuffer(4 << 20)
	_ = conn.SetWriteBuffer(4 << 20)

	buf := make([]byte, 65535)

	var (
		hasSession bool
		syn        SynMsg
		peerAddr   *net.UDPAddr
		partPath   string
		finalPath  string
		partFile   *os.File
		gotChunk     []bool
		gotCount     uint32
		recvStart    time.Time
		lastProgress time.Time
		arrivals     uint64
		reordered  uint64
		hasMaxPN   bool
		maxPN      uint64
		finalized  bool
		shaOK      bool
		lingerEnd  time.Time
	)

	cleanupPart := func() {
		if partFile != nil {
			_ = partFile.Close()
			partFile = nil
		}
		if partPath != "" && !finalized {
			_ = os.Remove(partPath)
		}
	}
	defer cleanupPart()

	for {
		var deadline time.Time
		if finalized {
			deadline = lingerEnd
		} else {
			deadline = time.Now().Add(recvIdleWait)
		}
		_ = conn.SetReadDeadline(deadline)
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				if finalized {
					return RecvStats{
						OutPath:   finalPath,
						Bytes:     syn.FileSize,
						Arrivals:  arrivals,
						Reordered: reordered,
						SHA256OK:  shaOK,
					}, nil
				}
				return RecvStats{}, errors.New("receive timeout waiting for transfer")
			}
			return RecvStats{}, err
		}
		if n == 0 {
			continue
		}

		pkt := buf[:n]
		switch pkt[0] {
		case PktSYN:
			msg, err := DecodeSYN(pkt)
			if err != nil {
				continue
			}
			if !hasSession {
				hasSession = true
				syn = msg
				peerAddr = addr
				baseName := filepath.Base(msg.Filename)
				if baseName == "." || baseName == "" || baseName == string(filepath.Separator) {
					baseName = "received.bin"
				}
				finalPath = filepath.Join(cfg.OutDir, baseName)
				partPath = finalPath + ".part"
				partFile, err = os.OpenFile(partPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o644)
				if err != nil {
					return RecvStats{}, err
				}
				if msg.FileSize > 0 {
					if err := partFile.Truncate(int64(msg.FileSize)); err != nil {
						return RecvStats{}, err
					}
				}
				gotChunk = make([]bool, msg.TotalChunks)
				recvStart = time.Now()
				lastProgress = recvStart
			}
			if msg.ConnID == syn.ConnID {
				_, _ = conn.WriteToUDP(EncodeSYNACK(syn.ConnID), addr)
			}

		case PktDATA:
			if !hasSession {
				continue
			}
			id, pn, chunkIdx, payload, err := DecodeDATA(pkt)
			if err != nil || id != syn.ConnID {
				continue
			}
			arrivals++
			if hasMaxPN && pn < maxPN {
				reordered++
			}
			if !hasMaxPN || pn > maxPN {
				maxPN = pn
				hasMaxPN = true
			}
			if chunkIdx < syn.TotalChunks && !gotChunk[chunkIdx] {
				off := int64(chunkIdx) * int64(syn.ChunkSize)
				if _, err := partFile.WriteAt(payload, off); err != nil {
					return RecvStats{}, err
				}
				gotChunk[chunkIdx] = true
				gotCount++
				if time.Since(lastProgress) >= 120*time.Millisecond {
					printProgress("Receiving", gotCount, syn.TotalChunks, syn.FileSize, time.Since(recvStart), false)
					lastProgress = time.Now()
				}
			}
			_, _ = conn.WriteToUDP(EncodeACK(syn.ConnID, pn), addr)

		case PktFIN:
			if !hasSession {
				continue
			}
			id, _, err := DecodeFIN(pkt)
			if err != nil || id != syn.ConnID {
				continue
			}
			if !finalized {
				allGot := true
				for _, g := range gotChunk {
					if !g {
						allGot = false
						break
					}
				}
				if allGot {
					if err := partFile.Close(); err != nil {
						return RecvStats{}, err
					}
					partFile = nil
					digest, err := fileSHA256(partPath)
					if err != nil {
						return RecvStats{}, err
					}
					if digest == syn.SHA256 {
						if err := os.Rename(partPath, finalPath); err != nil {
							return RecvStats{}, err
						}
						printProgress("Receiving", syn.TotalChunks, syn.TotalChunks, syn.FileSize, time.Since(recvStart), true)
						shaOK = true
						finalized = true
						lingerEnd = time.Now().Add(lingerDuration)
					} else {
						shaOK = false
						finalized = true
						lingerEnd = time.Now().Add(lingerDuration)
					}
				}
			}
			if finalized {
				_, _ = conn.WriteToUDP(EncodeFINACK(syn.ConnID, shaOK, arrivals, reordered), peerAddr)
				if !shaOK {
					_ = os.Remove(partPath)
					return RecvStats{}, fmt.Errorf("SHA-256 verification failed for %s", finalPath)
				}
			}
		}
	}
}

func fileSHA256(path string) ([32]byte, error) {
	var zero [32]byte
	data, err := os.ReadFile(path)
	if err != nil {
		return zero, err
	}
	return sha256.Sum256(data), nil
}
