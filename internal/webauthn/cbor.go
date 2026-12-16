package webauthn

import (
	"encoding/binary"
	"errors"
	"math"
)

// The CBOR WebAuthn needs (RFC 8949, as CTAP2 writes it): definite
// lengths only; integers, byte and text strings, arrays, maps, the simple
// values false, true and null; tags are read through. Enough for an
// attestation object and a COSE key, nothing more.

var errCBOR = errors.New("webauthn: malformed CBOR")

const maxDepth = 16

// decodeCBOR reads one item from b: uint64 or int64 for an integer
// (int64 when negative), []byte, string, []any, map[any]any (keys int64,
// uint64 or string), bool, nil. It returns what follows the item.
func decodeCBOR(b []byte) (any, []byte, error) { return decodeItem(b, 0) }

func decodeItem(b []byte, depth int) (any, []byte, error) {
	if depth > maxDepth || len(b) == 0 {
		return nil, nil, errCBOR
	}
	major, info := b[0]>>5, b[0]&0x1f
	b = b[1:]
	var arg uint64
	switch {
	case info < 24:
		arg = uint64(info)
	case info == 24:
		if len(b) < 1 {
			return nil, nil, errCBOR
		}
		arg, b = uint64(b[0]), b[1:]
	case info == 25:
		if len(b) < 2 {
			return nil, nil, errCBOR
		}
		arg, b = uint64(binary.BigEndian.Uint16(b)), b[2:]
	case info == 26:
		if len(b) < 4 {
			return nil, nil, errCBOR
		}
		arg, b = uint64(binary.BigEndian.Uint32(b)), b[4:]
	case info == 27:
		if len(b) < 8 {
			return nil, nil, errCBOR
		}
		arg, b = binary.BigEndian.Uint64(b), b[8:]
	default:
		return nil, nil, errCBOR // indefinite lengths and reserved values
	}
	switch major {
	case 0:
		return arg, b, nil
	case 1:
		if arg > math.MaxInt64 {
			return nil, nil, errCBOR
		}
		return -1 - int64(arg), b, nil
	case 2, 3:
		if arg > uint64(len(b)) {
			return nil, nil, errCBOR
		}
		v := b[:arg]
		if major == 3 {
			return string(v), b[arg:], nil
		}
		return append([]byte(nil), v...), b[arg:], nil
	case 4:
		if arg > uint64(len(b)) {
			return nil, nil, errCBOR
		}
		out := make([]any, 0, arg)
		for range arg {
			var v any
			var err error
			if v, b, err = decodeItem(b, depth+1); err != nil {
				return nil, nil, err
			}
			out = append(out, v)
		}
		return out, b, nil
	case 5:
		if arg > uint64(len(b)) {
			return nil, nil, errCBOR
		}
		out := make(map[any]any, arg)
		for range arg {
			var k, v any
			var err error
			if k, b, err = decodeItem(b, depth+1); err != nil {
				return nil, nil, err
			}
			switch k.(type) {
			case uint64, int64, string:
			default:
				return nil, nil, errCBOR
			}
			if v, b, err = decodeItem(b, depth+1); err != nil {
				return nil, nil, err
			}
			out[k] = v
		}
		return out, b, nil
	case 6:
		return decodeItem(b, depth+1)
	case 7:
		switch arg {
		case 20:
			return false, b, nil
		case 21:
			return true, b, nil
		case 22:
			return nil, b, nil
		}
	}
	return nil, nil, errCBOR
}

// intKey reads an integer map key (COSE's labels).
func intKey(m map[any]any, k int64) (any, bool) {
	if k >= 0 {
		v, ok := m[uint64(k)]
		return v, ok
	}
	v, ok := m[k]
	return v, ok
}

func asInt(v any) (int64, bool) {
	switch x := v.(type) {
	case uint64:
		if x > math.MaxInt64 {
			return 0, false
		}
		return int64(x), true
	case int64:
		return x, true
	}
	return 0, false
}
