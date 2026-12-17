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
	stdjson "encoding/json"
	"math"
	"math/bits"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elastic/apm-data/input/elasticapm/internal/modeldecoder/nullable"
)

func TestScannerStrings(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
		fail  bool
	}{
		{name: "empty", input: `""`, want: ""},
		{name: "ascii", input: `"hello world"`, want: "hello world"},
		{name: "escapes", input: `"a\"b\\c\/d\be\ff\ng\rh\ti"`, want: "a\"b\\c/d\be\ff\ng\rh\ti"},
		{name: "unicode-bmp", input: `"\u0041\u2318"`, want: "A⌘"},
		{name: "surrogate-pair", input: `"\uD83D\uDE00"`, want: "😀"},
		{name: "lone-high-surrogate", input: `"\uD83Dabc"`, want: "\uFFFDabc"},
		{name: "lone-low-surrogate", input: `"\uDE00"`, want: "\uFFFD"},
		{name: "control-char", input: "\"a\nb\"", fail: true},
		{name: "invalid-escape", input: `"\q"`, fail: true},
		{name: "short-unicode", input: `"\u123"`, fail: true},
		{name: "bad-hex", input: `"\u123g"`, fail: true},
		{name: "unterminated", input: `"abc`, fail: true},
		{name: "not-string", input: `123`, fail: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf := []byte(tc.input)
			s := NewScanner(buf)
			got, err := s.ReadString()
			if tc.fail {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			// Overwrite input buffer to verify returned string is an independent copy.
			for i := range buf {
				buf[i] = 'X'
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestScannerNumbers(t *testing.T) {
	t.Run("int64", func(t *testing.T) {
		for _, tc := range []struct {
			input string
			want  int64
			fail  bool
		}{
			{input: "0", want: 0},
			{input: "-0", want: 0},
			{input: "42", want: 42},
			{input: "-42", want: -42},
			{input: "9223372036854775807", want: math.MaxInt64},
			{input: "-9223372036854775808", want: math.MinInt64},
			{input: "9223372036854775808", fail: true},
			{input: "-9223372036854775809", fail: true},
			{input: "01", fail: true},
			{input: "1.5", fail: true},
			{input: "1e3", fail: true},
			{input: `"42"`, fail: true},
		} {
			s := NewScanner([]byte(tc.input))
			got, err := s.ReadInt64()
			if tc.fail {
				assert.Error(t, err, tc.input)
			} else {
				require.NoError(t, err, tc.input)
				assert.Equal(t, tc.want, got, tc.input)
			}
		}
	})

	t.Run("uint64", func(t *testing.T) {
		for _, tc := range []struct {
			input string
			want  uint64
			fail  bool
		}{
			{input: "0", want: 0},
			{input: "18446744073709551615", want: math.MaxUint64},
			{input: "18446744073709551616", fail: true},
			{input: "-1", fail: true},
			{input: "1.0", fail: true},
		} {
			s := NewScanner([]byte(tc.input))
			got, err := s.ReadUint64()
			if tc.fail {
				assert.Error(t, err, tc.input)
			} else {
				require.NoError(t, err, tc.input)
				assert.Equal(t, tc.want, got, tc.input)
			}
		}
	})

	t.Run("float64", func(t *testing.T) {
		for _, tc := range []struct {
			input string
			want  float64
			fail  bool
		}{
			{input: "0", want: 0},
			{input: "-12.345", want: -12.345},
			{input: "6.520832e+06", want: 6.520832e+06},
			{input: "1e-5", want: 1e-5},
			{input: "01", fail: true},
			{input: ".5", fail: true},
			{input: "1.", fail: true},
			{input: "1e", fail: true},
			{input: "NaN", fail: true},
		} {
			s := NewScanner([]byte(tc.input))
			got, err := s.ReadFloat64()
			if tc.fail {
				assert.Error(t, err, tc.input)
			} else {
				require.NoError(t, err, tc.input)
				assert.Equal(t, tc.want, got, tc.input)
			}
		}
	})
}

func TestScannerNullableTimestamp(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  string
		isSet bool
		fail  bool
	}{
		{input: `1599996822281000`, isSet: true, want: "2020-09-13 11:33:42.281 +0000 UTC"},
		{input: `"2022-10-17T14:15:30.111+0800"`, isSet: true, want: "2022-10-17 06:15:30.111 +0000 UTC"},
		{input: `"2022-10-17T14:15:30.111+08:00"`, isSet: true, want: "2022-10-17 06:15:30.111 +0000 UTC"},
		{input: `"2022-10-17T14:15:30.111+08"`, isSet: true, want: "2022-10-17 06:15:30.111 +0000 UTC"},
		{input: `"2022-10-17T14:15:30Z"`, isSet: true, want: "2022-10-17 14:15:30 +0000 UTC"},
		{input: `null`, isSet: false, want: time.Time{}.String()},
		{input: `""`, fail: true},
		{input: `123.56`, fail: true},
		{input: `true`, fail: true},
	} {
		var dst nullable.TimeMicrosUnix
		s := NewScanner([]byte(tc.input))
		err := s.ReadNullableTimeMicrosUnix(&dst)
		if tc.fail {
			assert.Error(t, err, tc.input)
		} else {
			require.NoError(t, err, tc.input)
			assert.Equal(t, tc.isSet, dst.IsSet(), tc.input)
			assert.Equal(t, tc.want, dst.Val.String(), tc.input)
		}
	}
}

func TestScannerNullableHTTPHeader(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		want  http.Header
		isSet bool
		fail  bool
	}{
		{
			name:  "valid",
			input: `{"content-type":"application/x-ndjson","Authorization":"Bearer 123-token","authorization":"ApiKey 123-api-key","Accept":["text/html", "application/xhtml+xml"]}`,
			isSet: true,
			want: http.Header{
				"Content-Type":  []string{"application/x-ndjson"},
				"Authorization": []string{"Bearer 123-token", "ApiKey 123-api-key"},
				"Accept":        []string{"text/html", "application/xhtml+xml"},
			},
		},
		{name: "empty", input: `{}`, isSet: true, want: http.Header{}},
		{name: "null", input: `null`, isSet: false},
		{name: "null-value", input: `{"k": null}`, fail: true},
		{name: "null-array", input: `{"k": [null]}`, fail: true},
		{name: "invalid-type", input: `""`, fail: true},
		{name: "invalid-array", input: `{"k": ["a", 23]}`, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf := []byte(tc.input)
			var dst nullable.HTTPHeader
			s := NewScanner(buf)
			err := s.ReadNullableHTTPHeader(&dst)
			if tc.fail {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			for i := range buf {
				buf[i] = 'X'
			}
			assert.Equal(t, tc.isSet, dst.IsSet())
			assert.Equal(t, tc.want, dst.Val)
		})
	}
}

func TestScannerReadAnyAndSkip(t *testing.T) {
	raw := `{"s":"val","n":123,"f":4.5,"b":true,"z":null,"a":[1,"two",false,null,{}],"o":{"k":"v"}}`
	buf := []byte(raw)
	s := NewScanner(buf)
	v, err := s.ReadAny()
	require.NoError(t, err)
	for i := range buf {
		buf[i] = 'X'
	}
	assert.Equal(t, map[string]any{
		"s": "val",
		"n": stdjson.Number("123"),
		"f": stdjson.Number("4.5"),
		"b": true,
		"z": nil,
		"a": []any{stdjson.Number("1"), "two", false, nil, map[string]any{}},
		"o": map[string]any{"k": "v"},
	}, v)

	s2 := NewScanner([]byte(raw))
	rawOut, err := s2.ReadRawValue()
	require.NoError(t, err)
	assert.Equal(t, raw, string(rawOut))

	// Depth limit guard
	deep := strings.Repeat("[", maxNestingDepth+2) + strings.Repeat("]", maxNestingDepth+2)
	s3 := NewScanner([]byte(deep))
	assert.ErrorIs(t, s3.SkipValue(), errMaxDepthExceeded)
	s4 := NewScanner([]byte(deep))
	_, err = s4.ReadAny()
	assert.ErrorIs(t, err, errMaxDepthExceeded)
}

func TestFoldASCII(t *testing.T) {
	var buf [64]byte
	assert.False(t, FoldASCII([]byte("trace_id"), &buf))
	assert.True(t, FoldASCII([]byte("Trace_ID"), &buf))
	assert.Equal(t, "trace_id", string(buf[:len("Trace_ID")]))
	assert.False(t, FoldASCII([]byte(strings.Repeat("A", 65)), &buf))
}

func TestStringCacheAndSWARStrings(t *testing.T) {
	var cache StringCache

	// Repeated strings across lengths (0, 1, 2, 4, 8, 256, 257) round-trip cleanly
	// and cached lengths reuse the same backing string data on cache hit.
	samples := []string{
		"",
		"a",
		"ab",
		"abcd",
		"net.js",
		"github.com/elastic/apm-data/input/elasticapm",
		strings.Repeat("x", 256),
		strings.Repeat("y", 257),
	}
	for _, want := range samples {
		raw := []byte(`"` + want + `"`)
		s1 := NewScannerWithCache(raw, &cache)
		got1, err := s1.ReadString()
		require.NoError(t, err)
		assert.Equal(t, want, got1)

		s2 := NewScannerWithCache(raw, &cache)
		got2, err := s2.ReadString()
		require.NoError(t, err)
		assert.Equal(t, want, got2)

		// Mutate source buffer to verify returned strings do not alias input.
		for i := range raw {
			raw[i] = 'Z'
		}
		assert.Equal(t, want, got1)
		assert.Equal(t, want, got2)
	}

	// Reset clears all populated entries and dirty bits.
	cache.Reset()
	for i := range cache.entries {
		assert.Empty(t, cache.entries[i])
	}
	for _, w := range cache.dirty {
		assert.Zero(t, w)
	}

	// Exercise SWAR 8-byte string scan with special bytes at every offset 0..15:
	// closing quote, escape sequence, control char error, and multi-byte UTF-8.
	for prefixLen := 0; prefixLen <= 16; prefixLen++ {
		prefix := strings.Repeat("a", prefixLen)

		// Verbatim string ending at prefixLen
		s := NewScannerWithCache([]byte(`"`+prefix+`"`), &cache)
		got, err := s.ReadString()
		require.NoError(t, err)
		assert.Equal(t, prefix, got)

		// Escaped quote at prefixLen
		s = NewScannerWithCache([]byte(`"`+prefix+`\"tail"`), &cache)
		got, err = s.ReadString()
		require.NoError(t, err)
		assert.Equal(t, prefix+`"tail`, got)

		// Multi-byte UTF-8 (>= 0x80) at prefixLen followed by ASCII tail
		s = NewScannerWithCache([]byte(`"`+prefix+"é日本語"+`tail"`), &cache)
		got, err = s.ReadString()
		require.NoError(t, err)
		assert.Equal(t, prefix+"é日本語tail", got)

		// Control character (< 0x20) at prefixLen must error
		bad := append([]byte(`"`+prefix), 0x07, 'b', '"')
		s = NewScannerWithCache(bad, &cache)
		_, err = s.ReadString()
		assert.Error(t, err)

		// Exercise readStringBytesNoSpace SWAR path via ReadKey.
		sk := NewScanner([]byte(`"` + prefix + `":1`))
		key, err := sk.ReadKey()
		require.NoError(t, err)
		assert.Equal(t, prefix, string(key))

		sk = NewScanner([]byte(`"` + prefix + `\"k":1`))
		key, err = sk.ReadKey()
		require.NoError(t, err)
		assert.Equal(t, prefix+`"k`, string(key))

		sk = NewScanner([]byte(`"` + prefix + "é日本語" + `k":1`))
		key, err = sk.ReadKey()
		require.NoError(t, err)
		assert.Equal(t, prefix+"é日本語k", string(key))

		badKey := append([]byte(`"`+prefix), 0x07, 'k', '"', ':', '1')
		sk = NewScanner(badKey)
		_, err = sk.ReadKey()
		assert.Error(t, err)
	}

	// Uncached readers must decode accurately without mutating StringCache.
	cache.Reset()
	rawStr := []byte(`"deadbeef01234567"`)
	var ns nullable.String
	su := NewScannerWithCache(rawStr, &cache)
	require.NoError(t, su.ReadNullableStringUncached(&ns))
	assert.True(t, ns.IsSet())
	assert.Equal(t, "deadbeef01234567", ns.Val)
	for i := range rawStr {
		rawStr[i] = 'X'
	}
	assert.Equal(t, "deadbeef01234567", ns.Val)

	var nsNull nullable.String
	su = NewScannerWithCache([]byte(`null`), &cache)
	require.NoError(t, su.ReadNullableStringUncached(&nsNull))
	assert.False(t, nsNull.IsSet())

	var slice []string
	su = NewScannerWithCache([]byte(`["id-1","id-2",null,""]`), &cache)
	require.NoError(t, su.ReadStringSliceUncached(&slice))
	assert.Equal(t, []string{"id-1", "id-2", "", ""}, slice)

	for _, w := range cache.dirty {
		assert.Zero(t, w, "uncached reads must not populate StringCache")
	}

	// Distinct 8-byte strings (and >8-byte strings with identical 8-byte
	// prefix/suffix) must distribute across cache slots rather than cancelling
	// to slot 0 via XOR self-cancellation.
	cache.Reset()
	eightByte := []string{
		"HTTP 2xx",
		"HTTP/1.1",
		"template",
		"dispatch",
		"postgres",
		"internal",
		"response",
		"__init__",
		"12345678mid12345678",
		"abcdefghmidabcdefgh",
	}
	for _, s := range eightByte {
		got := cache.makeString([]byte(s))
		assert.Equal(t, s, got)
	}
	populated := 0
	for _, w := range cache.dirty {
		populated += bits.OnesCount64(w)
	}
	assert.GreaterOrEqual(t, populated, len(eightByte)-2, "8-byte and symmetric strings should distribute across StringCache slots")
}
