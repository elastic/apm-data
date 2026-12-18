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

package nullable

import (
	"encoding/json/jsontext"
	"fmt"
	"net/http"
	"time"

	"github.com/elastic/apm-data/input/elasticapm/internal/decoder"
)

// supportedTSFormats lists variations of RFC3339 for supporting
// different formats for the timezone offset.
var supportedTSFormats = []string{
	"2006-01-02T15:04:05Z07:00", // RFC3339
	"2006-01-02T15:04:05Z0700",
	"2006-01-02T15:04:05Z07",
}

// UnmarshalJSONFrom decodes the next JSON value from dec.
// A null value leaves v unset.
//
// The method implements encoding/json/v2.UnmarshalerFrom.
func (v *String) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	return v.DecodeJSON(dec, nil)
}

// DecodeJSON decodes the next JSON value from dec, interning
// the string in strs. A null value leaves v unset.
func (v *String) DecodeJSON(dec *jsontext.Decoder, strs *decoder.StringCache) error {
	s, kind, err := strs.ReadString(dec)
	if err != nil {
		return err
	}
	switch kind {
	case 'n':
		return nil
	case '"':
		v.Set(s)
		return nil
	}
	return decoder.UnexpectedKind(dec, kind, "string")
}

// UnmarshalJSONFrom decodes the next JSON value from dec.
// A null value leaves v unset.
func (v *Int) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	tok, err := dec.ReadToken()
	if err != nil || tok.Kind() == 'n' {
		return err
	}
	val, err := decoder.TokenInt64(dec, tok)
	if err != nil {
		return err
	}
	v.Set(int(val))
	return nil
}

// UnmarshalJSONFrom decodes the next JSON value from dec.
// A null value leaves v unset.
func (v *Int64) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	tok, err := dec.ReadToken()
	if err != nil || tok.Kind() == 'n' {
		return err
	}
	val, err := decoder.TokenInt64(dec, tok)
	if err != nil {
		return err
	}
	v.Set(val)
	return nil
}

// UnmarshalJSONFrom decodes the next JSON value from dec.
// A null value leaves v unset.
func (v *Float64) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	tok, err := dec.ReadToken()
	if err != nil || tok.Kind() == 'n' {
		return err
	}
	val, err := decoder.TokenFloat64(dec, tok)
	if err != nil {
		return err
	}
	v.Set(val)
	return nil
}

// UnmarshalJSONFrom decodes the next JSON value from dec.
// A null value leaves v unset.
func (v *Bool) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	tok, err := dec.ReadToken()
	if err != nil {
		return err
	}
	switch tok.Kind() {
	case 'n':
		return nil
	case 't', 'f':
		v.Set(tok.Bool())
		return nil
	}
	return decoder.UnexpectedKind(dec, tok.Kind(), "boolean")
}

// UnmarshalJSONFrom decodes the next JSON value from dec.
// A null value leaves v unset.
func (v *Interface) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	return v.DecodeJSON(dec, nil)
}

// DecodeJSON decodes the next JSON value from dec, interning
// strings in strs. A null value leaves v unset.
func (v *Interface) DecodeJSON(dec *jsontext.Decoder, strs *decoder.StringCache) error {
	val, err := decoder.ReadAny(dec, strs)
	if err != nil || val == nil {
		return err
	}
	v.Set(val)
	return nil
}

// UnmarshalJSONFrom decodes the next JSON value from dec, which is either
// a number of microseconds since the Unix epoch, or an RFC3339 string.
// A null value leaves v unset.
func (v *TimeMicrosUnix) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	tok, err := dec.ReadToken()
	if err != nil {
		return err
	}
	switch tok.Kind() {
	case 'n':
		return nil
	case '0':
		us, err := decoder.TokenInt64(dec, tok)
		if err != nil {
			return err
		}
		s := us / 1000000
		ns := (us - (s * 1000000)) * 1000
		v.Set(time.Unix(s, ns).UTC())
		return nil
	case '"':
		tstr := tok.String()
		for _, f := range supportedTSFormats {
			if t, err := time.Parse(f, tstr); err == nil {
				v.Set(t.UTC())
				return nil
			}
		}
		return decoder.Errorf(dec, "failed to parse the provided time string")
	}
	return decoder.Errorf(dec, "invalid input type for timestamp")
}

// UnmarshalJSONFrom decodes the next JSON value from dec, which is
// an object where each value is either a string or an array of strings.
// A null value leaves v unset.
func (v *HTTPHeader) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	return v.DecodeJSON(dec, nil)
}

// DecodeJSON decodes the next JSON value from dec like UnmarshalJSONFrom,
// interning the names and values of headers in strs.
func (v *HTTPHeader) DecodeJSON(dec *jsontext.Decoder, strs *decoder.StringCache) error {
	tok, err := dec.ReadToken()
	if err != nil {
		return err
	}
	switch tok.Kind() {
	case 'n':
		return nil
	case '{':
	default:
		return decoder.Errorf(dec, "invalid input type for HTTPHeader")
	}
	h := make(http.Header)
	for {
		key, ok, err := decoder.ReadName(dec, strs)
		if err != nil {
			return err
		}
		if !ok {
			break
		}
		switch dec.PeekKind() {
		case '"':
			val, err := decoder.ReadString(dec, strs)
			if err != nil {
				return err
			}
			h.Add(key, val)
		case '[':
			if _, err := dec.ReadToken(); err != nil {
				return err
			}
			for dec.PeekKind() == '"' {
				val, err := decoder.ReadString(dec, strs)
				if err != nil {
					return err
				}
				h.Add(key, val)
			}
			tok, err := dec.ReadToken()
			if err != nil {
				return err
			}
			if tok.Kind() != ']' {
				return invalidHeaderValue(dec, tok, "invalid input for HTTPHeader slice value type")
			}
		default:
			tok, err := dec.ReadToken()
			if err != nil {
				return err
			}
			return invalidHeaderValue(dec, tok, "invalid input for HTTPHeader value type")
		}
	}
	v.Set(h)
	return nil
}

// invalidHeaderValue returns an error describing the type of the value
// starting with tok, as the equivalent Go type when decoding into an interface{}.
func invalidHeaderValue(dec *jsontext.Decoder, tok jsontext.Token, msg string) error {
	val, err := decoder.TokenAny(dec, nil, tok)
	if err != nil {
		return err
	}
	return decoder.Errorf(dec, "%s: %s", msg, fmt.Sprintf("%T", val))
}

// String stores a string value and the
// information if the value has been set
type String struct {
	Val   string
	isSet bool
}

// Set sets the value
func (v *String) Set(val string) {
	v.Val = val
	v.isSet = true
}

// IsSet is true when decode was called
func (v *String) IsSet() bool {
	return v.isSet
}

// Int stores an int value and the
// information if the value has been set
type Int struct {
	Val   int
	isSet bool
}

// Set sets the value
func (v *Int) Set(val int) {
	v.Val = val
	v.isSet = true
}

// IsSet is true when decode was called
func (v *Int) IsSet() bool {
	return v.isSet
}

// Int64 stores an int64 value and the
// information if the value has been set
type Int64 struct {
	Val   int64
	isSet bool
}

// Set sets the value
func (v *Int64) Set(val int64) {
	v.Val = val
	v.isSet = true
}

// IsSet is true when decode was called
func (v *Int64) IsSet() bool {
	return v.isSet
}

// Float64 stores a float64 value and the
// information if the value has been set
type Float64 struct {
	Val   float64
	isSet bool
}

// Set sets the value
func (v *Float64) Set(val float64) {
	v.Val = val
	v.isSet = true
}

// IsSet is true when decode was called
func (v *Float64) IsSet() bool {
	return v.isSet
}

// Bool stores a bool value and the
// information if the value has been set
type Bool struct {
	Val   bool
	isSet bool
}

// Set sets the value
func (v *Bool) Set(val bool) {
	v.Val = val
	v.isSet = true
}

// IsSet is true when decode was called
func (v *Bool) IsSet() bool {
	return v.isSet
}

// Interface stores an interface{} value and the
// information if the value has been set
//
// TODO(simitt): follow up on https://github.com/elastic/apm-server/pull/4154#discussion_r484166721
type Interface struct {
	Val   interface{} `json:"val,omitempty"`
	isSet bool
}

// Set sets the value
func (v *Interface) Set(val interface{}) {
	v.Val = val
	v.isSet = true
}

// IsSet is true when decode was called
func (v *Interface) IsSet() bool {
	return v.isSet
}

type TimeMicrosUnix struct {
	Val   time.Time
	isSet bool
}

// Set sets the value
func (v *TimeMicrosUnix) Set(val time.Time) {
	v.Val = val
	v.isSet = true
}

// IsSet is true when decode was called
func (v *TimeMicrosUnix) IsSet() bool {
	return v.isSet
}

type HTTPHeader struct {
	Val   http.Header
	isSet bool
}

// Set sets the value
func (v *HTTPHeader) Set(val http.Header) {
	v.Val = val
	v.isSet = true
}

// IsSet is true when decode was called
func (v *HTTPHeader) IsSet() bool {
	return v.isSet
}
