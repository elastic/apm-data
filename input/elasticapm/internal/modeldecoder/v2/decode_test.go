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
	"bytes"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elastic/apm-data/input/elasticapm/internal/decoder"
	"github.com/elastic/apm-data/input/elasticapm/internal/modeldecoder"
	"github.com/elastic/apm-data/model/modelpb"
)

func TestDecodeGeneratedEdgeCases(t *testing.T) {
	t.Run("case-insensitive-keys-and-unknown-fields", func(t *testing.T) {
		line := `{"SPAN":{"ID":"span-1","Trace_ID":"trace-1","Parent_ID":"parent-1","Name":"GET /items\n","Type":"db","Duration":12.5,"Timestamp":1532976822281000,"Unknown_Obj":{"a":[1,true,null,"x"]},"unknown_lower":42}}` + "\n"
		dec := decoder.NewNDJSONStreamDecoder(bytes.NewBufferString(line), 64*1024)
		input := modeldecoder.Input{Base: &modelpb.APMEvent{}}
		var batch modelpb.Batch
		err := DecodeNestedSpan(dec, &input, &batch)
		if err != nil {
			require.ErrorIs(t, err, io.EOF)
		}
		require.Len(t, batch, 1)
		assert.Equal(t, "span-1", batch[0].Span.Id)
		assert.Equal(t, "trace-1", batch[0].Trace.Id)
		assert.Equal(t, "parent-1", batch[0].ParentId)
		assert.Equal(t, "GET /items\n", batch[0].Span.Name)
		assert.Equal(t, "db", batch[0].Span.Type)
	})

	t.Run("duplicate-keys-last-wins-and-nulls", func(t *testing.T) {
		line := `{"span":{"id":"first","id":"second","trace_id":"t1","parent_id":"p1","name":"n1","type":"app","duration":1,"timestamp":1532976822281000,"stacktrace":null,"context":null}}` + "\n"
		dec := decoder.NewNDJSONStreamDecoder(bytes.NewBufferString(line), 64*1024)
		input := modeldecoder.Input{Base: &modelpb.APMEvent{}}
		var batch modelpb.Batch
		err := DecodeNestedSpan(dec, &input, &batch)
		if err != nil {
			require.ErrorIs(t, err, io.EOF)
		}
		require.Len(t, batch, 1)
		assert.Equal(t, "second", batch[0].Span.Id)
		assert.Empty(t, batch[0].Span.Stacktrace)
	})

	t.Run("escaped-keys-and-surrogates", func(t *testing.T) {
		line := `{"span":{"\u0069d":"span-emoji","trace_id":"t1","parent_id":"p1","name":"hello \uD83D\uDE00","type":"app","duration":1,"timestamp":1532976822281000}}` + "\n"
		dec := decoder.NewNDJSONStreamDecoder(bytes.NewBufferString(line), 64*1024)
		input := modeldecoder.Input{Base: &modelpb.APMEvent{}}
		var batch modelpb.Batch
		err := DecodeNestedSpan(dec, &input, &batch)
		if err != nil {
			require.ErrorIs(t, err, io.EOF)
		}
		require.Len(t, batch, 1)
		assert.Equal(t, "span-emoji", batch[0].Span.Id)
		assert.Equal(t, "hello 😀", batch[0].Span.Name)
	})
}

// TestDecodeErrors asserts the errors reported for malformed and mistyped
// input: the path of struct fields leading to the offending value, followed
// by the failed operation. Input data is only reported by errors that do not
// state which byte was found.
func TestDecodeErrors(t *testing.T) {
	decodeTransaction := func(dec decoder.Decoder) error {
		var batch modelpb.Batch
		return DecodeNestedTransaction(dec, &modeldecoder.Input{Base: &modelpb.APMEvent{}}, &batch)
	}
	decodeMetadata := func(dec decoder.Decoder) error {
		var out modelpb.APMEvent
		return DecodeNestedMetadata(dec, &out)
	}
	for _, tc := range []struct {
		decode func(decoder.Decoder) error
		input  string
		want   string
	}{
		{decode: decodeTransaction, input: `{"transaction":{"id":12345}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.ID: ReadString: expects " or n,`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","trace_id":null,"duration":"1s"}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Duration: readNumberAsString: invalid number, error found in #10 byte of ...|uration":"1s"}}|..., bigger context ...|ransaction":{"id":"a","trace_id":null,"duration":"1s"}}|...`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","duration":1.}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Duration: readFloat64SlowPath: dot can not be last character, error found in #10 byte of ...|ation":1.}}|..., bigger context ...|{"transaction":{"id":"a","duration":1.}}|...`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","sampled":"yes"}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Sampled: ReadBool: expect t or f,`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","sampled":tru}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Sampled: skipThreeBytes: expect rue, error found in #10 byte of ...|pled":tru}}|..., bigger context ...|{"transaction":{"id":"a","sampled":tru}}|...`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","timestamp":"yesterday"}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Timestamp: failed to parse the provided time string`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","timestamp":true}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Timestamp: invalid input type for timestamp`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","timestamp":1.5}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Timestamp: assertInteger: can not decode float as int, error found in #10 byte of ...|estamp":1.5}}|..., bigger context ...|{"transaction":{"id":"a","timestamp":1.5}}|...`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","span_count":{"started":"1"}}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.SpanCount: v2.transactionSpanCount.Started: readUint64: unexpected character: ", error found in #10 byte of ...|started":"1"}}}|..., bigger context ...|{"transaction":{"id":"a","span_count":{"started":"1"}}}|...`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","span_count":{"started":1.5}}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.SpanCount: v2.transactionSpanCount.Started: assertInteger: can not decode float as int, error found in #10 byte of ...|tarted":1.5}}}|..., bigger context ...|"transaction":{"id":"a","span_count":{"started":1.5}}}|...`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","span_count":{"started":99999999999999999999}}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.SpanCount: v2.transactionSpanCount.Started: readUint64: overflow, error found in #10 byte of ...|9999999999}}}|..., bigger context ...|":"a","span_count":{"started":99999999999999999999}}}|...`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","span_count":[]}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.SpanCount: readObjectStart: expect { or n,`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","span_count":{"started":1 "dropped":2}}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.SpanCount: v2.transactionSpanCount.isObjectEnd: object ended prematurely, unexpected char ", error found in #10 byte of ...|arted":1 "dropped":2|..., bigger context ...|transaction":{"id":"a","span_count":{"started":1 "dropped":2}}}|...`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","span_count":{"started" 1}}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.SpanCount: v2.transactionSpanCount.readFieldHash: expect :,`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","span_count":{started:1}}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.SpanCount: v2.transactionSpanCount.readFieldHash: expect ",`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","context":{"request":{"headers":"x"}}}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Context: v2.context.Request: v2.contextRequest.Headers: invalid input type for HTTPHeader`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","context":{"request":{"headers":{"a":1}}}}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Context: v2.context.Request: v2.contextRequest.Headers: invalid input for HTTPHeader value type: json.Number`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","context":{"request":{"headers":{"a":["b",null]}}}}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Context: v2.context.Request: v2.contextRequest.Headers: invalid input for HTTPHeader slice value type: <nil>`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","context":{"tags":[]}}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Context: v2.context.Tags: ReadMapCB: expect { or n,`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","context":{"tags":{"a":nul}}}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Context: v2.context.Tags: skipFourBytes: expect null, error found in #10 byte of ...|:{"a":nul}}}}|..., bigger context ...|transaction":{"id":"a","context":{"tags":{"a":nul}}}}|...`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","context":{"tags":{"a":{"b":1]}}}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Context: v2.context.Tags: ReadMapCB: object not ended with }, error found in #10 byte of ...|a":{"b":1]}}}}|..., bigger context ...|nsaction":{"id":"a","context":{"tags":{"a":{"b":1]}}}}|...`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","context":{"custom":{"a":[1 2]}}}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Context: v2.context.Custom: ReadArrayCB: expect ] in the end,`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","links":{}}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Links: []v2.spanLink: decode slice: expect [ or n,`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","links":[{"trace_id":1}]}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Links: []v2.spanLink: v2.spanLink.TraceID: ReadString: expects " or n,`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","links":[{"trace_id":"1"} {"span_id":"2"}]}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Links: []v2.spanLink: decode slice: expect ],`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","marks":{"a":{"b":"c"}}}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Marks: readNumberAsString: invalid number, error found in #10 byte of ...|"a":{"b":"c"}}}}|..., bigger context ...|{"transaction":{"id":"a","marks":{"a":{"b":"c"}}}}|...`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a","marks":{"a":{"b":1}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Marks: ReadObjectCB: object not ended with }, error found in #10 byte of ...|a":{"b":1}|..., bigger context ...|{"transaction":{"id":"a","marks":{"a":{"b":1}|...`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a" "type":"b"}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: struct Decode: expect },`},
		{decode: decodeTransaction, input: `{"transaction":{"id" "a"}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.ReadObject: expect : after object field,`},
		{decode: decodeTransaction, input: `{"transaction":{"name":"a\qb"}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Name: readEscapedChar: invalid escape char after \, error found in #10 byte of ...|name":"a\qb"}}|..., bigger context ...|{"transaction":{"name":"a\qb"}}|...`},
		{decode: decodeTransaction, input: `{"transaction":{"name":"a\u12g4"}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Name: readU4: expects 0~9 or a~f,`},
		{decode: decodeTransaction, input: `{"transaction":{"name":"abc`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Name: readStringSlowPath: unexpected end of input, error found in #10 byte of ...|name":"abc|..., bigger context ...|{"transaction":{"name":"abc|...`},
		{decode: decodeTransaction, input: "{\"transaction\":{\"name\":\"a\x01b\"}}", want: "decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Name: ReadString: invalid control character found: 1, error found in #10 byte of ...|\"name\":\"a\x01b\"}}|..., bigger context ...|{\"transaction\":{\"name\":\"a\x01b\"}}|..."},
		{decode: decodeTransaction, input: `{"transaction":{"unknown":@}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.Skip: do not know how to skip: 64, error found in #10 byte of ...|unknown":@}}|..., bigger context ...|{"transaction":{"unknown":@}}|...`},
		{decode: decodeTransaction, input: `{"transaction":{"unknown":{"a":1,}}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.ReadString: expects " or n,`},
		{decode: decodeTransaction, input: `{"transaction":"x"}`, want: `decode error: data read error: v2.transactionRoot.Transaction: readObjectStart: expect { or n,`},
		{decode: decodeTransaction, input: `["transaction"]`, want: `decode error: data read error: readObjectStart: expect { or n,`},
		{decode: decodeTransaction, input: `{"transaction":{"id":"a"}`, want: "decode error: data read error: v2.transactionRoot.isObjectEnd: object ended prematurely, unexpected char \x00, error found in #10 byte of ...|{\"id\":\"a\"}|..., bigger context ...|{\"transaction\":{\"id\":\"a\"}|..."},
		{decode: decodeTransaction, input: `{"transaction":{"dropped_spans_stats":[{"duration":{"count":"x"}}]}}`, want: `decode error: data read error: v2.transactionRoot.Transaction: v2.transaction.DroppedSpanStats: []v2.transactionDroppedSpanStats: v2.transactionDroppedSpanStats.Duration: v2.transactionDroppedSpansDuration.Count: readUint64: unexpected character: ", error found in #10 byte of ...|{"count":"x"}}]}}|..., bigger context ...|on":{"dropped_spans_stats":[{"duration":{"count":"x"}}]}}|...`},
		{decode: decodeMetadata, input: `{"metadata":{"invalid-json"}}`, want: `decode error: data read error: v2.metadataRoot.Metadata: v2.metadata.readFieldHash: expect :,`},
		{decode: decodeMetadata, input: `{"metadata":{"service":{"name":1}}}`, want: `decode error: data read error: v2.metadataRoot.Metadata: v2.metadata.Service: v2.metadataService.Name: ReadString: expects " or n,`},
		{decode: decodeMetadata, input: `{"metadata":{"service":{"name":"a"},"process":{"argv":"x"}}}`, want: `decode error: data read error: v2.metadataRoot.Metadata: v2.metadata.Process: v2.metadataProcess.Argv: []string: decode slice: expect [ or n,`},
		{decode: decodeMetadata, input: `{"metadata":{"service":{"name":"a"},"process":{"argv":["x",1]}}}`, want: `decode error: data read error: v2.metadataRoot.Metadata: v2.metadata.Process: v2.metadataProcess.Argv: []string: ReadString: expects " or n,`},
		{decode: decodeMetadata, input: `{"metadata":{"service":{"name":"a"},"process":{"argv":["x" "y"]}}}`, want: `decode error: data read error: v2.metadataRoot.Metadata: v2.metadata.Process: v2.metadataProcess.Argv: []string: decode slice: expect ],`},
		{decode: decodeMetadata, input: `{"metadata":{"service":{"name":"a"},"process":{"pid":"x"}}}`, want: `decode error: data read error: v2.metadataRoot.Metadata: v2.metadata.Process: v2.metadataProcess.Pid: readUint64: unexpected character: ", error found in #10 byte of ...|":{"pid":"x"}}}|..., bigger context ...|tadata":{"service":{"name":"a"},"process":{"pid":"x"}}}|...`},
		{decode: decodeMetadata, input: `{"metadata":{"service":{"name":"a"} "process":{}}}`, want: `decode error: data read error: v2.metadataRoot.Metadata: v2.metadata.isObjectEnd: object ended prematurely, unexpected char ", error found in #10 byte of ...|me":"a"} "process":{|..., bigger context ...|{"metadata":{"service":{"name":"a"} "process":{}}}|...`},
		{decode: decodeMetadata, input: `{"metadata":{"service":{"name":"a"},"labels":{"a":tru}}}`, want: `decode error: data read error: v2.metadataRoot.Metadata: v2.metadata.Labels: skipThreeBytes: expect rue, error found in #10 byte of ...|:{"a":tru}}}|..., bigger context ...|tadata":{"service":{"name":"a"},"labels":{"a":tru}}}|...`},
		{decode: decodeMetadata, input: `{"metadata":{"service":{"name":"a"},"labels":"x"}}`, want: `decode error: data read error: v2.metadataRoot.Metadata: v2.metadata.Labels: ReadMapCB: expect { or n,`},
	} {
		t.Run(tc.input, func(t *testing.T) {
			dec := decoder.NewNDJSONStreamDecoder(bytes.NewBufferString(tc.input+"\n"), 64*1024)
			err := tc.decode(dec)
			var decodeErr modeldecoder.DecoderError
			require.ErrorAs(t, err, &decodeErr)
			assert.Equal(t, tc.want, err.Error())
		})
	}
}
