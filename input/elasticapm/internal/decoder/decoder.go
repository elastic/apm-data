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
	"io"

	jsoniter "github.com/json-iterator/go"
)

// TODO(simitt): look into config options for performance tuning
// ConfigCompatibleWithStandardLibrary + UseNumber
var json = jsoniter.Config{
	EscapeHTML:             true,
	SortMapKeys:            true,
	ValidateJsonRawMessage: true,
	UseNumber:              true,
}.Froze()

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
	// FallbackDecodeError re-decodes line into v using jsoniter to produce a
	// consistent error message when zero-reflection decoding fails.
	FallbackDecodeError(line []byte, v any, decErr error) error
}

type jsonDecoderState struct {
	buf    []byte
	pos    int
	loaded bool
}

type JSONDecoder struct {
	*jsoniter.Decoder
	reader io.Reader
	state  *jsonDecoderState
}

// NewJSONDecoder returns a *json.Decoder where numbers are unmarshaled
// as a Number instead of a float64 into an interface{}
func NewJSONDecoder(r io.Reader) JSONDecoder {
	d := json.NewDecoder(r)
	return JSONDecoder{
		Decoder: d,
		reader:  r,
		state:   &jsonDecoderState{},
	}
}

// Decode decodes the next JSON value into v, using zero-reflection decoding
// when v implements JSONDecodable.
func (d JSONDecoder) Decode(v interface{}) error {
	if jd, ok := v.(JSONDecodable); ok {
		line, streamErr, hasData := d.NextJSONBytes()
		if !hasData {
			return streamErr
		}
		s := NewScannerWithCache(line, d.StringCache())
		if err := jd.DecodeJSON(&s); err != nil {
			return d.FallbackDecodeError(line, v, err)
		}
		return streamErr
	}
	return d.Decoder.Decode(v)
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

// FallbackDecodeError implements BytesDecoder for JSONDecoder.
func (d JSONDecoder) FallbackDecodeError(line []byte, v any, decErr error) error {
	iter := json.BorrowIterator(line)
	defer json.ReturnIterator(iter)
	iter.ReadVal(v)
	if iter.Error != nil && iter.Error != io.EOF {
		return iter.Error
	}
	return decErr
}
