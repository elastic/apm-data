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

package decoder_test

import (
	"bytes"
	"encoding/json/jsontext"
	"fmt"
	"strings"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elastic/apm-data/input/elasticapm/internal/decoder"
)

func TestStringCacheReadString(t *testing.T) {
	for _, input := range []string{
		`""`, `"a"`, `"ab"`, `"abcdefg"`, `"abcdefgh"`, `"abcdefghi"`,
		`"a b"`, `"a\"b"`, `"a\\b"`, `"a\/b"`, `"\u00e9"`, `"é"`, `"日本語"`, `"\ud83d\ude00"`, `"😀"`,
		`"\n\t\r\b\f"`, `"\u0000"`, `"\ud83d"`, "\"\xff\"", "\"a\xc3\"", "\"a\xffb\"", "\"\\u00e9\xff\"",
		`"` + strings.Repeat("a", 255) + `"`, `"` + strings.Repeat("a", 256) + `"`,
		`"` + strings.Repeat("a", 257) + `"`, `"` + strings.Repeat("é", 200) + `"`,
		` "a" `, `null`, `true`, `false`, `1`, `-1.5e3`, `{}`, `{"a":["b"]}`, `[]`, `["a"]`,
		``, `"`, `"a`, `"a\"`, `"\x"`, `"\u12"`, "\"a\nb\"", `nul`, `]`,
	} {
		t.Run(input, func(t *testing.T) {
			// read twice, for both inserting and looking up the string
			cache := new(decoder.StringCache)
			for range 2 {
				expected, expectedKind, expectedErr := (*decoder.StringCache)(nil).ReadString(newDecoder(input))
				actual, actualKind, actualErr := cache.ReadString(newDecoder(input))
				assert.Equal(t, expected, actual)
				assert.Equal(t, expectedKind, actualKind)
				assert.Equal(t, expectedErr != nil, actualErr != nil, "%v != %v", expectedErr, actualErr)
			}
		})
	}
}

func TestStringCacheInterns(t *testing.T) {
	read := func(cache *decoder.StringCache, input string) string {
		s, kind, err := cache.ReadString(newDecoder(input))
		require.NoError(t, err)
		require.Equal(t, jsontext.Kind('"'), kind)
		return s
	}
	cache := new(decoder.StringCache)
	for _, input := range []string{`"ab"`, `"request"`, `"a\"b"`, `"é"`, `"` + strings.Repeat("a", 256) + `"`} {
		s1, s2 := read(cache, input), read(cache, input)
		assert.Equal(t, s1, s2)
		assert.Same(t, unsafe.StringData(s1), unsafe.StringData(s2), input)

		// a nil cache does not intern strings
		s1, s2 = read(nil, input), read(nil, input)
		assert.Equal(t, s1, s2)
		assert.NotSame(t, unsafe.StringData(s1), unsafe.StringData(s2), input)
	}

	// strings that are too long are not interned
	long := `"` + strings.Repeat("a", 257) + `"`
	s1, s2 := read(cache, long), read(cache, long)
	assert.Equal(t, s1, s2)
	assert.NotSame(t, unsafe.StringData(s1), unsafe.StringData(s2))

	// a string is not mistaken for any other, regardless of the slot it is hashed to
	for i := range 10000 {
		expected := fmt.Sprintf("%d_some_string_%d", i, i*31)
		assert.Equal(t, expected, read(cache, `"`+expected+`"`))
		expected = fmt.Sprint(i)
		assert.Equal(t, expected, read(cache, `"`+expected+`"`))
	}
}

func BenchmarkStringCacheReadString(b *testing.B) {
	line := []byte(strings.Repeat(`"db" "postgresql" "SELECT FROM products" "/usr/lib/python3/site-packages/django/db/models/query.py" `, 10))
	for name, cache := range map[string]*decoder.StringCache{
		"NoStringCache": nil,
		"StringCache":   new(decoder.StringCache),
	} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			var dec jsontext.Decoder
			var buf bytes.Buffer
			for b.Loop() {
				buf = *bytes.NewBuffer(line)
				dec.Reset(&buf)
				for range 40 {
					if _, _, err := cache.ReadString(&dec); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}
