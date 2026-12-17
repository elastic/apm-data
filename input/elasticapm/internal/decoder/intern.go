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
	"encoding/json/jsontext"
	"math/bits"
)

const (
	// Strings of a single byte are not allocated by the runtime.
	minInternLen = 2
	// Longer strings are unlikely to be repeated,
	// and bound the memory held by a StringCache.
	maxInternLen = 256
)

// StringCache interns the strings decoded from JSON, such that a string
// that is repeated in a stream of events, like a span type, a label,
// or the file name of a stack frame, is allocated only once.
//
// encoding/json/v2 interns strings in the same way when unmarshaling,
// but jsontext does not when reading tokens.
//
// The cache is a fixed size, direct-mapped hash table: a string replaces
// any other string hashed to the same slot. It holds on to at most
// 256 strings of at most 256 bytes.
//
// A nil *StringCache is valid, and does not intern strings.
// A StringCache must not be used concurrently.
type StringCache struct {
	strings [256]string
	// scratch holds a string that had to be unescaped, while it is looked up.
	scratch []byte
}

// intern returns b as a string.
func (c *StringCache) intern(b []byte) string {
	if len(b) < minInternLen || len(b) > maxInternLen {
		return string(b)
	}
	// Hash the length, and up to 8 bytes from each of the start, the middle
	// and the end of the string, for hashing to take constant time.
	var h uint64
	if len(b) >= 8 {
		h = binary.LittleEndian.Uint64(b) ^
			bits.RotateLeft64(binary.LittleEndian.Uint64(b[len(b)/2-4:]), 21) ^
			bits.RotateLeft64(binary.LittleEndian.Uint64(b[len(b)-8:]), 42)
	} else {
		for _, x := range b {
			h = h<<8 | uint64(x)
		}
	}
	h = (h ^ uint64(len(b))) * 0x9e3779b97f4a7c15
	s := &c.strings[h>>56]
	if *s != string(b) {
		*s = string(b)
	}
	return *s
}

// ReadString reads the next JSON value from dec. If it is a string then the
// string is returned, otherwise only the kind of the value is.
//
// Of an object or an array, a nil StringCache
// reads the start only, rather than the whole value.
func (c *StringCache) ReadString(dec *jsontext.Decoder) (string, jsontext.Kind, error) {
	if c == nil {
		tok, err := dec.ReadToken()
		if err != nil {
			return "", 0, err
		}
		if tok.Kind() != '"' {
			return "", tok.Kind(), nil
		}
		return tok.String(), '"', nil
	}
	// Read the string as a value, for looking it up
	// by the bytes held in the buffer of the decoder.
	val, err := dec.ReadValue()
	if err != nil {
		return "", 0, err
	}
	if val[0] != '"' {
		return "", val.Kind(), nil
	}
	b := val[1 : len(val)-1]
	for _, x := range b {
		if x == '\\' || x >= 0x80 {
			// Unescape the string, and replace invalid UTF-8,
			// which is what the error is returned for.
			c.scratch, _ = jsontext.AppendUnquote(c.scratch[:0], val)
			b = c.scratch
			break
		}
	}
	return c.intern(b), '"', nil
}
