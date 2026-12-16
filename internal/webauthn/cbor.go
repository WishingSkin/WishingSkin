// Package webauthn implements minimal WebAuthn registration and assertion verification using only the Go standard library.
package webauthn

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"unicode/utf8"
)

const (
	maxCBORDepth = 16
	maxCBORItems = 256
	maxCBORBytes = 65536
)

var (
	errInvalidCBOR = errors.New("invalid cbor encoding")
	errCBORLimit   = errors.New("cbor input exceeds limits")
)

// CBORPair represents one key-value pair in a decoded CBOR map.
type CBORPair struct {
	Key any
	Val any
}

// CBORMap preserves map entries without relying on Go map hashability for arbitrary keys.
type CBORMap []CBORPair

func (m CBORMap) getIntKey(target int64) (any, bool) {
	for _, p := range m {
		if k, ok := asInt64(p.Key); ok && k == target {
			return p.Val, true
		}
	}
	return nil, false
}

func (m CBORMap) getStringKey(target string) (any, bool) {
	for _, p := range m {
		if k, ok := p.Key.(string); ok && k == target {
			return p.Val, true
		}
	}
	return nil, false
}

func asInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case uint64:
		if n <= math.MaxInt64 {
			return int64(n), true
		}
	}
	return 0, false
}

// DecodeCBOR decodes a single CBOR item and requires no trailing bytes.
func DecodeCBOR(data []byte) (any, error) {
	val, rest, err := DecodeCBORPrefix(data)
	if err != nil {
		return nil, err
	}
	if len(rest) != 0 {
		return nil, errInvalidCBOR
	}
	return val, nil
}

// DecodeCBORPrefix decodes one CBOR item from data and returns the remaining unread slice.
func DecodeCBORPrefix(data []byte) (any, []byte, error) {
	d := &cborDecoder{src: data}
	val, err := d.decode(0)
	if err != nil {
		return nil, nil, err
	}
	return val, d.src[d.pos:], nil
}

type cborDecoder struct {
	src []byte
	pos int
}

func (d *cborDecoder) readByte() (byte, error) {
	if d.pos >= len(d.src) {
		return 0, errInvalidCBOR
	}
	b := d.src[d.pos]
	d.pos++
	return b, nil
}

func (d *cborDecoder) readN(n int) ([]byte, error) {
	if n < 0 || n > maxCBORBytes || d.pos+n > len(d.src) {
		return nil, errInvalidCBOR
	}
	out := d.src[d.pos : d.pos+n]
	d.pos += n
	return out, nil
}

func (d *cborDecoder) readUint(ai byte) (uint64, error) {
	switch {
	case ai < 24:
		return uint64(ai), nil
	case ai == 24:
		b, err := d.readByte()
		return uint64(b), err
	case ai == 25:
		b, err := d.readN(2)
		if err != nil {
			return 0, err
		}
		return uint64(binary.BigEndian.Uint16(b)), nil
	case ai == 26:
		b, err := d.readN(4)
		if err != nil {
			return 0, err
		}
		return uint64(binary.BigEndian.Uint32(b)), nil
	case ai == 27:
		b, err := d.readN(8)
		if err != nil {
			return 0, err
		}
		return binary.BigEndian.Uint64(b), nil
	default:
		return 0, errInvalidCBOR
	}
}

func (d *cborDecoder) decode(depth int) (any, error) {
	if depth > maxCBORDepth {
		return nil, errCBORLimit
	}
	head, err := d.readByte()
	if err != nil {
		return nil, err
	}
	major := head >> 5
	ai := head & 0x1f

	switch major {
	case 0: // unsigned integer
		u, err := d.readUint(ai)
		if err != nil {
			return nil, err
		}
		if u <= math.MaxInt64 {
			return int64(u), nil
		}
		return u, nil

	case 1: // negative integer: -1 - u
		u, err := d.readUint(ai)
		if err != nil {
			return nil, err
		}
		if u > math.MaxInt64 {
			return nil, errCBORLimit
		}
		return -1 - int64(u), nil

	case 2: // byte string
		if ai == 31 {
			return nil, errInvalidCBOR
		}
		n, err := d.readUint(ai)
		if err != nil {
			return nil, err
		}
		if n > maxCBORBytes {
			return nil, errCBORLimit
		}
		raw, err := d.readN(int(n))
		if err != nil {
			return nil, err
		}
		cp := make([]byte, len(raw))
		copy(cp, raw)
		return cp, nil

	case 3: // text string
		if ai == 31 {
			return nil, errInvalidCBOR
		}
		n, err := d.readUint(ai)
		if err != nil {
			return nil, err
		}
		if n > maxCBORBytes {
			return nil, errCBORLimit
		}
		raw, err := d.readN(int(n))
		if err != nil {
			return nil, err
		}
		if !utf8.Valid(raw) {
			return nil, errInvalidCBOR
		}
		return string(raw), nil

	case 4: // array
		if ai == 31 {
			return nil, errInvalidCBOR
		}
		n, err := d.readUint(ai)
		if err != nil {
			return nil, err
		}
		if n > maxCBORItems {
			return nil, errCBORLimit
		}
		arr := make([]any, int(n))
		for i := range int(n) {
			v, err := d.decode(depth + 1)
			if err != nil {
				return nil, err
			}
			arr[i] = v
		}
		return arr, nil

	case 5: // map
		if ai == 31 {
			return nil, errInvalidCBOR
		}
		n, err := d.readUint(ai)
		if err != nil {
			return nil, err
		}
		if n > maxCBORItems {
			return nil, errCBORLimit
		}
		m := make(CBORMap, int(n))
		for i := range int(n) {
			k, err := d.decode(depth + 1)
			if err != nil {
				return nil, err
			}
			v, err := d.decode(depth + 1)
			if err != nil {
				return nil, err
			}
			m[i] = CBORPair{Key: k, Val: v}
		}
		return m, nil

	case 6: // semantic tag (unwrap)
		if _, err := d.readUint(ai); err != nil {
			return nil, err
		}
		return d.decode(depth + 1)

	case 7: // simple values
		switch ai {
		case 20:
			return false, nil
		case 21:
			return true, nil
		case 22, 23:
			return nil, nil
		case 24:
			b, err := d.readByte()
			if err != nil {
				return nil, err
			}
			return b, nil
		case 25:
			if _, err := d.readN(2); err != nil {
				return nil, err
			}
			return nil, nil
		case 26:
			if _, err := d.readN(4); err != nil {
				return nil, err
			}
			return nil, nil
		case 27:
			if _, err := d.readN(8); err != nil {
				return nil, err
			}
			return nil, nil
		default:
			return nil, fmt.Errorf("%w: unsupported simple value %d", errInvalidCBOR, ai)
		}
	}
	return nil, errInvalidCBOR
}
