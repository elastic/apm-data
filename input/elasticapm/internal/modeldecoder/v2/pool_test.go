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
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/testing/protocmp"

	"github.com/elastic/apm-data/input/elasticapm/internal/decoder"
	"github.com/elastic/apm-data/input/elasticapm/internal/modeldecoder"
	"github.com/elastic/apm-data/model/modelpb"
)

// TestDecodeReuse tests that an event does not refer to anything that is
// reused for decoding the events following it: the stack frames that are
// pooled, and the strings interned by a stream decoder.
func TestDecodeReuse(t *testing.T) {
	const (
		frame1 = `{"filename":"a.go","function":"fnA","lineno":1,"colno":2,"pre_context":["a1","a2"],"post_context":["a3"],"vars":{"k":"a"}}`
		frame2 = `{"filename":"b.go","function":"fnB","lineno":3,"pre_context":["b1"],"post_context":["b2","b3"],"library_frame":true}`
		frame3 = `{"filename":"c.go","classname":"C","colno":4,"pre_context":["c1","c2","c3"],"post_context":["c4","c5","c6"]}`
	)
	span := func(id, stacktrace string) string {
		return `{"span":{"id":"` + id + `","trace_id":"t","parent_id":"p","name":"n` + id + `","type":"db","duration":1,"start":0,"sync":true,"stacktrace":` + stacktrace + `}}`
	}
	errorEvent := func(id, stacktrace, logStacktrace string) string {
		return `{"error":{"id":"` + id + `","exception":{"message":"m` + id + `","stacktrace":` + stacktrace + `},"log":{"message":"l` + id + `","stacktrace":` + logStacktrace + `}}}`
	}
	metricset := func(samples string) string {
		return `{"metricset":{"timestamp":1599996822281000,"samples":` + samples + `}}`
	}
	for name, tc := range map[string]struct {
		decode func(decoder.Decoder, *modeldecoder.Input, *modelpb.Batch) error
		lines  []string
		// number of lines that are invalid
		invalid int
	}{
		"span": {
			decode: DecodeNestedSpan,
			lines: []string{
				span("1", `[`+frame1+`,`+frame2+`,`+frame3+`]`),
				span("2", `[`+frame3+`]`),
				span("3", `null`),
				span("4", `[`+frame2+`,`+frame1+`]`),
				span("5", `[`+frame1+`,{"filename":1}]`), // invalid
				span("6", `[]`),
				span("7", `[`+frame3+`,`+frame3+`,`+frame3+`,`+frame3+`,`+frame3+`]`),
				span("8", `[`+frame1+`,{}]`), // invalid
				span("9", `[`+frame2+`]`),
			},
			invalid: 2,
		},
		"error": {
			decode: DecodeNestedError,
			lines: []string{
				errorEvent("1", `[`+frame1+`,`+frame2+`]`, `[`+frame3+`]`),
				errorEvent("2", `[`+frame3+`]`, `[`+frame1+`,`+frame2+`,`+frame3+`]`),
				errorEvent("3", `null`, `[]`),
				errorEvent("4", `[`+frame2+`]`, `[{"filename":true}]`), // invalid
				errorEvent("5", `[`+frame2+`,`+frame2+`,`+frame2+`]`, `null`),
				errorEvent("6", `[`+frame1+`]`, `[`+frame1+`]`),
			},
			invalid: 1,
		},
		"metricset": {
			decode: DecodeNestedMetricset,
			lines: []string{
				metricset(`{"a":{"value":1},"b":{"type":"histogram","values":[1,2,3],"counts":[4,5,6]}}`),
				metricset(`{"b":{"value":2},"c":{"type":"histogram","values":[7],"counts":[8]},"d":{"value":3}}`),
				metricset(`{"a":{"value":"x"}}`), // invalid
				metricset(`null`),                // invalid
				metricset(`{"a":{"type":"histogram","values":[9,10],"counts":[11,12]}}`),
				metricset(`{"e":{"value":4}}`),
			},
			invalid: 2,
		},
	} {
		t.Run(name, func(t *testing.T) {
			// decode every line by itself
			var expected modelpb.Batch
			for _, line := range tc.lines {
				dec := decoder.NewJSONDecoder(strings.NewReader(line))
				_ = tc.decode(dec, &modeldecoder.Input{Base: &modelpb.APMEvent{}}, &expected)
			}
			require.Len(t, expected, len(tc.lines)-tc.invalid)

			// decode the lines as a stream, several times for getting
			// what has been decoded into before from the pool
			var batches []modelpb.Batch
			for range 5 {
				var batch modelpb.Batch
				dec := decoder.NewNDJSONStreamDecoder(strings.NewReader(strings.Join(tc.lines, "\n")), 10000)
				for !dec.IsEOF() {
					_ = tc.decode(dec, &modeldecoder.Input{Base: &modelpb.APMEvent{}}, &batch)
				}
				batches = append(batches, batch)
			}
			for _, batch := range append(batches, expected) {
				for _, event := range batch {
					// samples are in the order of iterating a map
					if event.Metricset != nil {
						slices.SortFunc(event.Metricset.Samples, func(a, b *modelpb.MetricsetSample) int {
							return strings.Compare(a.Name, b.Name)
						})
					}
				}
			}
			for _, batch := range batches {
				assert.Empty(t, cmp.Diff(expected, batch, protocmp.Transform()))
			}
		})
	}
}
