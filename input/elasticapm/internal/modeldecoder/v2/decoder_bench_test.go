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

	"github.com/elastic/apm-data/input/elasticapm/internal/decoder"
	"github.com/elastic/apm-data/input/elasticapm/internal/modeldecoder"
	"github.com/elastic/apm-data/model/modelpb"
)

func BenchmarkDecodeNestedSpan(b *testing.B) {
	cases := []struct {
		name string
		line []byte
	}{
		{
			name: "Simple",
			line: []byte(`{"span": {"trace_id": "fdedef0123456789abcdef9876543210", "parent_id": "abcdef0123456789", "id": "abcdef01234567", "child_ids": ["51234abcdef56789"], "transaction_id": "01af25874dec69dd", "name": "GET /api/types", "type": "db.postgresql.query.custom","start": null, "duration": 141.581, "timestamp": 1532976822281000, "outcome": "success"}}` + "\n"),
		},
		{
			name: "Rich",
			line: []byte(`{"span": {"trace_id": "abcdef0123456789abcdef9876543210", "parent_id": "abcdef0123456789", "id": "1234567890aaaade", "transaction_id": "01af25874dec69dd", "sync": true, "name": "SELECT FROM product_types", "type": "db.postgresql.query", "start": 2.83092, "duration": 3.781912, "timestamp": 1532976822281000, "outcome": "success", "stacktrace": [{"filename": "net.js", "classname": "Core.js", "lineno": 547}, {"function": "onread", "abs_path": "net.js", "filename": "net.js", "lineno": 547, "library_frame": true, "vars": {"key": "value"}, "module": "some module", "colno": 4, "context_line": "line3", "pre_context": ["var trans = this.currentTransaction", ""], "post_context": ["ins.currentTransaction = prev", "return result"]}], "context": {"tags": {"tag1": "value1", "tag2": 123, "tag3": 12.34, "tag4": true}, "db": {"instance": "customers", "statement": "SELECT * FROM product_types WHERE user_id=?", "type": "sql", "user": "readonly_user", "link": "other.db.com", "rows_affected": 2}, "http": {"url": "http://localhost:8000", "status_code": 200, "response": {"headers": {"content-type": "application/json"}, "status_code": 200, "transfer_size": 30012, "encoded_body_size": 356, "decoded_body_size": 401}, "method": "GET"}, "destination": {"address": "0:0::0:1", "port": 5432, "service": {"type": "db", "name": "postgresql", "resource": "postgres/testdb"}}, "service": {"name": "service1", "agent": {"version": "2.2", "name": "elastic-ruby", "ephemeral_id": "justanid"}}}}}` + "\n"),
		},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			reader := bytes.NewReader(tc.line)
			dec := decoder.NewNDJSONStreamDecoder(reader, 300*1024)
			input := modeldecoder.Input{Base: &modelpb.APMEvent{}}
			batch := make(modelpb.Batch, 0, 1)
			b.SetBytes(int64(len(tc.line)))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				reader.Reset(tc.line)
				dec.Reset(reader)
				batch = batch[:0]
				if err := DecodeNestedSpan(dec, &input, &batch); err != nil && err != io.EOF {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkDecodeNestedTransaction(b *testing.B) {
	line := []byte(`{"transaction": {"id": "88dee29a6571b948", "trace_id": "ba7f5d18ac4c7f39d1ff070c79b2bea5", "name": "GET /withlabels", "type": "request", "duration": 1.6199999999999999, "result": "HTTP 2xx", "timestamp": 1652185276804681, "outcome": "success", "sampled": true, "span_count": {"started": 12, "dropped": 0}, "sample_rate": 1.0, "context": {"request": {"env": {"REMOTE_ADDR": "127.0.0.1", "SERVER_NAME": "127.0.0.1", "SERVER_PORT": "5000"}, "method": "GET", "socket": {"remote_address": "127.0.0.1"}, "cookies": {}, "headers": {"host": "localhost:5000", "user-agent": "curl/7.81.0", "accept": "*/*", "app-os": "Android", "content-type": "application/json; charset=utf-8", "content-length": "29"}, "url": {"full": "http://localhost:5000/withlabels?second_with_labels", "protocol": "http:", "hostname": "localhost", "pathname": "/withlabels", "port": "5000", "search": "?second_with_labels"}}, "response": {"status_code": 200, "headers": {"Content-Type": "application/json", "Content-Length": "14"}}, "tags": {"appOs": "Android", "email_set": "hello@hello.com", "time_set": 1652185276}}}}` + "\n")
	reader := bytes.NewReader(line)
	dec := decoder.NewNDJSONStreamDecoder(reader, 300*1024)
	input := modeldecoder.Input{Base: &modelpb.APMEvent{}}
	batch := make(modelpb.Batch, 0, 1)
	b.SetBytes(int64(len(line)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		reader.Reset(line)
		dec.Reset(reader)
		batch = batch[:0]
		if err := DecodeNestedTransaction(dec, &input, &batch); err != nil && err != io.EOF {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeNestedMetadata(b *testing.B) {
	line := []byte(`{"metadata": {"service": {"name": "1234_service-12a3","node": {"configured_name": "node-123"},"version": "5.1.3","environment": "staging","language": {"name": "ecmascript","version": "8"},"runtime": {"name": "node","version": "8.0.0"},"framework": {"name": "Express","version": "1.2.3"},"agent": {"name": "elastic-node","version": "3.14.0"}},"user": {"id": "123user", "username": "bar", "email": "bar@user.com"}, "labels": {"tag0": null, "tag1": "one", "tag2": 2}, "process": {"pid": 1234,"ppid": 6789,"title": "node","argv": ["node","server.js"]},"system": {"hostname": "prod1.example.com","architecture": "x64","platform": "darwin", "container": {"id": "container-id"}, "kubernetes": {"namespace": "namespace1", "pod": {"uid": "pod-uid", "name": "pod-name"}, "node": {"name": "node-name"}}},"cloud":{"account":{"id":"account_id","name":"account_name"},"availability_zone":"cloud_availability_zone","instance":{"id":"instance_id","name":"instance_name"},"machine":{"type":"machine_type"},"project":{"id":"project_id","name":"project_name"},"provider":"cloud_provider","region":"cloud_region","service":{"name":"lambda"}}}}` + "\n")
	reader := bytes.NewReader(line)
	dec := decoder.NewNDJSONStreamDecoder(reader, 300*1024)
	b.SetBytes(int64(len(line)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		reader.Reset(line)
		dec.Reset(reader)
		var out modelpb.APMEvent
		if err := DecodeNestedMetadata(dec, &out); err != nil && err != io.EOF {
			b.Fatal(err)
		}
	}
}
