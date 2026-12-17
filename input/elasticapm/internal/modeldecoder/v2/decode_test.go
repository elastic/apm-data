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

package v2

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elastic/apm-data/input/elasticapm/internal/decoder"
)

func decodeTransaction(t testing.TB, input string) (transaction, error) {
	var root transactionRoot
	err := root.DecodeJSON(decoder.NewJSONDecoder(strings.NewReader(input)).Start())
	return root.Transaction, err
}

func TestDecodeJSON(t *testing.T) {
	tx, err := decodeTransaction(t, `{"unknown":[{"a":null}],"transaction":{
		"id":"abc","sampled":true,"duration":1.5,"timestamp":1599996822281000,
		"span_count":{"started":2,"dropped":null},
		"unknown":{"nested":[1,2,3]},
		"context":{
			"tags":{"a":"b","n":1.5,"t":true},
			"custom":{"a":{"b":[1,null]}},
			"request":{"method":"GET","headers":{"a":"b","c":["d","e"]},"body":{"k":"v"}},
			"user":{"id":123}
		},
		"marks":{"navigationTiming":{"appBeforeBootstrap":608.93,"navigationStart":-21}},
		"dropped_spans_stats":[
			{"destination_service_resource":"a","outcome":"success","duration":{"count":1,"sum":{"us":2}}},
			null
		],
		"links":[{"trace_id":"t","span_id":"s"}]
	}}`)
	require.NoError(t, err)

	assert.Equal(t, "abc", tx.ID.Val)
	assert.True(t, tx.Sampled.IsSet())
	assert.True(t, tx.Sampled.Val)
	assert.Equal(t, 1.5, tx.Duration.Val)
	assert.Equal(t, int64(1599996822281000), tx.Timestamp.Val.UnixMicro())
	assert.Equal(t, 2, tx.SpanCount.Started.Val)
	assert.False(t, tx.SpanCount.Dropped.IsSet())
	assert.Equal(t, map[string]any{"a": "b", "n": json.Number("1.5"), "t": true}, tx.Context.Tags)
	assert.Equal(t, map[string]any{"a": map[string]any{"b": []any{json.Number("1"), nil}}}, tx.Context.Custom)
	assert.Equal(t, "GET", tx.Context.Request.Method.Val)
	assert.Equal(t, http.Header{"A": {"b"}, "C": {"d", "e"}}, tx.Context.Request.Headers.Val)
	assert.Equal(t, map[string]any{"k": "v"}, tx.Context.Request.Body.Val)
	assert.Equal(t, json.Number("123"), tx.Context.User.ID.Val)
	assert.Equal(t, map[string]transactionMarkEvents{
		"navigationTiming": {Measurements: map[string]float64{"appBeforeBootstrap": 608.93, "navigationStart": -21}},
	}, tx.Marks.Events)
	require.Len(t, tx.DroppedSpanStats, 2)
	assert.Equal(t, "a", tx.DroppedSpanStats[0].DestinationServiceResource.Val)
	assert.Equal(t, 2, tx.DroppedSpanStats[0].Duration.Sum.Us.Val)
	assert.False(t, tx.DroppedSpanStats[1].IsSet())
	require.Len(t, tx.Links, 1)
	assert.Equal(t, "t", tx.Links[0].TraceID.Val)
}

func TestDecodeJSONNames(t *testing.T) {
	// Names are matched case-insensitively, like encoding/json does.
	tx, err := decodeTransaction(t, `{"Transaction":{"ID":"abc","Span_Count":{"STARTED":2}}}`)
	require.NoError(t, err)
	assert.Equal(t, "abc", tx.ID.Val)
	assert.Equal(t, 2, tx.SpanCount.Started.Val)

	// Names may be escaped.
	tx, err = decodeTransaction(t, `{"transaction":{"\u0069d":"abc"}}`)
	require.NoError(t, err)
	assert.Equal(t, "abc", tx.ID.Val)

	// The last of duplicate names wins, and objects are merged.
	tx, err = decodeTransaction(t, `{"transaction":{"id":"a","links":[{"span_id":"1"},{"span_id":"2"}]},"transaction":{"id":"b","links":[{"span_id":"3"}]}}`)
	require.NoError(t, err)
	assert.Equal(t, "b", tx.ID.Val)
	require.Len(t, tx.Links, 1)
	assert.Equal(t, "3", tx.Links[0].SpanID.Val)

	// Promoted fields of embedded structs, with dotted names.
	var root logRoot
	require.NoError(t, root.DecodeJSON(decoder.NewJSONDecoder(strings.NewReader(
		`{"log":{"message":"m","service.name":"svc","log.level":"warn","process.thread.name":"main","error":{"type":"t"}}}`,
	)).Start()))
	assert.Equal(t, "m", root.Log.Message.Val)
	assert.Equal(t, "svc", root.Log.ServiceName.Val)
	assert.Equal(t, "warn", root.Log.Level.Val)
	assert.Equal(t, "main", root.Log.ProcessThreadName.Val)
	assert.Equal(t, map[string]any{"type": "t"}, root.Log.EcsLogErrorFields.NestedStruct)
}

func TestDecodeJSONNull(t *testing.T) {
	tx, err := decodeTransaction(t, `{"transaction":{
		"id":null,"sampled":null,"duration":null,"timestamp":null,"span_count":null,
		"context":{"tags":null,"request":{"headers":null,"body":null}},
		"marks":null,"dropped_spans_stats":null,"links":null
	}}`)
	require.NoError(t, err)
	assert.False(t, tx.IsSet())
	assert.Nil(t, tx.Links)

	tx, err = decodeTransaction(t, `{"transaction":null}`)
	require.NoError(t, err)
	assert.False(t, tx.IsSet())

	tx, err = decodeTransaction(t, `null`)
	require.NoError(t, err)
	assert.False(t, tx.IsSet())

	tx, err = decodeTransaction(t, `{"transaction":{"links":[]}}`)
	require.NoError(t, err)
	assert.NotNil(t, tx.Links)
	assert.Empty(t, tx.Links)
}

func TestDecodeJSONErrors(t *testing.T) {
	for input, expected := range map[string]string{
		`"transaction"`:                                                 `expected JSON object, but found string within ""`,
		`{"transaction":[]}`:                                            `expected JSON object, but found array within "/transaction"`,
		`{"transaction":{"id":1}}`:                                      `expected JSON string, but found number within "/transaction/id"`,
		`{"transaction":{"sampled":"yes"}}`:                             `expected JSON boolean, but found string within "/transaction/sampled"`,
		`{"transaction":{"duration":"1"}}`:                              `expected JSON number, but found string within "/transaction/duration"`,
		`{"transaction":{"span_count":{"started":1.5}}}`:                `cannot decode JSON number as an integer within "/transaction/span_count/started"`,
		`{"transaction":{"timestamp":"yesterday"}}`:                     `failed to parse the provided time string within "/transaction/timestamp"`,
		`{"transaction":{"timestamp":true}}`:                            `invalid input type for timestamp within "/transaction/timestamp"`,
		`{"transaction":{"links":{}}}`:                                  `expected JSON array, but found object within "/transaction/links"`,
		`{"transaction":{"links":[{"span_id":1}]}}`:                     `expected JSON string, but found number within "/transaction/links/0/span_id"`,
		`{"transaction":{"context":{"tags":[]}}}`:                       `expected JSON object, but found array within "/transaction/context/tags"`,
		`{"transaction":{"context":{"request":{"headers":1}}}}`:         `invalid input type for HTTPHeader within "/transaction/context/request/headers"`,
		`{"transaction":{"context":{"request":{"headers":{"a":1}}}}}`:   `invalid input for HTTPHeader value type: json.Number within "/transaction/context/request/headers/a"`,
		`{"transaction":{"context":{"request":{"headers":{"a":[1]}}}}}`: `invalid input for HTTPHeader slice value type: json.Number within "/transaction/context/request/headers/a/0"`,
		`{"transaction":{"marks":{"a":{"b":"c"}}}}`:                     `expected JSON number, but found string within "/transaction/marks/a/b"`,
	} {
		_, err := decodeTransaction(t, input)
		assert.EqualError(t, err, expected, input)
	}
}

func TestDecodeJSONSyntaxErrors(t *testing.T) {
	// Syntax errors are reported by encoding/json/jsontext,
	// with the location of the error.
	for _, input := range []string{
		`{"transaction":{"id":"a"`,
		`{"transaction":{"id"}}`,
		`{"transaction":{"id":"a",}}`,
		`{"transaction":{"unknown":{"a":tru}}}`,
		`{"transaction":{"duration":01}}`,
		"{\"transaction\":{\"id\":\"a\nb\"}}",
	} {
		_, err := decodeTransaction(t, input)
		if assert.Error(t, err, input) {
			assert.True(t, strings.HasPrefix(err.Error(), "jsontext: "), err.Error())
			assert.Contains(t, err.Error(), ` within "/transaction`)
			assert.Contains(t, err.Error(), ` after offset `)
		}
	}
}
