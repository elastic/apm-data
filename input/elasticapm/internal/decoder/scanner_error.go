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
	"errors"
	"strconv"
)

// scanError identifies why a Scanner read failed. Scanner methods return it
// without allocating; Scanner.WrapError turns it into a descriptive error
// while the Scanner is still positioned at the offending byte.
type scanError uint8

const (
	errUnexpectedEOF scanError = iota + 1
	errExpectedObject
	errExpectedObjectSep
	errExpectedArray
	errExpectedArraySep
	errExpectedKey
	errExpectedColon
	errExpectedString
	errExpectedBool
	errExpectedNull
	errExpectedTrue
	errExpectedFalse
	errExpectedInteger
	errExpectedNumber
	errInvalidString
	errUnterminatedString
	errUnterminatedKey
	errInvalidEscape
	errInvalidUnicodeEscape
	errInvalidNumber
	errMissingFraction
	errLeadingZero
	errFloatAsInteger
	errIntOverflow
	errInvalidValue
	errMaxDepthExceeded
	errTimestampFormat
	errTimestampType
	errHTTPHeaderType
	errHTTPHeaderValueType
	errHTTPHeaderSliceValueType
)

var scanErrorText = [...]string{
	errUnexpectedEOF:            "unexpected end of JSON input",
	errExpectedObject:           "expected '{' or null",
	errExpectedObjectSep:        "expected ',' or '}'",
	errExpectedArray:            "expected '[' or null",
	errExpectedArraySep:         "expected ',' or ']'",
	errExpectedKey:              "expected object key",
	errExpectedColon:            "expected ':'",
	errExpectedString:           "expected string",
	errExpectedBool:             "expected boolean",
	errExpectedNull:             "expected null",
	errExpectedTrue:             "expected true",
	errExpectedFalse:            "expected false",
	errExpectedInteger:          "expected integer",
	errExpectedNumber:           "expected number",
	errInvalidString:            "invalid JSON string",
	errUnterminatedString:       "unterminated JSON string",
	errUnterminatedKey:          "unterminated JSON object key",
	errInvalidEscape:            "invalid escape sequence in JSON string",
	errInvalidUnicodeEscape:     "invalid unicode escape sequence in JSON string",
	errInvalidNumber:            "invalid JSON number",
	errMissingFraction:          "missing digit after decimal point in JSON number",
	errLeadingZero:              "invalid leading zero in JSON number",
	errFloatAsInteger:           "expected integer, found float",
	errIntOverflow:              "integer overflow",
	errInvalidValue:             "invalid JSON value",
	errMaxDepthExceeded:         "exceeded max nesting depth",
	errTimestampFormat:          "failed to parse the provided time string",
	errTimestampType:            "invalid input type for timestamp",
	errHTTPHeaderType:           "invalid input type for HTTPHeader",
	errHTTPHeaderValueType:      "invalid input for HTTPHeader value type",
	errHTTPHeaderSliceValueType: "invalid input for HTTPHeader slice value type",
}

func (e scanError) Error() string {
	if int(e) < len(scanErrorText) && scanErrorText[e] != "" {
		return scanErrorText[e]
	}
	return "invalid JSON"
}

// ErrorContext describes what a Scanner was decoding when a read failed.
// It selects the operation name reported by Scanner.WrapError.
type ErrorContext uint8

const (
	// InValue is the context of a scalar value, or of an error that has
	// already been wrapped.
	InValue ErrorContext = iota
	// InStruct is the context of the keys and separators of a struct with at
	// most MaxSmallStructKeys distinct keys.
	InStruct
	// InLargeStruct is the context of the keys and separators of a struct
	// with more than MaxSmallStructKeys distinct keys.
	InLargeStruct
	// InMap is the context of the keys and separators of a typed map.
	InMap
	// InSlice is the context of the elements and separators of a typed slice.
	InSlice
	// InAny is the context of an untyped value.
	InAny
	// InSkipped is the context of a value that is skipped.
	InSkipped
)

// MaxSmallStructKeys is the number of distinct keys, counting each key and
// its lowercase form, up to which errors in the keys of a struct are reported
// in the InStruct context rather than the InLargeStruct context.
const MaxSmallStructKeys = 10

// fail positions the Scanner at the offending byte and returns err.
func (s *Scanner) fail(pos int, err scanError) scanError {
	s.pos = pos
	return err
}

// failLiteral positions the Scanner at the first byte that deviates from the
// literal expected at the current position, and returns err.
func (s *Scanner) failLiteral(literal string, err scanError) scanError {
	pos := s.pos
	for i := 0; i < len(literal) && pos < len(s.data) && s.data[pos] == literal[i]; i++ {
		pos++
	}
	s.pos = pos
	return err
}

// WrapError returns a descriptive error for err, prefixed with prefix.
//
// It must be called before any further read: when err was returned by a
// Scanner method, the Scanner is positioned at the offending byte, which is
// used to report what was found and an excerpt of the surrounding input.
// Errors from any other source, including errors already returned by
// WrapError, are only prefixed.
//
// The error text has the form
//
//	<prefix><operation>: <message>[, but found <byte>], error found in #<n> byte of ...|<excerpt>|..., bigger context ...|<excerpt>|...
//
// where everything from " but found" onwards holds input data.
func (s *Scanner) WrapError(err error, ctx ErrorContext, prefix string) error {
	if err == nil {
		return nil
	}
	kind, ok := err.(scanError)
	if !ok {
		if prefix == "" {
			return err
		}
		return errors.New(prefix + err.Error())
	}
	return errors.New(prefix + s.describe(kind, ctx))
}

func (s *Scanner) describe(kind scanError, ctx ErrorContext) string {
	var found byte
	if s.pos >= 0 && s.pos < len(s.data) {
		found = s.data[s.pos]
	}
	var op, msg string
	var withFound bool
	switch kind {
	case errTimestampFormat, errTimestampType, errHTTPHeaderType:
		return kind.Error()
	case errHTTPHeaderValueType, errHTTPHeaderSliceValueType:
		return kind.Error() + ": " + goTypeOfValue(found)
	case errExpectedObject:
		msg, withFound = "expect { or n", true
		switch ctx {
		case InStruct, InLargeStruct:
			op = "readObjectStart"
		case InSkipped:
			op = "ReadObjectCB"
		default:
			op = "ReadMapCB"
		}
	case errExpectedKey:
		withFound = true
		switch {
		case ctx == InStruct:
			op, msg = "readFieldHash", `expect "`
		case (ctx == InAny || ctx == InSkipped) && s.afterObjectStart():
			op, msg = "ReadMapCB", `expect " after {`
			if ctx == InSkipped {
				op = "ReadObjectCB"
			}
		case found == 'n':
			// A key starting with 'n' is taken for a malformed null.
			op, msg, withFound = "skipThreeBytes", "expect ull", false
		default:
			op, msg = "ReadString", `expects " or n`
		}
	case errUnterminatedKey:
		if ctx == InStruct {
			op, msg = "readFieldHash", "incomplete field name"
		} else {
			op, msg = "readStringSlowPath", "unexpected end of input"
		}
	case errExpectedColon:
		withFound = true
		switch ctx {
		case InStruct:
			op, msg = "readFieldHash", "expect :"
		case InLargeStruct, InSkipped:
			op, msg = "ReadObject", "expect : after object field"
		default:
			op, msg = "ReadMapCB", "expect : after object field"
		}
	case errExpectedObjectSep:
		switch ctx {
		case InStruct:
			op, msg = "isObjectEnd", "object ended prematurely, unexpected char "+string([]byte{found})
		case InLargeStruct:
			op, msg, withFound = "struct Decode", "expect }", true
		case InAny:
			op, msg = "ReadMapCB", "object not ended with }"
		case InSkipped:
			op, msg = "ReadObjectCB", "object not ended with }"
		default:
			op, msg, withFound = "ReadMapCB", "expect }", true
		}
	case errExpectedArray:
		withFound = true
		switch ctx {
		case InAny, InSkipped:
			op, msg = "ReadArrayCB", "expect [ or n"
		default:
			op, msg = "decode slice", "expect [ or n"
		}
	case errExpectedArraySep:
		withFound = true
		switch ctx {
		case InAny, InSkipped:
			op, msg = "ReadArrayCB", "expect ] in the end"
		default:
			op, msg = "decode slice", "expect ]"
		}
	case errExpectedString:
		op, msg, withFound = "ReadString", `expects " or n`, true
	case errExpectedBool:
		op, msg, withFound = "ReadBool", "expect t or f", true
	case errExpectedNull:
		if ctx == InAny {
			op, msg = "skipFourBytes", "expect null"
		} else {
			op, msg = "skipThreeBytes", "expect ull"
		}
	case errExpectedTrue:
		op, msg = "skipThreeBytes", "expect rue"
	case errExpectedFalse:
		op, msg = "skipFourBytes", "expect alse"
	case errExpectedInteger:
		op, msg = "readUint64", "unexpected character: "+string([]byte{found})
	case errExpectedNumber:
		switch found {
		case ',', ']', '}', ' ', '\t', '\n':
			op, msg = "readFloat64", "empty number"
		case '.':
			op, msg = "readFloat64", "leading dot is invalid"
		default:
			op, msg = "readNumberAsString", "invalid number"
		}
	case errInvalidString:
		op, msg = "ReadString", "invalid control character found: "+strconv.Itoa(int(found))
	case errUnterminatedString:
		op, msg = "readStringSlowPath", "unexpected end of input"
	case errInvalidEscape:
		op, msg = "readEscapedChar", `invalid escape char after \`
	case errInvalidUnicodeEscape:
		op, msg, withFound = "readU4", "expects 0~9 or a~f", true
	case errInvalidNumber:
		op, msg = "readNumberAsString", "invalid number"
	case errMissingFraction:
		switch found {
		case '+', '-', '.', 'e', 'E':
			op, msg = "readFloat64SlowPath", "missing digit after dot"
		default:
			op, msg = "readFloat64SlowPath", "dot can not be last character"
		}
	case errLeadingZero:
		op, msg = "readFloat64", "leading zero is invalid"
	case errFloatAsInteger:
		op, msg = "assertInteger", "can not decode float as int"
	case errIntOverflow:
		op, msg = "readUint64", "overflow"
	case errInvalidValue:
		if ctx == InSkipped {
			op, msg = "Skip", "do not know how to skip: "+strconv.Itoa(int(found))
		} else {
			op, msg = "Read", "unexpected value type: 0"
		}
	case errMaxDepthExceeded:
		op, msg = "incrementDepth", "exceeded max depth"
	default:
		op, msg = "Read", "unexpected end of input"
	}
	if withFound {
		msg += ", but found " + string([]byte{found})
	}

	// The reported position is just past the offending byte.
	head := min(max(s.pos, 0)+1, len(s.data))
	peekStart := max(head-10, 0)
	peek := s.data[peekStart:min(head+10, len(s.data))]
	context := s.data[max(head-50, 0):min(head+50, len(s.data))]
	return op + ": " + msg +
		", error found in #" + strconv.Itoa(head-peekStart) + " byte of ...|" + string(peek) +
		"|..., bigger context ...|" + string(context) + "|..."
}

// afterObjectStart reports whether the Scanner is positioned at the first
// token following the start of an object.
func (s *Scanner) afterObjectStart() bool {
	for pos := min(s.pos, len(s.data)) - 1; pos >= 0; pos-- {
		switch s.data[pos] {
		case ' ', '\t', '\n', '\r':
			continue
		}
		return s.data[pos] == '{'
	}
	return false
}

// goTypeOfValue returns the name of the Go type that the JSON value starting
// with c decodes to when read as an untyped value.
func goTypeOfValue(c byte) string {
	switch {
	case c == '"':
		return "string"
	case c == '{':
		return "map[string]interface {}"
	case c == '[':
		return "[]interface {}"
	case c == 't' || c == 'f':
		return "bool"
	case c == 'n':
		return "<nil>"
	default:
		return "json.Number"
	}
}
