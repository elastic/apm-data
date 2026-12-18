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
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
)

// decoderOptions configures jsontext.Decoder to be as lenient as the
// decoder has historically been: neither duplicate object names nor
// invalid UTF-8 are rejected.
var decoderOptions = jsonv2.JoinOptions(
	jsontext.AllowDuplicateNames(true),
	jsontext.AllowInvalidUTF8(true),
)

// unmarshalOptions configures encoding/json/v2 for decoding into values
// that do not implement JSONDecodable.
var unmarshalOptions = jsonv2.JoinOptions(
	decoderOptions,
	// Field names are matched case-insensitively, as in encoding/json.
	jsonv2.MatchCaseInsensitiveNames(true),
	// Decode numbers into json.Number rather than float64
	// when decoding into an interface{} value.
	jsonv2.WithUnmarshalers(jsonv2.UnmarshalFromFunc(func(dec *jsontext.Decoder, v *any) error {
		if *v != nil {
			// Leave decoding into a non-empty interface to encoding/json.
			return errors.ErrUnsupported
		}
		val, err := ReadAny(dec, nil)
		if err != nil {
			return err
		}
		*v = val
		return nil
	})),
)

// Decoder decodes JSON values.
type Decoder interface {
	// Decode decodes the next JSON value into v.
	Decode(v any) error

	// Start starts decoding the next JSON value, and returns a
	// jsontext.Decoder positioned at that value, along with the
	// StringCache to decode the value with, which may be nil.
	// It returns a nil jsontext.Decoder if there is no value to decode.
	//
	// Finish must be called after Start, also if Start returned nil,
	// with the error returned by decoding the value, if any.
	// Finish returns the error to report for the decoded value.
	//
	// Start and Finish allow a caller to decode into a value
	// without it escaping to the heap.
	Start() (*jsontext.Decoder, *StringCache)
	Finish(err error) error
}

// JSONDecodable is implemented by types that can decode
// themselves from the next JSON value of a jsontext.Decoder,
// interning strings in strs, which may be nil.
type JSONDecodable interface {
	DecodeJSON(dec *jsontext.Decoder, strs *StringCache) error
}

// JSONDecoder decodes a stream of JSON values from an io.Reader.
type JSONDecoder struct {
	dec *jsontext.Decoder
}

// NewJSONDecoder returns a JSONDecoder where numbers are unmarshaled
// as a json.Number instead of a float64 into an interface{}.
func NewJSONDecoder(r io.Reader) JSONDecoder {
	return JSONDecoder{dec: jsontext.NewDecoder(r, decoderOptions)}
}

// Decode decodes the next JSON value into v.
func (d JSONDecoder) Decode(v any) error {
	return decodeValue(d.dec, nil, v)
}

// Start implements Decoder.
func (d JSONDecoder) Start() (*jsontext.Decoder, *StringCache) { return d.dec, nil }

// Finish implements Decoder.
func (d JSONDecoder) Finish(err error) error { return err }

func decodeValue(dec *jsontext.Decoder, strs *StringCache, v any) error {
	if v, ok := v.(JSONDecodable); ok {
		return v.DecodeJSON(dec, strs)
	}
	return jsonv2.UnmarshalDecode(dec, v, unmarshalOptions)
}

// lineDecoder holds a reusable jsontext.Decoder,
// for decoding a JSON value from the start of a byte slice.
type lineDecoder struct {
	dec jsontext.Decoder
	// strings interns strings across the lines of a stream.
	strings StringCache
	buf     bytes.Buffer
}

// reset returns a jsontext.Decoder reading from line.
func (d *lineDecoder) reset(line []byte) *jsontext.Decoder {
	// jsontext.Decoder decodes directly from the bytes held
	// by a bytes.Buffer, without copying them.
	d.buf = *bytes.NewBuffer(line)
	d.dec.Reset(&d.buf, decoderOptions)
	return &d.dec
}

// UnexpectedKind returns an error reporting that the JSON value
// most recently read from dec, which is of the given kind,
// is not of the expected kind.
func UnexpectedKind(dec *jsontext.Decoder, kind jsontext.Kind, expected string) error {
	return Errorf(dec, "expected JSON %s, but found %s", expected, kindName(kind))
}

func kindName(kind jsontext.Kind) string {
	switch kind {
	case '{':
		return "object"
	case '[':
		return "array"
	}
	return kind.String()
}

// Errorf returns an error for the JSON value most recently read from dec.
func Errorf(dec *jsontext.Decoder, format string, args ...any) error {
	return fmt.Errorf("%s within %q", fmt.Sprintf(format, args...), dec.StackPointer())
}

// ReadNull reads the next JSON value if it is null, and reports whether it was.
func ReadNull(dec *jsontext.Decoder) (bool, error) {
	if dec.PeekKind() != 'n' {
		return false, nil
	}
	_, err := dec.ReadToken()
	return err == nil, err
}

// ReadObjectStart reads the start of a JSON object. It returns false
// if the next value is not an object, in which case err is nil only
// if the value is null.
func ReadObjectStart(dec *jsontext.Decoder) (bool, error) {
	return readStart(dec, '{', "object")
}

// ReadArrayStart reads the start of a JSON array. It returns false
// if the next value is not an array, in which case err is nil only
// if the value is null.
func ReadArrayStart(dec *jsontext.Decoder) (bool, error) {
	return readStart(dec, '[', "array")
}

func readStart(dec *jsontext.Decoder, kind jsontext.Kind, expected string) (bool, error) {
	tok, err := dec.ReadToken()
	if err != nil {
		return false, err
	}
	switch tok.Kind() {
	case kind:
		return true, nil
	case 'n':
		return false, nil
	}
	return false, UnexpectedKind(dec, tok.Kind(), expected)
}

// ReadEnd reads the end of a JSON object or array.
func ReadEnd(dec *jsontext.Decoder) error {
	_, err := dec.ReadToken()
	return err
}

// ReadString reads a JSON string, interning it in strs.
func ReadString(dec *jsontext.Decoder, strs *StringCache) (string, error) {
	s, kind, err := strs.ReadString(dec)
	if err == nil && kind != '"' {
		err = UnexpectedKind(dec, kind, "string")
	}
	return s, err
}

// ReadName reads the name of the next member of a JSON object,
// interning it in strs. It returns false if there is none,
// having read the end of the object unless an error is returned.
func ReadName(dec *jsontext.Decoder, strs *StringCache) (string, bool, error) {
	if strs != nil && dec.PeekKind() == '"' {
		name, _, err := strs.ReadString(dec)
		return name, err == nil, err
	}
	tok, err := dec.ReadToken()
	if err != nil || tok.Kind() == '}' {
		return "", false, err
	}
	return tok.String(), true, nil
}

// ReadBool reads a JSON boolean.
func ReadBool(dec *jsontext.Decoder) (bool, error) {
	tok, err := dec.ReadToken()
	if err != nil {
		return false, err
	}
	switch tok.Kind() {
	case 't', 'f':
		return tok.Bool(), nil
	}
	return false, UnexpectedKind(dec, tok.Kind(), "boolean")
}

// ReadInt64 reads a JSON number that is an integer.
func ReadInt64(dec *jsontext.Decoder) (int64, error) {
	tok, err := dec.ReadToken()
	if err != nil {
		return 0, err
	}
	return TokenInt64(dec, tok)
}

// TokenInt64 returns the integer value of tok,
// which is the token most recently read from dec.
func TokenInt64(dec *jsontext.Decoder, tok jsontext.Token) (int64, error) {
	if tok.Kind() != '0' {
		return 0, UnexpectedKind(dec, tok.Kind(), "number")
	}
	n, err := tok.Int()
	if err != nil {
		return 0, Errorf(dec, "cannot decode JSON number as an integer")
	}
	return n, nil
}

// ReadUint64 reads a JSON number that is an unsigned integer.
func ReadUint64(dec *jsontext.Decoder) (uint64, error) {
	tok, err := dec.ReadToken()
	if err != nil {
		return 0, err
	}
	if tok.Kind() != '0' {
		return 0, UnexpectedKind(dec, tok.Kind(), "number")
	}
	n, err := tok.Uint()
	if err != nil {
		return 0, Errorf(dec, "cannot decode JSON number as an unsigned integer")
	}
	return n, nil
}

// ReadFloat64 reads a JSON number.
func ReadFloat64(dec *jsontext.Decoder) (float64, error) {
	tok, err := dec.ReadToken()
	if err != nil {
		return 0, err
	}
	return TokenFloat64(dec, tok)
}

// TokenFloat64 returns the floating point value of tok,
// which is the token most recently read from dec.
func TokenFloat64(dec *jsontext.Decoder, tok jsontext.Token) (float64, error) {
	if tok.Kind() != '0' {
		return 0, UnexpectedKind(dec, tok.Kind(), "number")
	}
	f, err := tok.Float()
	if err != nil {
		return 0, Errorf(dec, "cannot decode JSON number as a float")
	}
	return f, nil
}

// ReadAny reads the next JSON value like encoding/json decodes into an
// interface{}, except that numbers are decoded as json.Number.
// Strings are interned in strs.
func ReadAny(dec *jsontext.Decoder, strs *StringCache) (any, error) {
	if strs != nil && dec.PeekKind() == '"' {
		s, _, err := strs.ReadString(dec)
		if err != nil {
			return nil, err
		}
		return s, nil
	}
	tok, err := dec.ReadToken()
	if err != nil {
		return nil, err
	}
	return TokenAny(dec, strs, tok)
}

// TokenAny returns the JSON value starting with tok, which is the token
// most recently read from dec, decoding the value like ReadAny.
func TokenAny(dec *jsontext.Decoder, strs *StringCache, tok jsontext.Token) (any, error) {
	switch tok.Kind() {
	case 'n':
		return nil, nil
	case 't', 'f':
		return tok.Bool(), nil
	case '"':
		return tok.String(), nil
	case '0':
		return json.Number(tok.String()), nil
	case '{':
		m := make(map[string]any)
		if err := readMapMembers(dec, strs, m); err != nil {
			return nil, err
		}
		return m, nil
	case '[':
		s := []any{}
		for dec.PeekKind() != ']' {
			val, err := ReadAny(dec, strs)
			if err != nil {
				return nil, err
			}
			s = append(s, val)
		}
		return s, ReadEnd(dec)
	}
	return nil, UnexpectedKind(dec, tok.Kind(), "value")
}

// ReadMap reads a JSON object or null into m, with values decoded
// as by ReadAny. Names and strings are interned in strs.
func ReadMap(dec *jsontext.Decoder, strs *StringCache, m *map[string]any) error {
	if ok, err := ReadObjectStart(dec); !ok {
		if err == nil {
			*m = nil
		}
		return err
	}
	if *m == nil {
		*m = make(map[string]any)
	}
	return readMapMembers(dec, strs, *m)
}

// readMapMembers reads the members and the end of a JSON object into m.
func readMapMembers(dec *jsontext.Decoder, strs *StringCache, m map[string]any) error {
	for {
		key, ok, err := ReadName(dec, strs)
		if !ok {
			return err
		}
		val, err := ReadAny(dec, strs)
		if err != nil {
			return err
		}
		m[key] = val
	}
}

// ReadFloat64Map reads a JSON object or null into m, interning names in strs.
// A null value is decoded as zero.
func ReadFloat64Map(dec *jsontext.Decoder, strs *StringCache, m *map[string]float64) error {
	if ok, err := ReadObjectStart(dec); !ok {
		if err == nil {
			*m = nil
		}
		return err
	}
	if *m == nil {
		*m = make(map[string]float64)
	}
	for {
		key, ok, err := ReadName(dec, strs)
		if !ok {
			return err
		}
		var val float64
		if null, err := ReadNull(dec); err != nil {
			return err
		} else if !null {
			if val, err = ReadFloat64(dec); err != nil {
				return err
			}
		}
		(*m)[key] = val
	}
}

// ReadStringSlice reads a JSON array of strings, or null, into s,
// interning the strings in strs. A null element is decoded as the zero value.
func ReadStringSlice(dec *jsontext.Decoder, strs *StringCache, s *[]string) error {
	if ok, err := ReadArrayStart(dec); !ok {
		if err == nil {
			*s = nil
		}
		return err
	}
	out := (*s)[:0]
	if out == nil {
		out = []string{}
	}
	for dec.PeekKind() != ']' {
		val, kind, err := strs.ReadString(dec)
		if err != nil {
			return err
		}
		if kind != '"' && kind != 'n' {
			return UnexpectedKind(dec, kind, "string")
		}
		out = append(out, val)
	}
	*s = out
	return ReadEnd(dec)
}

// ReadFloat64Slice reads a JSON array of numbers, or null, into s.
// A null element is decoded as the zero value.
func ReadFloat64Slice(dec *jsontext.Decoder, s *[]float64) error {
	if ok, err := ReadArrayStart(dec); !ok {
		if err == nil {
			*s = nil
		}
		return err
	}
	out := (*s)[:0]
	if out == nil {
		out = []float64{}
	}
	for dec.PeekKind() != ']' {
		var val float64
		if null, err := ReadNull(dec); err != nil {
			return err
		} else if !null {
			if val, err = ReadFloat64(dec); err != nil {
				return err
			}
		}
		out = append(out, val)
	}
	*s = out
	return ReadEnd(dec)
}

// ReadUint64Slice reads a JSON array of unsigned integers, or null, into s.
// A null element is decoded as the zero value.
func ReadUint64Slice(dec *jsontext.Decoder, s *[]uint64) error {
	if ok, err := ReadArrayStart(dec); !ok {
		if err == nil {
			*s = nil
		}
		return err
	}
	out := (*s)[:0]
	if out == nil {
		out = []uint64{}
	}
	for dec.PeekKind() != ']' {
		var val uint64
		if null, err := ReadNull(dec); err != nil {
			return err
		} else if !null {
			if val, err = ReadUint64(dec); err != nil {
				return err
			}
		}
		out = append(out, val)
	}
	*s = out
	return ReadEnd(dec)
}
