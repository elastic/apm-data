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
