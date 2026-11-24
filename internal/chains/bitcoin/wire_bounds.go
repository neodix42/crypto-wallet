package bitcoin

import "encoding/binary"

// preflightRawTransaction validates the byte layout without allocating from
// peer-declared counts. btcd's wire decoder bounds counts against its larger
// network-message limit; these tighter bounds tie every array to bytes already
// present in this wallet's much smaller response. Script execution and canonical
// serialization remain the responsibility of the ordinary decoder and signer.
func preflightRawTransaction(raw []byte) error {
	if len(raw) == 0 || len(raw) > MaxPayloadBytes {
		return errInvalid
	}
	position := 0
	skip := func(count uint64) bool {
		if count > uint64(len(raw)-position) {
			return false
		}
		position += int(count)
		return true
	}
	variable := func() (uint64, bool) {
		if position == len(raw) {
			return 0, false
		}
		prefix := raw[position]
		position++
		switch prefix {
		case 0xfd:
			if !skip(2) {
				return 0, false
			}
			value := uint64(binary.LittleEndian.Uint16(raw[position-2 : position]))
			return value, value >= 0xfd
		case 0xfe:
			if !skip(4) {
				return 0, false
			}
			value := uint64(binary.LittleEndian.Uint32(raw[position-4 : position]))
			return value, value > 0xffff
		case 0xff:
			if !skip(8) {
				return 0, false
			}
			value := binary.LittleEndian.Uint64(raw[position-8 : position])
			return value, value > 0xffffffff
		default:
			return uint64(prefix), true
		}
	}
	script := func() bool {
		length, ok := variable()
		return ok && skip(length)
	}
	if !skip(4) {
		return errInvalid
	}
	inputs, ok := variable()
	if !ok {
		return errInvalid
	}
	witness := inputs == 0
	if witness {
		if !skip(1) || raw[position-1] != 1 {
			return errInvalid
		}
		inputs, ok = variable()
	}
	// An input needs at least a 36-byte outpoint, one script-length byte and
	// four sequence bytes, regardless of whether a witness follows it.
	if !ok || inputs == 0 || inputs > uint64((len(raw)-position)/41) {
		return errInvalid
	}
	for count := uint64(0); count < inputs; count++ {
		if !skip(36) || !script() || !skip(4) {
			return errInvalid
		}
	}
	outputs, ok := variable()
	if !ok || outputs == 0 || outputs > uint64((len(raw)-position)/9) {
		return errInvalid
	}
	for count := uint64(0); count < outputs; count++ {
		if !skip(8) || !script() {
			return errInvalid
		}
	}
	if witness {
		for count := uint64(0); count < inputs; count++ {
			items, ok := variable()
			// Even an empty item needs its own length byte. This prevents a
			// tiny malicious count varint from allocating millions of slices.
			if !ok || items > uint64(len(raw)-position) {
				return errInvalid
			}
			for item := uint64(0); item < items; item++ {
				if !script() {
					return errInvalid
				}
			}
		}
	}
	if !skip(4) || position != len(raw) {
		return errInvalid
	}
	return nil
}
