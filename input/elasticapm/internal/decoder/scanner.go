// Licensed to Elasticsearch B.V. under one or more contributor
// license agreements. See the NOTICE file distributed with
// this work for additional information regarding copyright
// ownership. Elasticsearch B.V. licenses this file to you under
// the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package decoder

import (
	"encoding/binary"
	stdjson "encoding/json"
	"math"
	"math/bits"
	"net/http"
	"strconv"
	"time"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"github.com/elastic/apm-data/input/elasticapm/internal/modeldecoder/nullable"
)

const maxNestingDepth = 10000

// supportedTSFormats lists variations of RFC3339 for supporting
// different formats for the timezone offset.
var supportedTSFormats = [...]string{
	"2006-01-02T15:04:05Z07:00",
	"2006-01-02T15:04:05Z0700",
	"2006-01-02T15:04:05Z07",
}

const (
	stringCacheSize = 256
	minCachedStrLen = 2
	maxCachedStrLen = 256
)

// StringCache interns repeated JSON strings using the same 256-slot open hash
// cache design as encoding/json/v2 so repeated strings across an NDJSON stream
// (filenames, functions, modules, types, header names, etc.) do not reallocate.
type StringCache struct {
	entries [stringCacheSize]string
	dirty   [stringCacheSize / 64]uint64
}

// Reset clears all populated string cache entries so no strings are retained
// across streams.
func (c *StringCache) Reset() {
	for w, m := range c.dirty {
		for m != 0 {
			tz := bits.TrailingZeros64(m)
			c.entries[w*64+tz] = ""
			m &= m - 1
		}
		c.dirty[w] = 0
	}
}

func (c *StringCache) makeString(b []byte) string {
	if len(b) < minCachedStrLen || len(b) > maxCachedStrLen {
		return string(b)
	}
	var h uint32
	switch {
	case len(b) > 8:
		lo := binary.LittleEndian.Uint64(b[:8])
		hi := binary.LittleEndian.Uint64(b[len(b)-8:])
		h = hash64(uint32(lo), uint32(lo>>32)) ^ bits.RotateLeft32(hash64(uint32(hi), uint32(hi>>32)), 13) ^ uint32(len(b))*0x9e3779b1
	case len(b) == 8:
		lo := binary.LittleEndian.Uint64(b[:8])
		h = hash64(uint32(lo), uint32(lo>>32))
	case len(b) >= 4:
		lo := binary.LittleEndian.Uint32(b[:4])
		hi := binary.LittleEndian.Uint32(b[len(b)-4:])
		h = hash64(lo, hi) ^ uint32(len(b))*0x9e3779b1
	default:
		lo := binary.LittleEndian.Uint16(b[:2])
		hi := binary.LittleEndian.Uint16(b[len(b)-2:])
		h = hash64(uint32(lo), uint32(hi)) ^ uint32(len(b))*0x9e3779b1
	}
	i := h & (stringCacheSize - 1)
	if s := c.entries[i]; s == string(b) {
		return s
	}
	s := string(b)
	c.entries[i] = s
	c.dirty[i>>6] |= 1 << (i & 63)
	return s
}

// hash64 is XXH32 over an 8-byte window without final avalanche mixing,
// matching encoding/json/v2's string cache hash.
func hash64(lo, hi uint32) uint32 {
	const (
		prime3 = 0xc2b2ae3d
		prime4 = 0x27d4eb2f
		prime5 = 0x165667b1
	)
	h := uint32(prime5 + 8)
	h += lo * prime3
	h = bits.RotateLeft32(h, 17) * prime4
	h += hi * prime3
	h = bits.RotateLeft32(h, 17) * prime4
	return h
}

// Scanner is a zero-reflection JSON scanner operating directly on a byte slice.
type Scanner struct {
	cache *StringCache
	data  []byte
	pos   int
}

// NewScanner returns a Scanner positioned at the beginning of data.
func NewScanner(data []byte) Scanner {
	return Scanner{data: data}
}

// NewScannerWithCache returns a Scanner positioned at the beginning of data
// that uses cache (when non-nil) to intern and batch decoded Go strings.
func NewScannerWithCache(data []byte, cache *StringCache) Scanner {
	return Scanner{data: data, cache: cache}
}

func (s *Scanner) allocString(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if s.cache != nil {
		return s.cache.makeString(b)
	}
	return string(b)
}

// Pos returns the current byte offset in the input slice.
func (s *Scanner) Pos() int {
	return s.pos
}

// safeStringChar is true for bytes that may appear verbatim in a JSON string
// (all bytes >= 0x20 except '"' and '\\').
var safeStringChar = func() [256]bool {
	var t [256]bool
	for i := 0x20; i < 256; i++ {
		t[i] = true
	}
	t['"'] = false
	t['\\'] = false
	return t
}()

func (s *Scanner) skipSpace() {
	data := s.data
	pos := s.pos
	if pos < len(data) && data[pos] > ' ' {
		return
	}
	for pos < len(data) {
		c := data[pos]
		if c > ' ' || (c != ' ' && c != '\t' && c != '\n' && c != '\r') {
			break
		}
		pos++
	}
	s.pos = pos
}

func (s *Scanner) consumeNull() error {
	if s.pos+4 <= len(s.data) &&
		s.data[s.pos] == 'n' &&
		s.data[s.pos+1] == 'u' &&
		s.data[s.pos+2] == 'l' &&
		s.data[s.pos+3] == 'l' {
		s.pos += 4
		return nil
	}
	return s.failLiteral("null", errExpectedNull)
}

// ReadObjectStart consumes '{' or null. It returns (true, nil) if the object
// has at least one key-value pair to read, and (false, nil) if the value was
// null or an empty object "{}".
func (s *Scanner) ReadObjectStart() (bool, error) {
	s.skipSpace()
	if s.pos >= len(s.data) {
		return false, errExpectedObject
	}
	switch s.data[s.pos] {
	case '{':
		s.pos++
		s.skipSpace()
		if s.pos < len(s.data) && s.data[s.pos] == '}' {
			s.pos++
			return false, nil
		}
		return true, nil
	case 'n':
		return false, s.consumeNull()
	default:
		return false, errExpectedObject
	}
}

// ReadObjectMore consumes ',' (returning true) or '}' (returning false).
func (s *Scanner) ReadObjectMore() (bool, error) {
	s.skipSpace()
	if s.pos >= len(s.data) {
		return false, errExpectedObjectSep
	}
	switch s.data[s.pos] {
	case ',':
		s.pos++
		return true, nil
	case '}':
		s.pos++
		return false, nil
	default:
		return false, errExpectedObjectSep
	}
}

// ReadArrayStart consumes '[' or null. It returns (true, nil) if the array has
// at least one element, and (false, nil) if the value was null or "[]".
func (s *Scanner) ReadArrayStart() (bool, error) {
	s.skipSpace()
	if s.pos >= len(s.data) {
		return false, errExpectedArray
	}
	switch s.data[s.pos] {
	case '[':
		s.pos++
		s.skipSpace()
		if s.pos >= len(s.data) {
			return false, errUnexpectedEOF
		}
		if s.data[s.pos] == ']' {
			s.pos++
			return false, nil
		}
		return true, nil
	case 'n':
		return false, s.consumeNull()
	default:
		return false, errExpectedArray
	}
}

// ReadArrayMore consumes ',' (returning true) or ']' (returning false).
func (s *Scanner) ReadArrayMore() (bool, error) {
	s.skipSpace()
	if s.pos >= len(s.data) {
		return false, errExpectedArraySep
	}
	switch s.data[s.pos] {
	case ',':
		s.pos++
		return true, nil
	case ']':
		s.pos++
		return false, nil
	default:
		return false, errExpectedArraySep
	}
}

// ReadKey reads a JSON object key and the trailing ':'.
// The returned slice may alias the underlying input buffer when the key
// contains no escape sequences and must not be retained past the decode call.
func (s *Scanner) ReadKey() ([]byte, error) {
	key, err := s.readStringBytes()
	if err != nil {
		switch err {
		case errExpectedString:
			err = errExpectedKey
		case errUnterminatedString:
			err = errUnterminatedKey
		}
		return nil, err
	}
	s.skipSpace()
	if s.pos >= len(s.data) {
		return nil, errExpectedColon
	}
	if s.data[s.pos] != ':' {
		return nil, errExpectedColon
	}
	s.pos++
	return key, nil
}

// ReadKeyString reads a JSON object key and trailing ':', returning a safely
// copied Go string that may outlive the Scanner's underlying buffer.
func (s *Scanner) ReadKeyString() (string, error) {
	key, err := s.ReadKey()
	if err != nil {
		return "", err
	}
	return s.allocString(key), nil
}

// FoldASCII lowercases ASCII uppercase bytes from key into buf and returns true.
// It returns false without modifying buf if key contains no uppercase ASCII
// bytes or if len(key) > len(buf).
func FoldASCII(key []byte, buf *[64]byte) bool {
	if len(key) > len(buf) {
		return false
	}
	hasUpper := false
	for _, b := range key {
		if b >= 'A' && b <= 'Z' {
			hasUpper = true
			break
		}
	}
	if !hasUpper {
		return false
	}
	for i, b := range key {
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		buf[i] = b
	}
	return true
}

func (s *Scanner) readStringBytes() ([]byte, error) {
	s.skipSpace()
	return s.readStringBytesNoSpace()
}

func (s *Scanner) readStringBytesNoSpace() ([]byte, error) {
	data := s.data
	pos := s.pos
	if pos >= len(data) {
		return nil, errExpectedString
	}
	if data[pos] != '"' {
		return nil, errExpectedString
	}
	pos++
	start := pos
	for pos < len(data) && safeStringChar[data[pos]] {
		pos++
	}
	if pos >= len(data) {
		return nil, s.fail(pos, errUnterminatedString)
	}
	c := data[pos]
	if c == '"' {
		s.pos = pos + 1
		return data[start:pos], nil
	}
	if c == '\\' {
		s.pos = start
		return s.readEscapedStringBytes()
	}
	return nil, s.fail(pos, errInvalidString)
}

// ReadString reads a JSON string and returns a safely copied Go string.
func (s *Scanner) ReadString() (string, error) {
	s.skipSpace()
	return s.readStringNoSpace()
}

func (s *Scanner) readStringNoSpace() (string, error) {
	data := s.data
	pos := s.pos
	if pos >= len(data) {
		return "", errExpectedString
	}
	if data[pos] != '"' {
		return "", errExpectedString
	}
	pos++
	start := pos
	for pos+8 <= len(data) {
		w := binary.LittleEndian.Uint64(data[pos:])
		q := w ^ 0x2222222222222222
		b := w ^ 0x5c5c5c5c5c5c5c5c
		mask := (w | (w - 0x2020202020202020) | ((q - 0x0101010101010101) &^ q) | ((b - 0x0101010101010101) &^ b)) & 0x8080808080808080
		if mask != 0 {
			pos += bits.TrailingZeros64(mask) >> 3
			break
		}
		pos += 8
	}
	for pos < len(data) && safeStringChar[data[pos]] {
		pos++
	}
	if pos >= len(data) {
		return "", s.fail(pos, errUnterminatedString)
	}
	c := data[pos]
	if c == '"' {
		s.pos = pos + 1
		return s.allocString(data[start:pos]), nil
	}
	if c == '\\' {
		s.pos = start
		var stackBuf [128]byte
		b, err := s.readEscapedStringInto(stackBuf[:0])
		if err != nil {
			return "", err
		}
		return s.allocString(b), nil
	}
	return "", s.fail(pos, errInvalidString)
}

func (s *Scanner) readEscapedStringBytes() ([]byte, error) {
	return s.readEscapedStringInto(make([]byte, 0, 32))
}

func (s *Scanner) readEscapedStringInto(dst []byte) ([]byte, error) {
	data := s.data
	pos := s.pos
	segStart := pos
	for pos < len(data) {
		c := data[pos]
		if c == '"' {
			dst = append(dst, data[segStart:pos]...)
			s.pos = pos + 1
			return dst, nil
		}
		if c < 0x20 {
			return nil, s.fail(pos, errInvalidString)
		}
		if c != '\\' {
			pos++
			continue
		}
		dst = append(dst, data[segStart:pos]...)
		pos++
		if pos >= len(data) {
			return nil, s.fail(len(data), errUnterminatedString)
		}
		switch data[pos] {
		case '"', '\\', '/':
			dst = append(dst, data[pos])
			pos++
		case 'b':
			dst = append(dst, '\b')
			pos++
		case 'f':
			dst = append(dst, '\f')
			pos++
		case 'n':
			dst = append(dst, '\n')
			pos++
		case 'r':
			dst = append(dst, '\r')
			pos++
		case 't':
			dst = append(dst, '\t')
			pos++
		case 'u':
			if pos+5 > len(data) {
				return nil, s.fail(len(data), errUnterminatedString)
			}
			r1, ok := parseHex4(data[pos+1 : pos+5])
			if !ok {
				return nil, s.failHex4(pos + 1)
			}
			pos += 5
			if utf16.IsSurrogate(r1) {
				if r1 >= 0xD800 && r1 <= 0xDBFF && pos+6 <= len(data) && data[pos] == '\\' && data[pos+1] == 'u' {
					if r2, ok2 := parseHex4(data[pos+2 : pos+6]); ok2 && r2 >= 0xDC00 && r2 <= 0xDFFF {
						r1 = utf16.DecodeRune(r1, r2)
						pos += 6
					} else {
						r1 = utf8.RuneError
					}
				} else {
					r1 = utf8.RuneError
				}
			}
			dst = utf8.AppendRune(dst, r1)
		default:
			return nil, s.fail(pos, errInvalidEscape)
		}
		segStart = pos
	}
	return nil, s.fail(len(data), errUnterminatedString)
}

// failHex4 positions the Scanner at the first non-hexadecimal byte of the
// four-byte unicode escape starting at pos.
func (s *Scanner) failHex4(pos int) scanError {
	for end := pos + 4; pos < end; pos++ {
		c := s.data[pos]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			break
		}
	}
	return s.fail(pos, errInvalidUnicodeEscape)
}

func parseHex4(b []byte) (rune, bool) {
	var r rune
	for i := range 4 {
		c := b[i]
		var v rune
		switch {
		case c >= '0' && c <= '9':
			v = rune(c - '0')
		case c >= 'a' && c <= 'f':
			v = rune(c - 'a' + 10)
		case c >= 'A' && c <= 'F':
			v = rune(c - 'A' + 10)
		default:
			return 0, false
		}
		r = (r << 4) | v
	}
	return r, true
}

// ReadBool reads a JSON boolean (true or false).
func (s *Scanner) ReadBool() (bool, error) {
	s.skipSpace()
	return s.readBoolNoSpace()
}

func (s *Scanner) readBoolNoSpace() (bool, error) {
	data := s.data
	pos := s.pos
	if pos >= len(data) {
		return false, errExpectedBool
	}
	if data[pos] == 't' {
		if pos+4 <= len(data) && data[pos+1] == 'r' && data[pos+2] == 'u' && data[pos+3] == 'e' {
			s.pos = pos + 4
			return true, nil
		}
		return false, s.failLiteral("true", errExpectedTrue)
	}
	if data[pos] == 'f' {
		if pos+5 <= len(data) && data[pos+1] == 'a' && data[pos+2] == 'l' && data[pos+3] == 's' && data[pos+4] == 'e' {
			s.pos = pos + 5
			return false, nil
		}
		return false, s.failLiteral("false", errExpectedFalse)
	}
	return false, errExpectedBool
}

// ReadInt64 reads a JSON integer as int64, rejecting floats and overflow.
func (s *Scanner) ReadInt64() (int64, error) {
	s.skipSpace()
	return s.readInt64NoSpace()
}

func (s *Scanner) readInt64NoSpace() (int64, error) {
	data := s.data
	pos := s.pos
	if pos >= len(data) {
		return 0, errExpectedInteger
	}
	neg := false
	if data[pos] == '-' {
		neg = true
		pos++
		if pos >= len(data) {
			return 0, s.fail(pos, errExpectedInteger)
		}
	}
	c := data[pos]
	if c < '0' || c > '9' {
		return 0, s.fail(pos, errExpectedInteger)
	}
	var u uint64
	if c == '0' {
		pos++
		if pos < len(data) && data[pos] >= '0' && data[pos] <= '9' {
			return 0, s.fail(pos, errLeadingZero)
		}
	} else {
		u = uint64(c - '0')
		pos++
		for pos < len(data) {
			c = data[pos]
			if c < '0' || c > '9' {
				break
			}
			d := uint64(c - '0')
			if u > (math.MaxUint64-d)/10 {
				return 0, s.fail(pos, errIntOverflow)
			}
			u = u*10 + d
			pos++
		}
	}
	if pos < len(data) {
		switch data[pos] {
		case '.', 'e', 'E':
			return 0, s.fail(pos, errFloatAsInteger)
		}
	}
	s.pos = pos
	if neg {
		if u > math.MaxInt64+1 {
			return 0, errIntOverflow
		}
		if u == math.MaxInt64+1 {
			return math.MinInt64, nil
		}
		return -int64(u), nil
	}
	if u > math.MaxInt64 {
		return 0, errIntOverflow
	}
	return int64(u), nil
}

// ReadInt reads a JSON integer as int.
func (s *Scanner) ReadInt() (int, error) {
	v, err := s.ReadInt64()
	if err != nil {
		return 0, err
	}
	if v < math.MinInt || v > math.MaxInt {
		return 0, errIntOverflow
	}
	return int(v), nil
}

// ReadUint64 reads a non-negative JSON integer as uint64.
func (s *Scanner) ReadUint64() (uint64, error) {
	s.skipSpace()
	data := s.data
	pos := s.pos
	if pos >= len(data) {
		return 0, errExpectedInteger
	}
	c := data[pos]
	if c < '0' || c > '9' {
		return 0, s.fail(pos, errExpectedInteger)
	}
	var u uint64
	if c == '0' {
		pos++
		if pos < len(data) && data[pos] >= '0' && data[pos] <= '9' {
			return 0, s.fail(pos, errLeadingZero)
		}
	} else {
		u = uint64(c - '0')
		pos++
		for pos < len(data) {
			c = data[pos]
			if c < '0' || c > '9' {
				break
			}
			d := uint64(c - '0')
			if u > (math.MaxUint64-d)/10 {
				return 0, s.fail(pos, errIntOverflow)
			}
			u = u*10 + d
			pos++
		}
	}
	if pos < len(data) {
		switch data[pos] {
		case '.', 'e', 'E':
			return 0, s.fail(pos, errFloatAsInteger)
		}
	}
	s.pos = pos
	return u, nil
}

func (s *Scanner) scanNumber() (int, int, error) {
	s.skipSpace()
	return s.scanNumberNoSpace()
}

func (s *Scanner) scanNumberNoSpace() (int, int, error) {
	data := s.data
	pos := s.pos
	if pos >= len(data) {
		return 0, 0, errExpectedNumber
	}
	start := pos
	if data[pos] == '-' {
		pos++
		if pos >= len(data) {
			return 0, 0, s.fail(pos, errExpectedNumber)
		}
	}
	c := data[pos]
	if c == '0' {
		pos++
		if pos < len(data) && data[pos] >= '0' && data[pos] <= '9' {
			return 0, 0, s.fail(pos, errLeadingZero)
		}
	} else if c >= '1' && c <= '9' {
		pos++
		for pos < len(data) && data[pos] >= '0' && data[pos] <= '9' {
			pos++
		}
	} else {
		return 0, 0, s.fail(pos, errExpectedNumber)
	}
	if pos < len(data) && data[pos] == '.' {
		pos++
		if pos >= len(data) || data[pos] < '0' || data[pos] > '9' {
			return 0, 0, s.fail(pos, errMissingFraction)
		}
		pos++
		for pos < len(data) && data[pos] >= '0' && data[pos] <= '9' {
			pos++
		}
	}
	if pos < len(data) && (data[pos] == 'e' || data[pos] == 'E') {
		pos++
		if pos < len(data) && (data[pos] == '+' || data[pos] == '-') {
			pos++
		}
		if pos >= len(data) || data[pos] < '0' || data[pos] > '9' {
			return 0, 0, s.fail(pos, errInvalidNumber)
		}
		pos++
		for pos < len(data) && data[pos] >= '0' && data[pos] <= '9' {
			pos++
		}
	}
	s.pos = pos
	return start, pos, nil
}

// ReadFloat64 reads a JSON number as float64.
func (s *Scanner) ReadFloat64() (float64, error) {
	s.skipSpace()
	return s.readFloat64NoSpace()
}

func (s *Scanner) readFloat64NoSpace() (float64, error) {
	start, end, err := s.scanNumberNoSpace()
	if err != nil {
		return 0, err
	}
	// unsafe.String is safe here because strconv.ParseFloat never retains its argument.
	return strconv.ParseFloat(unsafe.String(&s.data[start], end-start), 64)
}

// ReadNullableString reads a JSON string or null into dst.
func (s *Scanner) ReadNullableString(dst *nullable.String) error {
	s.skipSpace()
	if s.pos >= len(s.data) {
		return errExpectedString
	}
	if s.data[s.pos] == 'n' {
		return s.consumeNull()
	}
	v, err := s.readStringNoSpace()
	if err != nil {
		return err
	}
	dst.Set(v)
	return nil
}

// ReadNullableStringUncached reads a JSON string or null into dst without
// consulting or populating the StringCache. Use for high-cardinality fields
// (such as random event IDs) that rarely repeat within a stream.
func (s *Scanner) ReadNullableStringUncached(dst *nullable.String) error {
	s.skipSpace()
	if s.pos >= len(s.data) {
		return errExpectedString
	}
	if s.data[s.pos] == 'n' {
		return s.consumeNull()
	}
	raw, err := s.readStringBytesNoSpace()
	if err != nil {
		return err
	}
	if len(raw) == 0 {
		dst.Set("")
	} else {
		dst.Set(string(raw))
	}
	return nil
}

// ReadNullableInt reads a JSON integer or null into dst.
func (s *Scanner) ReadNullableInt(dst *nullable.Int) error {
	s.skipSpace()
	if s.pos >= len(s.data) {
		return errExpectedInteger
	}
	if s.data[s.pos] == 'n' {
		return s.consumeNull()
	}
	v, err := s.readInt64NoSpace()
	if err != nil {
		return err
	}
	if v < math.MinInt || v > math.MaxInt {
		return errIntOverflow
	}
	dst.Set(int(v))
	return nil
}

// ReadNullableInt64 reads a JSON integer or null into dst.
func (s *Scanner) ReadNullableInt64(dst *nullable.Int64) error {
	s.skipSpace()
	if s.pos >= len(s.data) {
		return errExpectedInteger
	}
	if s.data[s.pos] == 'n' {
		return s.consumeNull()
	}
	v, err := s.readInt64NoSpace()
	if err != nil {
		return err
	}
	dst.Set(v)
	return nil
}

// ReadNullableFloat64 reads a JSON number or null into dst.
func (s *Scanner) ReadNullableFloat64(dst *nullable.Float64) error {
	s.skipSpace()
	if s.pos >= len(s.data) {
		return errExpectedNumber
	}
	if s.data[s.pos] == 'n' {
		return s.consumeNull()
	}
	v, err := s.readFloat64NoSpace()
	if err != nil {
		return err
	}
	dst.Set(v)
	return nil
}

// ReadNullableBool reads a JSON boolean or null into dst.
func (s *Scanner) ReadNullableBool(dst *nullable.Bool) error {
	s.skipSpace()
	if s.pos >= len(s.data) {
		return errExpectedBool
	}
	if s.data[s.pos] == 'n' {
		return s.consumeNull()
	}
	v, err := s.readBoolNoSpace()
	if err != nil {
		return err
	}
	dst.Set(v)
	return nil
}

// ReadNullableInterface reads any JSON value (with numbers as json.Number) or null into dst.
func (s *Scanner) ReadNullableInterface(dst *nullable.Interface) error {
	s.skipSpace()
	if s.pos >= len(s.data) {
		return errInvalidValue
	}
	if s.data[s.pos] == 'n' {
		return s.consumeNull()
	}
	v, err := s.readAny(0)
	if err != nil {
		return err
	}
	dst.Set(v)
	return nil
}

// ReadNullableTimeMicrosUnix reads a Unix-microsecond integer, RFC3339 string, or null into dst.
func (s *Scanner) ReadNullableTimeMicrosUnix(dst *nullable.TimeMicrosUnix) error {
	s.skipSpace()
	if s.pos >= len(s.data) {
		return errTimestampType
	}
	c := s.data[s.pos]
	switch {
	case c == 'n':
		return s.consumeNull()
	case c == '-' || (c >= '0' && c <= '9'):
		us, err := s.readInt64NoSpace()
		if err != nil {
			return err
		}
		sec := us / 1000000
		nsec := (us - (sec * 1000000)) * 1000
		dst.Set(time.Unix(sec, nsec).UTC())
		return nil
	case c == '"':
		raw, err := s.readStringBytesNoSpace()
		if err != nil {
			return err
		}
		var tstr string
		if len(raw) > 0 {
			// unsafe.String is safe because time.Parse never retains the input string
			// and any ParseError is discarded below.
			tstr = unsafe.String(&raw[0], len(raw))
		}
		for _, layout := range supportedTSFormats {
			if t, err := time.Parse(layout, tstr); err == nil {
				dst.Set(t.UTC())
				return nil
			}
		}
		return errTimestampFormat
	default:
		return errTimestampType
	}
}

// ReadNullableHTTPHeader reads a JSON object of string or []string values directly into dst.
func (s *Scanner) ReadNullableHTTPHeader(dst *nullable.HTTPHeader) error {
	s.skipSpace()
	if s.pos >= len(s.data) {
		return errHTTPHeaderType
	}
	if s.data[s.pos] == 'n' {
		return s.consumeNull()
	}
	if s.data[s.pos] != '{' {
		return errHTTPHeaderType
	}
	s.pos++
	s.skipSpace()
	if s.pos >= len(s.data) {
		return errExpectedKey
	}
	if s.data[s.pos] == '}' {
		s.pos++
		dst.Set(make(http.Header))
		return nil
	}
	h := make(http.Header, 4)
	for {
		key, err := s.ReadKeyString()
		if err != nil {
			return err
		}
		s.skipSpace()
		if s.pos >= len(s.data) {
			return errInvalidValue
		}
		switch s.data[s.pos] {
		case '"':
			val, err := s.readStringNoSpace()
			if err != nil {
				return err
			}
			h.Add(key, val)
		case '[':
			s.pos++
			s.skipSpace()
			if s.pos >= len(s.data) {
				return errInvalidValue
			}
			if s.data[s.pos] == ']' {
				s.pos++
			} else {
				for {
					s.skipSpace()
					if s.pos < len(s.data) && s.data[s.pos] != '"' {
						return errHTTPHeaderSliceValueType
					}
					val, err := s.readStringNoSpace()
					if err != nil {
						return err
					}
					h.Add(key, val)
					more, err := s.ReadArrayMore()
					if err != nil {
						return err
					}
					if !more {
						break
					}
				}
			}
		default:
			return errHTTPHeaderValueType
		}
		more, err := s.ReadObjectMore()
		if err != nil {
			return err
		}
		if !more {
			dst.Set(h)
			return nil
		}
	}
}

// ReadStringSlice reads a JSON array of strings or null into dst.
func (s *Scanner) ReadStringSlice(dst *[]string) error {
	more, err := s.ReadArrayStart()
	if err != nil {
		return err
	}
	if !more {
		*dst = nil
		return nil
	}
	var out []string
	if cap(*dst) == 0 {
		out = make([]string, 0, 4)
	} else {
		out = (*dst)[:0]
	}
	for {
		s.skipSpace()
		if s.pos >= len(s.data) {
			return errExpectedString
		}
		if s.data[s.pos] == 'n' {
			if err := s.consumeNull(); err != nil {
				return err
			}
			out = append(out, "")
		} else {
			v, err := s.readStringNoSpace()
			if err != nil {
				return err
			}
			out = append(out, v)
		}
		more, err = s.ReadArrayMore()
		if err != nil {
			return err
		}
		if !more {
			*dst = out
			return nil
		}
	}
}

// ReadStringSliceUncached reads a JSON array of strings or null into dst
// without consulting or populating the StringCache.
func (s *Scanner) ReadStringSliceUncached(dst *[]string) error {
	more, err := s.ReadArrayStart()
	if err != nil {
		return err
	}
	if !more {
		*dst = nil
		return nil
	}
	var out []string
	if cap(*dst) == 0 {
		out = make([]string, 0, 4)
	} else {
		out = (*dst)[:0]
	}
	for {
		s.skipSpace()
		if s.pos >= len(s.data) {
			return errExpectedString
		}
		if s.data[s.pos] == 'n' {
			if err := s.consumeNull(); err != nil {
				return err
			}
			out = append(out, "")
		} else {
			raw, err := s.readStringBytesNoSpace()
			if err != nil {
				return err
			}
			if len(raw) == 0 {
				out = append(out, "")
			} else {
				out = append(out, string(raw))
			}
		}
		more, err = s.ReadArrayMore()
		if err != nil {
			return err
		}
		if !more {
			*dst = out
			return nil
		}
	}
}

// ReadFloat64Slice reads a JSON array of numbers or null into dst.
func (s *Scanner) ReadFloat64Slice(dst *[]float64) error {
	more, err := s.ReadArrayStart()
	if err != nil {
		return err
	}
	if !more {
		*dst = nil
		return nil
	}
	out := (*dst)[:0]
	for {
		s.skipSpace()
		if s.pos >= len(s.data) {
			return errInvalidNumber
		}
		if s.data[s.pos] == 'n' {
			if err := s.consumeNull(); err != nil {
				return err
			}
			out = append(out, 0)
		} else {
			v, err := s.ReadFloat64()
			if err != nil {
				return err
			}
			out = append(out, v)
		}
		more, err = s.ReadArrayMore()
		if err != nil {
			return err
		}
		if !more {
			*dst = out
			return nil
		}
	}
}

// ReadUint64Slice reads a JSON array of unsigned integers or null into dst.
func (s *Scanner) ReadUint64Slice(dst *[]uint64) error {
	more, err := s.ReadArrayStart()
	if err != nil {
		return err
	}
	if !more {
		*dst = nil
		return nil
	}
	out := (*dst)[:0]
	for {
		s.skipSpace()
		if s.pos >= len(s.data) {
			return errExpectedInteger
		}
		if s.data[s.pos] == 'n' {
			if err := s.consumeNull(); err != nil {
				return err
			}
			out = append(out, 0)
		} else {
			v, err := s.ReadUint64()
			if err != nil {
				return err
			}
			out = append(out, v)
		}
		more, err = s.ReadArrayMore()
		if err != nil {
			return err
		}
		if !more {
			*dst = out
			return nil
		}
	}
}

// ReadMapStringAny reads a JSON object or null into dst, decoding numbers as json.Number.
func (s *Scanner) ReadMapStringAny(dst *map[string]any) error {
	more, err := s.ReadObjectStart()
	if err != nil {
		return err
	}
	if !more {
		return nil
	}
	m := *dst
	if m == nil {
		m = make(map[string]any, 4)
	}
	for {
		key, err := s.ReadKeyString()
		if err != nil {
			return err
		}
		val, err := s.readAny(1)
		if err != nil {
			return s.WrapError(err, InAny, "")
		}
		m[key] = val
		more, err = s.ReadObjectMore()
		if err != nil {
			return err
		}
		if !more {
			*dst = m
			return nil
		}
	}
}

// ReadAny reads an arbitrary JSON value, decoding numbers as json.Number.
func (s *Scanner) ReadAny() (any, error) {
	return s.readAny(0)
}

func (s *Scanner) readAny(depth int) (any, error) {
	if depth > maxNestingDepth {
		return nil, errMaxDepthExceeded
	}
	s.skipSpace()
	if s.pos >= len(s.data) {
		return nil, errInvalidValue
	}
	c := s.data[s.pos]
	switch {
	case c == '"':
		return s.readStringNoSpace()
	case c == '{':
		s.pos++
		s.skipSpace()
		if s.pos >= len(s.data) {
			return nil, errExpectedKey
		}
		if s.data[s.pos] == '}' {
			s.pos++
			return map[string]any{}, nil
		}
		m := make(map[string]any, 4)
		for {
			key, err := s.ReadKeyString()
			if err != nil {
				return nil, err
			}
			val, err := s.readAny(depth + 1)
			if err != nil {
				return nil, err
			}
			m[key] = val
			more, err := s.ReadObjectMore()
			if err != nil {
				return nil, err
			}
			if !more {
				return m, nil
			}
		}
	case c == '[':
		s.pos++
		s.skipSpace()
		if s.pos >= len(s.data) {
			return nil, errInvalidValue
		}
		if s.data[s.pos] == ']' {
			s.pos++
			return []any{}, nil
		}
		arr := make([]any, 0, 4)
		for {
			val, err := s.readAny(depth + 1)
			if err != nil {
				return nil, err
			}
			arr = append(arr, val)
			more, err := s.ReadArrayMore()
			if err != nil {
				return nil, err
			}
			if !more {
				return arr, nil
			}
		}
	case c == 't' || c == 'f':
		return s.readBoolNoSpace()
	case c == 'n':
		return nil, s.consumeNull()
	case c == '-' || (c >= '0' && c <= '9'):
		start, end, err := s.scanNumberNoSpace()
		if err != nil {
			return nil, err
		}
		return stdjson.Number(s.data[start:end]), nil
	default:
		return nil, errInvalidValue
	}
}

// ReadRawValue skips and returns the raw JSON bytes of the next value.
func (s *Scanner) ReadRawValue() ([]byte, error) {
	s.skipSpace()
	start := s.pos
	if err := s.skipValue(0); err != nil {
		return nil, err
	}
	return s.data[start:s.pos], nil
}

// SkipValue skips over the next JSON value while validating its syntax.
func (s *Scanner) SkipValue() error {
	return s.skipValue(0)
}

func (s *Scanner) skipValue(depth int) error {
	if depth > maxNestingDepth {
		return errMaxDepthExceeded
	}
	s.skipSpace()
	if s.pos >= len(s.data) {
		return errInvalidValue
	}
	c := s.data[s.pos]
	switch {
	case c == '"':
		return s.skipString()
	case c == '{':
		s.pos++
		s.skipSpace()
		if s.pos >= len(s.data) {
			return errExpectedKey
		}
		if s.data[s.pos] == '}' {
			s.pos++
			return nil
		}
		for {
			if err := s.skipString(); err != nil {
				return err
			}
			s.skipSpace()
			if s.pos >= len(s.data) {
				return errExpectedColon
			}
			if s.data[s.pos] != ':' {
				return errExpectedColon
			}
			s.pos++
			if err := s.skipValue(depth + 1); err != nil {
				return err
			}
			more, err := s.ReadObjectMore()
			if err != nil {
				return err
			}
			if !more {
				return nil
			}
		}
	case c == '[':
		s.pos++
		s.skipSpace()
		if s.pos >= len(s.data) {
			return errInvalidValue
		}
		if s.data[s.pos] == ']' {
			s.pos++
			return nil
		}
		for {
			if err := s.skipValue(depth + 1); err != nil {
				return err
			}
			more, err := s.ReadArrayMore()
			if err != nil {
				return err
			}
			if !more {
				return nil
			}
		}
	case c == 't' || c == 'f':
		_, err := s.ReadBool()
		return err
	case c == 'n':
		return s.consumeNull()
	case c == '-' || (c >= '0' && c <= '9'):
		_, _, err := s.scanNumber()
		return err
	default:
		return errInvalidValue
	}
}

func (s *Scanner) skipString() error {
	s.skipSpace()
	data := s.data
	pos := s.pos
	if pos >= len(data) {
		return errExpectedString
	}
	if data[pos] != '"' {
		return errExpectedString
	}
	pos++
	for pos < len(data) {
		for pos < len(data) && safeStringChar[data[pos]] {
			pos++
		}
		if pos >= len(data) {
			return s.fail(pos, errUnterminatedString)
		}
		c := data[pos]
		if c == '"' {
			s.pos = pos + 1
			return nil
		}
		if c < 0x20 {
			return s.fail(pos, errInvalidString)
		}
		// c == '\\'
		pos++
		if pos >= len(data) {
			return s.fail(pos, errUnterminatedString)
		}
		switch data[pos] {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			pos++
		case 'u':
			if pos+5 > len(data) {
				return s.fail(len(data), errUnterminatedString)
			}
			if _, ok := parseHex4(data[pos+1 : pos+5]); !ok {
				return s.failHex4(pos + 1)
			}
			pos += 5
		default:
			return s.fail(pos, errInvalidEscape)
		}
	}
	return s.fail(len(data), errUnterminatedString)
}
