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

	"github.com/elastic/apm-data/model/modelpb"
	"golang.org/x/sync/semaphore"
)

func BenchmarkHandleStream(b *testing.B) {
	for _, name := range []string{"heavy", "spans", "transactions", "errors", "metricsets", "transactions_spans_rum"} {
		b.Run(name, func(b *testing.B) {
			data, err := os.ReadFile(filepath.Join("internal", "modeldecoder", "v2", "testdata", name+".ndjson"))
			if err != nil {
				b.Fatal(err)
			}
			p := NewProcessor(Config{
				MaxEventSize: 300 * 1024,
				Semaphore:    semaphore.NewWeighted(1),
			})
			processor := nopBatchProcessor{}
			base := &modelpb.APMEvent{}
			ctx := context.Background()
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				var result Result
				if err := p.HandleStream(ctx, base, bytes.NewReader(data), 10, processor, &result); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
