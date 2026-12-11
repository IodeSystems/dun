package tunnel

// EncodeFrame is a session frame's plaintext (the vectors).
func EncodeFrame(typ byte, seq, ack uint64, p []byte) []byte { return frame(typ, seq, ack, p) }

// EncodeStreamFrame is a stream frame (the vectors).
func EncodeStreamFrame(op byte, id uint32, flags byte, body []byte) []byte {
	return muxFrame(op, id, flags, body)
}
