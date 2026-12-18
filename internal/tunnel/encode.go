package tunnel

import "encoding/binary"

// EncodeFrame is a session frame's plaintext (the vectors): type (1 byte),
// seq (8, big-endian), ack (8), then the payload. securelink's Session
// writes these; the cross-test reads its frames back with this layout.
func EncodeFrame(typ byte, seq, ack uint64, p []byte) []byte {
	b := make([]byte, 17+len(p))
	b[0] = typ
	binary.BigEndian.PutUint64(b[1:], seq)
	binary.BigEndian.PutUint64(b[9:], ack)
	copy(b[17:], p)
	return b
}

// EncodeStreamFrame is a stream frame (the vectors).
func EncodeStreamFrame(op byte, id uint32, flags byte, body []byte) []byte {
	return muxFrame(op, id, flags, body)
}
