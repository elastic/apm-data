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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elastic/apm-data/input/elasticapm/internal/modeldecoder/nullable"
)

func TestScannerWrapError(t *testing.T) {
	readObject := func(s *Scanner) error {
		more, err := s.ReadObjectStart()
		for more && err == nil {
			if _, err = s.ReadKey(); err != nil {
				break
			}
			if err = s.SkipValue(); err != nil {
				break
			}
			more, err = s.ReadObjectMore()
		}
		return err
	}
	readString := func(s *Scanner) error {
		var v nullable.String
		return s.ReadNullableString(&v)
	}
	readInt := func(s *Scanner) error {
		var v nullable.Int
		return s.ReadNullableInt(&v)
	}
	readFloat := func(s *Scanner) error {
		var v nullable.Float64
		return s.ReadNullableFloat64(&v)
	}
	readBool := func(s *Scanner) error {
		var v nullable.Bool
		return s.ReadNullableBool(&v)
	}
	readInterface := func(s *Scanner) error {
		var v nullable.Interface
		return s.ReadNullableInterface(&v)
	}
	readStrings := func(s *Scanner) error {
		var v []string
		return s.ReadStringSlice(&v)
	}
	readMap := func(s *Scanner) error {
		var v map[string]any
		return s.ReadMapStringAny(&v)
	}

	for _, tc := range []struct {
		name  string
		input string
		read  func(*Scanner) error
		ctx   ErrorContext
		want  string
	}{
		{
			name: "string/number", input: `{"a":1}`[5:], read: readString,
			want: `ReadString: expects " or n, but found 1, error found in #1 byte of ...|1}|..., bigger context ...|1}|...`,
		},
		{
			name: "string/end-of-input", input: ``, read: readString,
			want: "ReadString: expects \" or n, but found \x00, error found in #0 byte of ...||..., bigger context ...||...",
		},
		{
			name: "string/unterminated", input: `"abc`, read: readString,
			want: `readStringSlowPath: unexpected end of input, error found in #4 byte of ...|"abc|..., bigger context ...|"abc|...`,
		},
		{
			name: "string/control-character", input: "\"a\nb\"", read: readString,
			want: "ReadString: invalid control character found: 10, error found in #3 byte of ...|\"a\nb\"|..., bigger context ...|\"a\nb\"|...",
		},
		{
			name: "string/escape", input: `"a\qb"`, read: readString,
			want: `readEscapedChar: invalid escape char after \, error found in #4 byte of ...|"a\qb"|..., bigger context ...|"a\qb"|...`,
		},
		{
			name: "string/unicode-escape", input: `"\u12g4"`, read: readString,
			want: `readU4: expects 0~9 or a~f, but found g, error found in #6 byte of ...|"\u12g4"|..., bigger context ...|"\u12g4"|...`,
		},
		{
			name: "string/null", input: `nil`, read: readString,
			want: `skipThreeBytes: expect ull, error found in #2 byte of ...|nil|..., bigger context ...|nil|...`,
		},
		{
			name: "int/string", input: `"1"`, read: readInt,
			want: `readUint64: unexpected character: ", error found in #1 byte of ...|"1"|..., bigger context ...|"1"|...`,
		},
		{
			name: "int/float", input: `1.5`, read: readInt,
			want: `assertInteger: can not decode float as int, error found in #2 byte of ...|1.5|..., bigger context ...|1.5|...`,
		},
		{
			name: "int/exponent", input: `1e5`, read: readInt,
			want: `assertInteger: can not decode float as int, error found in #2 byte of ...|1e5|..., bigger context ...|1e5|...`,
		},
		{
			name: "int/overflow", input: `99999999999999999999`, read: readInt,
			want: `readUint64: overflow, error found in #10 byte of ...|9999999999|..., bigger context ...|99999999999999999999|...`,
		},
		{
			name: "int/leading-zero", input: `01`, read: readInt,
			want: `readFloat64: leading zero is invalid, error found in #2 byte of ...|01|..., bigger context ...|01|...`,
		},
		{
			name: "float/string", input: `"1"`, read: readFloat,
			want: `readNumberAsString: invalid number, error found in #1 byte of ...|"1"|..., bigger context ...|"1"|...`,
		},
		{
			name: "float/empty", input: `,`, read: readFloat,
			want: `readFloat64: empty number, error found in #1 byte of ...|,|..., bigger context ...|,|...`,
		},
		{
			name: "float/leading-dot", input: `.5`, read: readFloat,
			want: `readFloat64: leading dot is invalid, error found in #1 byte of ...|.5|..., bigger context ...|.5|...`,
		},
		{
			name: "float/trailing-dot", input: `1.`, read: readFloat,
			want: `readFloat64SlowPath: dot can not be last character, error found in #2 byte of ...|1.|..., bigger context ...|1.|...`,
		},
		{
			name: "float/missing-fraction", input: `1.e5`, read: readFloat,
			want: `readFloat64SlowPath: missing digit after dot, error found in #3 byte of ...|1.e5|..., bigger context ...|1.e5|...`,
		},
		{
			name: "bool/string", input: `"true"`, read: readBool,
			want: `ReadBool: expect t or f, but found ", error found in #1 byte of ...|"true"|..., bigger context ...|"true"|...`,
		},
		{
			name: "bool/true", input: `tru`, read: readBool,
			want: `skipThreeBytes: expect rue, error found in #3 byte of ...|tru|..., bigger context ...|tru|...`,
		},
		{
			name: "bool/false", input: `fals`, read: readBool,
			want: `skipFourBytes: expect alse, error found in #4 byte of ...|fals|..., bigger context ...|fals|...`,
		},
		{
			name: "interface/invalid", input: `@`, read: readInterface, ctx: InAny,
			want: `Read: unexpected value type: 0, error found in #1 byte of ...|@|..., bigger context ...|@|...`,
		},
		{
			name: "interface/null", input: `nul`, read: readInterface, ctx: InAny,
			want: `skipFourBytes: expect null, error found in #3 byte of ...|nul|..., bigger context ...|nul|...`,
		},
		{
			name: "interface/object-key", input: `{1}`, read: readInterface, ctx: InAny,
			want: `ReadMapCB: expect " after {, but found 1, error found in #2 byte of ...|{1}|..., bigger context ...|{1}|...`,
		},
		{
			name: "interface/object-colon", input: `{"a" 1}`, read: readInterface, ctx: InAny,
			want: `ReadMapCB: expect : after object field, but found 1, error found in #6 byte of ...|{"a" 1}|..., bigger context ...|{"a" 1}|...`,
		},
		{
			name: "interface/object-end", input: `{"a":1]`, read: readInterface, ctx: InAny,
			want: `ReadMapCB: object not ended with }, error found in #7 byte of ...|{"a":1]|..., bigger context ...|{"a":1]|...`,
		},
		{
			name: "interface/array-end", input: `[1 2]`, read: readInterface, ctx: InAny,
			want: `ReadArrayCB: expect ] in the end, but found 2, error found in #4 byte of ...|[1 2]|..., bigger context ...|[1 2]|...`,
		},
		{
			name: "skipped/invalid", input: `@`, read: (*Scanner).SkipValue, ctx: InSkipped,
			want: `Skip: do not know how to skip: 64, error found in #1 byte of ...|@|..., bigger context ...|@|...`,
		},
		{
			name: "skipped/object-end", input: `{"a":1]`, read: (*Scanner).SkipValue, ctx: InSkipped,
			want: `ReadObjectCB: object not ended with }, error found in #7 byte of ...|{"a":1]|..., bigger context ...|{"a":1]|...`,
		},
		{
			name: "slice/object", input: `{}`, read: readStrings, ctx: InSlice,
			want: `decode slice: expect [ or n, but found {, error found in #1 byte of ...|{}|..., bigger context ...|{}|...`,
		},
		{
			name: "slice/element", input: `["a",1]`, read: readStrings, ctx: InSlice,
			want: `ReadString: expects " or n, but found 1, error found in #6 byte of ...|["a",1]|..., bigger context ...|["a",1]|...`,
		},
		{
			name: "slice/end", input: `["a" "b"]`, read: readStrings, ctx: InSlice,
			want: `decode slice: expect ], but found ", error found in #6 byte of ...|["a" "b"]|..., bigger context ...|["a" "b"]|...`,
		},
		{
			name: "map/array", input: `[]`, read: readMap, ctx: InMap,
			want: `ReadMapCB: expect { or n, but found [, error found in #1 byte of ...|[]|..., bigger context ...|[]|...`,
		},
		{
			name: "map/key", input: `{1:2}`, read: readMap, ctx: InMap,
			want: `ReadString: expects " or n, but found 1, error found in #2 byte of ...|{1:2}|..., bigger context ...|{1:2}|...`,
		},
		{
			name: "map/colon", input: `{"a" 1}`, read: readMap, ctx: InMap,
			want: `ReadMapCB: expect : after object field, but found 1, error found in #6 byte of ...|{"a" 1}|..., bigger context ...|{"a" 1}|...`,
		},
		{
			name: "map/end", input: `{"a":1 "b":2}`, read: readMap, ctx: InMap,
			want: `ReadMapCB: expect }, but found ", error found in #8 byte of ...|{"a":1 "b":2}|..., bigger context ...|{"a":1 "b":2}|...`,
		},
		{
			name: "map/value", input: `{"a":[1 2]}`, read: readMap, ctx: InMap,
			want: `ReadArrayCB: expect ] in the end, but found 2, error found in #9 byte of ...|{"a":[1 2]}|..., bigger context ...|{"a":[1 2]}|...`,
		},
		{
			name: "struct/array", input: `[]`, read: readObject, ctx: InStruct,
			want: `readObjectStart: expect { or n, but found [, error found in #1 byte of ...|[]|..., bigger context ...|[]|...`,
		},
		{
			name: "struct/key", input: `{a:1}`, read: readObject, ctx: InStruct,
			want: `readFieldHash: expect ", but found a, error found in #2 byte of ...|{a:1}|..., bigger context ...|{a:1}|...`,
		},
		{
			name: "struct/key-end-of-input", input: `{"a`, read: readObject, ctx: InStruct,
			want: `readFieldHash: incomplete field name, error found in #3 byte of ...|{"a|..., bigger context ...|{"a|...`,
		},
		{
			name: "struct/colon", input: `{"a" 1}`, read: readObject, ctx: InStruct,
			want: `readFieldHash: expect :, but found 1, error found in #6 byte of ...|{"a" 1}|..., bigger context ...|{"a" 1}|...`,
		},
		{
			name: "struct/end", input: `{"a":1 "b":2}`, read: readObject, ctx: InStruct,
			want: `isObjectEnd: object ended prematurely, unexpected char ", error found in #8 byte of ...|{"a":1 "b":2}|..., bigger context ...|{"a":1 "b":2}|...`,
		},
		{
			name: "large-struct/key", input: `{a:1}`, read: readObject, ctx: InLargeStruct,
			want: `ReadString: expects " or n, but found a, error found in #2 byte of ...|{a:1}|..., bigger context ...|{a:1}|...`,
		},
		{
			name: "large-struct/colon", input: `{"a" 1}`, read: readObject, ctx: InLargeStruct,
			want: `ReadObject: expect : after object field, but found 1, error found in #6 byte of ...|{"a" 1}|..., bigger context ...|{"a" 1}|...`,
		},
		{
			name: "large-struct/end", input: `{"a":1 "b":2}`, read: readObject, ctx: InLargeStruct,
			want: `struct Decode: expect }, but found ", error found in #8 byte of ...|{"a":1 "b":2}|..., bigger context ...|{"a":1 "b":2}|...`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewScanner([]byte(tc.input))
			err := tc.read(&s)
			require.Error(t, err)
			assert.EqualError(t, s.WrapError(err, tc.ctx, ""), tc.want)
			assert.EqualError(t, s.WrapError(err, tc.ctx, "pkg.typ.Field: "), "pkg.typ.Field: "+tc.want)
		})
	}

	t.Run("excerpt", func(t *testing.T) {
		// The excerpts hold up to 10 and 50 bytes on each side of the position.
		input := `{"0123456789012345678901234567890123456789012345678901234567890123456789":tru, "0123456789012345678901234567890123456789012345678901234567890123456789":1}`
		s := NewScanner([]byte(input))
		more, err := s.ReadObjectStart()
		require.NoError(t, err)
		require.True(t, more)
		_, err = s.ReadKey()
		require.NoError(t, err)
		_, err = s.ReadBool()
		require.Error(t, err)
		assert.EqualError(t, s.WrapError(err, InValue, ""),
			`skipThreeBytes: expect rue, error found in #10 byte of ...|6789":tru, "01234567|..., bigger context ...|67890123456789012345678901234567890123456789":tru, "012345678901234567890123456789012345678901234567|...`)
	})

	t.Run("wrapped", func(t *testing.T) {
		s := NewScanner([]byte(`1`))
		_, err := s.ReadString()
		require.Error(t, err)
		wrapped := s.WrapError(err, InValue, "inner: ")
		// An error is described once: a second call only adds the prefix.
		assert.Same(t, wrapped, s.WrapError(wrapped, InStruct, ""))
		assert.EqualError(t, s.WrapError(wrapped, InStruct, "outer: "), "outer: "+wrapped.Error())
	})

	t.Run("other", func(t *testing.T) {
		s := NewScanner(nil)
		err := errors.New("other")
		assert.NoError(t, s.WrapError(nil, InValue, "prefix: "))
		assert.Same(t, err, s.WrapError(err, InValue, ""))
		assert.EqualError(t, s.WrapError(err, InValue, "prefix: "), "prefix: other")
	})
}
