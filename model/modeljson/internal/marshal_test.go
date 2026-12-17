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

package modeljson

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.elastic.co/fastjson"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestTimeMarshalFastJSON(t *testing.T) {
	fixedPlus := time.FixedZone("UTC+5:30", 5*3600+30*60)
	fixedMinus := time.FixedZone("UTC-4", -4*3600)
	cases := []time.Time{
		time.Unix(0, 0).UTC(),
		time.Date(1969, 12, 31, 23, 59, 59, 999_000_000, time.UTC),
		time.Date(1970, 1, 1, 0, 0, 0, 123_456_789, time.UTC),
		time.Date(2000, 2, 29, 12, 34, 56, 7_000_000, time.UTC),
		time.Date(2000, 3, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2024, 2, 29, 23, 59, 59, 999_999_999, time.UTC),
		time.Date(2026, 12, 17, 15, 26, 9, 50_000_000, time.UTC),
		time.Date(2100, 2, 28, 23, 59, 59, 0, time.UTC),
		time.Date(2100, 3, 1, 0, 0, 0, 0, time.UTC),
		time.Date(9999, 12, 31, 23, 59, 59, 999_000_000, time.UTC),
		time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 6, 15, 8, 30, 45, 321_000_000, fixedPlus),
		time.Date(2026, 6, 15, 8, 30, 45, 321_000_000, fixedMinus),
	}

	var w fastjson.Writer
	for _, tt := range cases {
		w.Reset()
		require.NoError(t, Time(tt).MarshalFastJSON(&w))
		expected := `"` + tt.Format(timestampFormat) + `"`
		assert.Equal(t, expected, string(w.Bytes()), "time=%v", tt)
	}

	// Exhaustively check every day from 1970-01-01 through 2400-12-31 (full 400-year Gregorian cycle).
	cur := time.Date(1970, 1, 1, 13, 45, 59, 42_000_000, time.UTC)
	end := time.Date(2401, 1, 1, 0, 0, 0, 0, time.UTC)
	for cur.Before(end) {
		w.Reset()
		require.NoError(t, Time(cur).MarshalFastJSON(&w))
		expected := `"` + cur.Format(timestampFormat) + `"`
		if string(w.Bytes()) != expected {
			t.Fatalf("mismatch for %v: got %s, want %s", cur, w.Bytes(), expected)
		}
		cur = cur.AddDate(0, 0, 1)
	}
}

func TestKeyValueSliceMarshalFastJSON(t *testing.T) {
	nested, err := structpb.NewValue(map[string]any{
		"str":  "hello \"world\"\n<tag>",
		"num":  42.5,
		"int":  float64(7),
		"bool": true,
		"nil":  nil,
		"list": []any{"a", float64(1), false, nil, map[string]any{"k": "v"}},
		"obj":  map[string]any{"nested": "ok"},
	})
	require.NoError(t, err)

	kvs := KeyValueSlice{
		{Key: "nil_ptr", Value: nil},
		{Key: "empty_val", Value: &structpb.Value{}},
		{Key: "null_val", Value: structpb.NewNullValue()},
		{Key: "str", Value: structpb.NewStringValue("foo\tbar")},
		{Key: "num", Value: structpb.NewNumberValue(-12.25)},
		{Key: "bool_t", Value: structpb.NewBoolValue(true)},
		{Key: "bool_f", Value: structpb.NewBoolValue(false)},
		{Key: "empty_list", Value: &structpb.Value{Kind: &structpb.Value_ListValue{}}},
		{Key: "empty_struct", Value: &structpb.Value{Kind: &structpb.Value_StructValue{}}},
		{Key: "nested", Value: nested},
	}

	var got fastjson.Writer
	require.NoError(t, kvs.MarshalFastJSON(&got))

	// Compare parsed JSON against reference fastjson.Marshal(w, kv.Value.AsInterface()).
	var ref fastjson.Writer
	ref.RawByte('{')
	for i, kv := range kvs {
		if i != 0 {
			ref.RawByte(',')
		}
		ref.String(kv.Key)
		ref.RawByte(':')
		require.NoError(t, fastjson.Marshal(&ref, kv.Value.AsInterface()))
	}
	ref.RawByte('}')

	var gotMap, refMap map[string]any
	require.NoError(t, json.Unmarshal(got.Bytes(), &gotMap))
	require.NoError(t, json.Unmarshal(ref.Bytes(), &refMap))
	assert.Equal(t, refMap, gotMap)

	// NaN / Inf error parity.
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		badKVs := KeyValueSlice{{Key: "x", Value: structpb.NewNumberValue(bad)}}
		var w fastjson.Writer
		err := badKVs.MarshalFastJSON(&w)
		assert.Error(t, err)
	}
}
