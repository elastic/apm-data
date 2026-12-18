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
	"encoding/json"
	"encoding/json/jsontext"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elastic/apm-data/input/elasticapm/internal/decoder"
)

func newDecoder(input string) *jsontext.Decoder {
	dec, _ := decoder.NewJSONDecoder(strings.NewReader(input)).Start()
	return dec
}

// TestRead tests reading values with and without interning strings.
func TestRead(t *testing.T) {
	for name, cache := range map[string]*decoder.StringCache{
		"NoStringCache": nil,
		"StringCache":   new(decoder.StringCache),
	} {
		t.Run(name, func(t *testing.T) {
			t.Run("Any", func(t *testing.T) { testReadAny(t, cache) })
			t.Run("Map", func(t *testing.T) { testReadMap(t, cache) })
			t.Run("Float64Map", func(t *testing.T) { testReadFloat64Map(t, cache) })
			t.Run("Slices", func(t *testing.T) { testReadSlices(t, cache) })
			t.Run("Scalars", func(t *testing.T) { testReadScalars(t, cache) })
		})
	}
}

func testReadAny(t *testing.T, cache *decoder.StringCache) {
	val, err := decoder.ReadAny(newDecoder(
		`{"s":"a\"b","n":1.50,"i":-12,"t":true,"f":false,"null":null,"a":[1,"x",[],{}],"o":{"k":{}}}`,
	), cache)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"s":    `a"b`,
		"n":    json.Number("1.50"),
		"i":    json.Number("-12"),
		"t":    true,
		"f":    false,
		"null": nil,
		"a":    []any{json.Number("1"), "x", []any{}, map[string]any{}},
		"o":    map[string]any{"k": map[string]any{}},
	}, val)

	for _, input := range []string{``, `{`, `{"a"}`, `{"a":}`, `[1,]`, `tru`, `"abc`, `[01]`} {
		_, err := decoder.ReadAny(newDecoder(input), cache)
		assert.Error(t, err, input)
	}
}

func testReadMap(t *testing.T, cache *decoder.StringCache) {
	m := map[string]any{"old": "value"}
	require.NoError(t, decoder.ReadMap(newDecoder(`{"a":1,"a":2}`), cache, &m))
	assert.Equal(t, map[string]any{"old": "value", "a": json.Number("2")}, m)

	require.NoError(t, decoder.ReadMap(newDecoder(`null`), cache, &m))
	assert.Nil(t, m)

	err := decoder.ReadMap(newDecoder(`[1]`), cache, &m)
	assert.EqualError(t, err, `expected JSON object, but found array within ""`)
}

func testReadFloat64Map(t *testing.T, cache *decoder.StringCache) {
	var m map[string]float64
	require.NoError(t, decoder.ReadFloat64Map(newDecoder(`{"a":1.5,"b":null,"c":2}`), cache, &m))
	assert.Equal(t, map[string]float64{"a": 1.5, "b": 0, "c": 2}, m)

	require.NoError(t, decoder.ReadFloat64Map(newDecoder(`null`), cache, &m))
	assert.Nil(t, m)

	assert.EqualError(t,
		decoder.ReadFloat64Map(newDecoder(`{"a":"1.5"}`), cache, &m),
		`expected JSON number, but found string within "/a"`,
	)
}

func testReadSlices(t *testing.T, cache *decoder.StringCache) {
	strs := []string{"old"}
	require.NoError(t, decoder.ReadStringSlice(newDecoder(`["a",null,"b"]`), cache, &strs))
	assert.Equal(t, []string{"a", "", "b"}, strs)
	require.NoError(t, decoder.ReadStringSlice(newDecoder(`[]`), cache, &strs))
	assert.Equal(t, []string{}, strs)
	require.NoError(t, decoder.ReadStringSlice(newDecoder(`null`), cache, &strs))
	assert.Nil(t, strs)
	require.NoError(t, decoder.ReadStringSlice(newDecoder(`[]`), cache, &strs))
	assert.Equal(t, []string{}, strs)
	assert.EqualError(t,
		decoder.ReadStringSlice(newDecoder(`["a",1]`), cache, &strs),
		`expected JSON string, but found number within "/1"`,
	)

	var floats []float64
	require.NoError(t, decoder.ReadFloat64Slice(newDecoder(`[1,null,2.5,-1e2]`), &floats))
	assert.Equal(t, []float64{1, 0, 2.5, -100}, floats)
	assert.Error(t, decoder.ReadFloat64Slice(newDecoder(`{}`), &floats))

	var uints []uint64
	require.NoError(t, decoder.ReadUint64Slice(newDecoder(`[1,null,18446744073709551615]`), &uints))
	assert.Equal(t, []uint64{1, 0, 18446744073709551615}, uints)
	for _, input := range []string{`[-1]`, `[1.5]`, `[18446744073709551616]`, `["1"]`} {
		assert.Error(t, decoder.ReadUint64Slice(newDecoder(input), &uints), input)
	}
}

func testReadScalars(t *testing.T, cache *decoder.StringCache) {
	i, err := decoder.ReadInt64(newDecoder(`-9223372036854775808`))
	require.NoError(t, err)
	assert.Equal(t, int64(-9223372036854775808), i)
	for input, expected := range map[string]string{
		`1.0`:                 `cannot decode JSON number as an integer within ""`,
		`1e3`:                 `cannot decode JSON number as an integer within ""`,
		`9223372036854775808`: `cannot decode JSON number as an integer within ""`,
		`"1"`:                 `expected JSON number, but found string within ""`,
		`null`:                `expected JSON number, but found null within ""`,
	} {
		_, err := decoder.ReadInt64(newDecoder(input))
		assert.EqualError(t, err, expected, input)
	}

	f, err := decoder.ReadFloat64(newDecoder(`1.5e2`))
	require.NoError(t, err)
	assert.Equal(t, 150.0, f)
	_, err = decoder.ReadFloat64(newDecoder(`true`))
	assert.EqualError(t, err, `expected JSON number, but found true within ""`)

	b, err := decoder.ReadBool(newDecoder(`true`))
	require.NoError(t, err)
	assert.True(t, b)
	_, err = decoder.ReadBool(newDecoder(`"true"`))
	assert.EqualError(t, err, `expected JSON boolean, but found string within ""`)

	s, err := decoder.ReadString(newDecoder(`"a\u00e9\n"`), cache)
	require.NoError(t, err)
	assert.Equal(t, "a\u00e9\n", s)
	_, err = decoder.ReadString(newDecoder(`{"a":1}`), cache)
	assert.EqualError(t, err, `expected JSON string, but found object within ""`)
}

func TestReadStart(t *testing.T) {
	ok, err := decoder.ReadObjectStart(newDecoder(`{}`))
	assert.True(t, ok)
	assert.NoError(t, err)

	ok, err = decoder.ReadObjectStart(newDecoder(`null`))
	assert.False(t, ok)
	assert.NoError(t, err)

	ok, err = decoder.ReadObjectStart(newDecoder(`[]`))
	assert.False(t, ok)
	assert.EqualError(t, err, `expected JSON object, but found array within ""`)

	ok, err = decoder.ReadArrayStart(newDecoder(`"a"`))
	assert.False(t, ok)
	assert.EqualError(t, err, `expected JSON array, but found string within ""`)

	null, err := decoder.ReadNull(newDecoder(`null`))
	assert.True(t, null)
	assert.NoError(t, err)
	null, err = decoder.ReadNull(newDecoder(`1`))
	assert.False(t, null)
	assert.NoError(t, err)
}

type decodable struct {
	val string
}

func (d *decodable) DecodeJSON(dec *jsontext.Decoder, strs *decoder.StringCache) (err error) {
	d.val, err = decoder.ReadString(dec, strs)
	return err
}

func TestDecodeJSONDecodable(t *testing.T) {
	var d decodable
	require.NoError(t, decoder.NewJSONDecoder(strings.NewReader(`"a" "b"`)).Decode(&d))
	assert.Equal(t, "a", d.val)

	dec := decoder.NewNDJSONStreamDecoder(strings.NewReader("\"a\"junk\n1\n\"c\""), 100)
	require.NoError(t, dec.Decode(&d))
	assert.Equal(t, "a", d.val)

	err := dec.Decode(&d)
	assert.Equal(t, decoder.JSONDecodeError(`data read error: expected JSON string, but found number within ""`), err)

	jd, cache := dec.Start()
	assert.NotNil(t, cache)
	if assert.NotNil(t, jd) {
		err = d.DecodeJSON(jd, cache)
	}
	assert.Equal(t, io.EOF, dec.Finish(err))
	assert.Equal(t, "c", d.val)
	assert.True(t, dec.IsEOF())

	jd, _ = dec.Start()
	assert.Nil(t, jd)
	assert.Equal(t, io.EOF, dec.Finish(nil))
}
