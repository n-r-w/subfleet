package memory

import (
	"encoding/base64"
	"encoding/binary"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Header: version in the high nibble, delegated flag and a three-bit block code.
const (
	referencePrefix        = "mref_"
	managedIDPrefix        = "orch-"
	delegatedIDPrefix      = "sf-"
	versionOne        byte = 0x10
	delegatedFlag     byte = 8
	kindMask          byte = 7
)

// Version one codes are positional. Zero addresses the whole conversation.
func referenceKinds() []BlockKind {
	return []BlockKind{
		"",
		BlockUser,
		BlockAssistant,
		BlockThinking,
		BlockToolCall,
		BlockToolOutput,
		BlockOutcome,
	}
}

// BlockAnchor identifies one kind of content at a rendered history position.
type BlockAnchor struct {
	Cursor int64     // Durable activity position.
	Slot   int       // Entry within a shared activity position.
	Kind   BlockKind // Distinguishes a call from its output.
}

// EncodeRef produces a typed conversation locator, never an authorization grant.
func EncodeRef(key string, delegated bool) string {
	return BlockAnchor{}.Reference(key, delegated)
}

// Reference encodes a block or, for the zero anchor, its entire conversation.
func (a BlockAnchor) Reference(key string, delegated bool) string {
	prefix, header := managedIDPrefix, versionOne
	if delegated {
		prefix, header = delegatedIDPrefix, header|delegatedFlag
	}
	id, ok := sequenceID(key, prefix)
	code := slices.Index(referenceKinds(), a.Kind)
	if !ok || code < 0 || code > int(kindMask) {
		return ""
	}
	if a.Cursor < 0 || a.Slot < 0 || (code == 0 && a != (BlockAnchor{})) || (code != 0 && a.Cursor == 0) {
		return ""
	}
	data := binary.AppendUvarint([]byte{header | byte(code)}, id)
	if code != 0 {
		data = binary.AppendUvarint(data, uint64(a.Cursor))
		data = binary.AppendUvarint(data, uint64(a.Slot))
	}
	data = binary.BigEndian.AppendUint16(data, referenceCRC(data))
	return referencePrefix + base64.RawURLEncoding.EncodeToString(data)
}

// DecodeRef validates both locator kinds before returning the containing conversation.
func DecodeRef(ref string) (key string, delegated, ok bool) {
	key, delegated, _, ok = decodeReference(ref)
	return key, delegated, ok
}

// DecodeAnchor distinguishes a validated block locator from a conversation locator.
func DecodeAnchor(ref string) (BlockAnchor, bool) {
	_, _, anchor, ok := decodeReference(ref)
	return anchor, ok && anchor.Kind != ""
}

// referencePayload checks framing, version, kind and checksum before reading any fields.
func referencePayload(ref string) []byte {
	// One header, up to three integers and a two-byte checksum.
	const maxPayload = 3 + 3*binary.MaxVarintLen64
	encoded, ok := strings.CutPrefix(ref, referencePrefix)
	if !ok || len(encoded) > base64.RawURLEncoding.EncodedLen(maxPayload) ||
		strings.ContainsAny(encoded, "\r\n") {
		return nil
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil || len(raw) < 4 {
		return nil
	}
	data := raw[:len(raw)-2]
	header := data[0]
	code := header & kindMask
	if header & ^(delegatedFlag|kindMask) != versionOne || int(code) >= len(referenceKinds()) ||
		referenceCRC(data) != binary.BigEndian.Uint16(raw[len(data):]) {
		return nil
	}
	return data
}

// decodeReference accepts only canonical version-one payloads with a valid checksum.
func decodeReference(ref string) (key string, delegated bool, anchor BlockAnchor, ok bool) {
	data := referencePayload(ref)
	if data == nil {
		return "", false, BlockAnchor{}, false
	}
	header := data[0]
	code := header & kindMask
	data = data[1:]
	// Consume only minimally encoded unsigned integers, including a possible zero slot.
	next := func() (uint64, bool) {
		value, n := binary.Uvarint(data)
		if n <= 0 || n > 1 && data[n-1] == 0 {
			return 0, false
		}
		data = data[n:]
		return value, true
	}
	id, ok := next()
	if !ok || id == 0 {
		return "", false, BlockAnchor{}, false
	}
	if code != 0 {
		cursor, hasCursor := next()
		slot, hasSlot := next()
		if !hasCursor || !hasSlot || cursor == 0 || cursor > math.MaxInt64 || slot > math.MaxInt {
			return "", false, BlockAnchor{}, false
		}
		anchor = BlockAnchor{
			Cursor: int64(cursor),
			Slot:   int(slot),
			Kind:   referenceKinds()[code],
		}
	}
	if len(data) != 0 {
		return "", false, BlockAnchor{}, false
	}
	delegated = header&delegatedFlag != 0
	prefix := managedIDPrefix
	if delegated {
		prefix = delegatedIDPrefix
	}
	return prefix + strconv.FormatUint(id, 10), delegated, anchor, true
}

// referenceCRC uses CRC-16/CCITT-FALSE to detect accidental copy errors in short tokens.
func referenceCRC(data []byte) uint16 {
	const (
		initial    = 0xffff
		polynomial = 0x1021
		byteBits   = 8
		highBit    = 0x8000
	)
	crc := uint16(initial)
	for _, b := range data {
		crc ^= uint16(b) << byteBits
		for range byteBits {
			if crc&highBit != 0 {
				crc = crc<<1 ^ polynomial
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// CanonicalDelegatedID reports whether value is a positive, canonical subagent ID.
func CanonicalDelegatedID(value string) bool {
	_, ok := sequenceID(value, delegatedIDPrefix)
	return ok
}

// sequenceID accepts positive decimal sequence IDs, not user-supplied protocol tokens.
func sequenceID(value, prefix string) (uint64, bool) {
	digits, ok := strings.CutPrefix(value, prefix)
	if !ok || digits == "" || digits[0] == '0' {
		return 0, false
	}
	n, err := strconv.ParseUint(digits, 10, 64)
	return n, err == nil && n > 0
}
