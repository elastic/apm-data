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

package elasticapm

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sync/semaphore"

	"github.com/elastic/apm-data/model/modelpb"
)

const (
	benchRichSpan = `{"span": {"trace_id": "abcdef0123456789abcdef9876543210", "parent_id": "abcdef0123456789", "id": "1234567890aaaade", "transaction_id": "01af25874dec69dd", "sync": true, "name": "SELECT FROM product_types", "type": "db.postgresql.query", "start": 2.83092, "duration": 3.781912, "timestamp": 1532976822281000, "outcome": "success", "stacktrace": [{"filename": "net.js", "classname": "Core.js", "lineno": 547}, {"function": "onread", "abs_path": "net.js", "filename": "net.js", "lineno": 547, "library_frame": true, "vars": {"key": "value"}, "module": "some module", "colno": 4, "context_line": "line3", "pre_context": ["var trans = this.currentTransaction", ""], "post_context": ["ins.currentTransaction = prev", "return result"]}], "context": {"tags": {"tag1": "value1", "tag2": 123, "tag3": 12.34, "tag4": true}, "db": {"instance": "customers", "statement": "SELECT * FROM product_types WHERE user_id=?", "type": "sql", "user": "readonly_user", "link": "other.db.com", "rows_affected": 2}, "http": {"url": "http://localhost:8000", "status_code": 200, "response": {"headers": {"content-type": "application/json"}, "status_code": 200, "transfer_size": 30012, "encoded_body_size": 356, "decoded_body_size": 401}, "method": "GET"}, "destination": {"address": "0:0::0:1", "port": 5432, "service": {"type": "db", "name": "postgresql", "resource": "postgres/testdb"}}, "service": {"name": "service1", "agent": {"version": "2.2", "name": "elastic-ruby", "ephemeral_id": "justanid"}}}}}`

	benchRichTransaction = `{"transaction": {"id": "88dee29a6571b948", "trace_id": "ba7f5d18ac4c7f39d1ff070c79b2bea5", "name": "GET /withlabels", "type": "request", "duration": 1.6199999999999999, "result": "HTTP 2xx", "timestamp": 1652185276804681, "outcome": "success", "sampled": true, "span_count": {"started": 12, "dropped": 0}, "sample_rate": 1.0, "context": {"request": {"env": {"REMOTE_ADDR": "127.0.0.1", "SERVER_NAME": "127.0.0.1", "SERVER_PORT": "5000"}, "method": "GET", "socket": {"remote_address": "127.0.0.1"}, "cookies": {}, "headers": {"host": "localhost:5000", "user-agent": "curl/7.81.0", "accept": "*/*", "app-os": "Android", "content-type": "application/json; charset=utf-8", "content-length": "29"}, "url": {"full": "http://localhost:5000/withlabels?second_with_labels", "protocol": "http:", "hostname": "localhost", "pathname": "/withlabels", "port": "5000", "search": "?second_with_labels"}}, "response": {"status_code": 200, "headers": {"Content-Type": "application/json", "Content-Length": "14"}}, "tags": {"appOs": "Android", "email_set": "hello@hello.com", "time_set": 1652185276}}}}`
)

func BenchmarkHandleStream(b *testing.B) {
	heavyPayload, err := os.ReadFile(filepath.Join("internal", "modeldecoder", "v2", "testdata", "heavy.ndjson"))
	if err != nil {
		b.Fatal(err)
	}

	var spanBuf bytes.Buffer
	spanBuf.WriteString(validMetadata)
	spanBuf.WriteByte('\n')
	for range 50 {
		spanBuf.WriteString(validSpan)
		spanBuf.WriteByte('\n')
		spanBuf.WriteString(benchRichSpan)
		spanBuf.WriteByte('\n')
	}

	var txBuf bytes.Buffer
	txBuf.WriteString(validMetadata)
	txBuf.WriteByte('\n')
	for range 50 {
		txBuf.WriteString(validTransaction)
		txBuf.WriteByte('\n')
		txBuf.WriteString(benchRichTransaction)
		txBuf.WriteByte('\n')
	}

	var rumBuf bytes.Buffer
	rumBuf.WriteString(validRUMv3Metadata)
	rumBuf.WriteByte('\n')
	for range 10 {
		rumBuf.WriteString(validRUMv3Error)
		rumBuf.WriteByte('\n')
		rumBuf.WriteString(validRUMv3Transaction)
		rumBuf.WriteByte('\n')
	}

	cases := []struct {
		name    string
		payload []byte
	}{
		{name: "Heavy", payload: heavyPayload},
		{name: "Spans", payload: spanBuf.Bytes()},
		{name: "Transactions", payload: txBuf.Bytes()},
		{name: "RUMv3", payload: rumBuf.Bytes()},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			p := NewProcessor(Config{
				MaxEventSize: 300 * 1024,
				Semaphore:    semaphore.NewWeighted(1),
			})
			ctx := context.Background()
			reader := bytes.NewReader(tc.payload)
			b.SetBytes(int64(len(tc.payload)))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				reader.Reset(tc.payload)
				var res Result
				var base modelpb.APMEvent
				if err := p.HandleStream(ctx, &base, reader, 100, nopBatchProcessor{}, &res); err != nil {
					b.Fatal(err)
				}
				if res.Invalid != 0 || res.Accepted == 0 {
					b.Fatalf("unexpected result: accepted=%d invalid=%d errors=%v", res.Accepted, res.Invalid, res.Errors)
				}
			}
		})
	}
}
