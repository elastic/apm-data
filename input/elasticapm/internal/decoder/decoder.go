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
	"io"
)

type Decoder interface {
	Decode(v interface{}) error
}

// JSONDecodable is implemented by generated model structs that support
// zero-reflection JSON decoding via Scanner.
type JSONDecodable interface {
	DecodeJSON(s *Scanner) error
}

// BytesDecoder is an optional interface implemented by Decoders that expose
// raw JSON bytes for zero-reflection decoding without boxing the target struct.
type BytesDecoder interface {
	// NextJSONBytes returns the raw JSON bytes for the next value along with
	// any trailing stream error (such as io.EOF) to return on successful decode.
	// When ok is false, the caller should return streamErr without decoding.
	NextJSONBytes() (line []byte, streamErr error, ok bool)
	// StringCache returns a per-decoder StringCache for interning and batching
	// decoded JSON strings, or nil if caching is disabled.
	StringCache() *StringCache
	// DecodeError returns the error to report when decoding the bytes
	// returned by NextJSONBytes failed with err.
	DecodeError(err error) error
}

type jsonDecoderState struct {
	buf    []byte
	pos    int
	loaded bool
}

// JSONDecoder decodes the JSON value held by an io.Reader.
type JSONDecoder struct {
	reader io.Reader
	state  *jsonDecoderState
}

// NewJSONDecoder returns a JSONDecoder reading from r. Numbers are decoded
// as a json.Number instead of a float64 into an interface{}.
func NewJSONDecoder(r io.Reader) JSONDecoder {
	return JSONDecoder{
		reader: r,
		state:  &jsonDecoderState{},
	}
}

// Decode decodes the next JSON value into v, using zero-reflection decoding
// when v implements JSONDecodable and encoding/json otherwise.
func (d JSONDecoder) Decode(v interface{}) error {
	line, streamErr, hasData := d.NextJSONBytes()
	if !hasData {
		return streamErr
	}
	if err := decodeJSON(line, v, d.StringCache()); err != nil {
		return d.DecodeError(err)
	}
	return streamErr
}

// decodeJSON decodes the JSON value at the start of data into v, using
// zero-reflection decoding when v implements JSONDecodable and encoding/json
// otherwise. Any data following the value is ignored.
func decodeJSON(data []byte, v interface{}, cache *StringCache) error {
	if jd, ok := v.(JSONDecodable); ok {
		s := NewScannerWithCache(data, cache)
		return s.WrapError(jd.DecodeJSON(&s), InValue, "")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(v)
}

// StringCache implements BytesDecoder for JSONDecoder.
func (d JSONDecoder) StringCache() *StringCache {
	return nil
}

// NextJSONBytes implements BytesDecoder for JSONDecoder.
func (d JSONDecoder) NextJSONBytes() ([]byte, error, bool) {
	if d.state == nil {
		return nil, io.EOF, false
	}
	if !d.state.loaded {
		data, err := io.ReadAll(d.reader)
		d.state.buf = data
		d.state.loaded = true
		if err != nil {
			return nil, err, false
		}
	}
	if d.state.pos >= len(d.state.buf) {
		return nil, io.EOF, false
	}
	line := d.state.buf[d.state.pos:]
	d.state.pos = len(d.state.buf)
	return line, nil, true
}

// DecodeError implements BytesDecoder for JSONDecoder.
func (d JSONDecoder) DecodeError(err error) error {
	return err
}
