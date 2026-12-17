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
	"time"

	"go.elastic.co/fastjson"
)

//go:generate go run go.elastic.co/fastjson/cmd/generate-fastjson -f -o marshal_fastjson.go .

const (
	// timestampFormat formats timestamps according to Elasticsearch's
	// strict_date_optional_time date format, which includes a fractional
	// seconds component.
	timestampFormat = "2006-01-02T15:04:05.000Z07:00"
)

// Document is the Elasticsearch JSON document representation of an APM event.
type Document struct {
	Span        *Span        `json:"span,omitempty"`
	Transaction *Transaction `json:"transaction,omitempty"`
	Metricset   *Metricset   `json:"metricset,omitempty"`
	Error       *Error       `json:"error,omitempty"`

	TimestampStruct *Timestamp              `json:"timestamp,omitempty"`
	Labels          map[string]Label        `json:"labels,omitempty"`
	NumericLabels   map[string]NumericLabel `json:"numeric_labels,omitempty"`

	Cloud       *Cloud       `json:"cloud,omitempty"`
	Service     *Service     `json:"service,omitempty"`
	FAAS        *FAAS        `json:"faas,omitempty"`
	Network     *Network     `json:"network,omitempty"`
	Container   *Container   `json:"container,omitempty"`
	User        *User        `json:"user,omitempty"`
	Device      *Device      `json:"device,omitempty"`
	Kubernetes  *Kubernetes  `json:"kubernetes,omitempty"`
	Observer    *Observer    `json:"observer,omitempty"`
	Agent       *Agent       `json:"agent,omitempty"`
	HTTP        *HTTP        `json:"http,omitempty"`
	UserAgent   *UserAgent   `json:"user_agent,omitempty"`
	Parent      *Parent      `json:"parent,omitempty"`
	Trace       *Trace       `json:"trace,omitempty"`
	Host        *Host        `json:"host,omitempty"`
	URL         *URL         `json:"url,omitempty"`
	Log         *Log         `json:"log,omitempty"`
	Source      *Source      `json:"source,omitempty"`
	Client      *Client      `json:"client,omitempty"`
	Child       *Child       `json:"child,omitempty"`
	Destination *Destination `json:"destination,omitempty"`
	Session     *Session     `json:"session,omitempty"`
	Process     *Process     `json:"process,omitempty"`
	Event       *Event       `json:"event,omitempty"`
	Code        *Code        `json:"code,omitempty"`
	System      *System      `json:"system,omitempty"`

	Timestamp  Time        `json:"@timestamp"`
	DataStream *DataStream `json:"data_stream,omitempty"`
	Message    string      `json:"message,omitempty"`
	DocCount   uint64      `json:"_doc_count,omitempty"`
}

type Time time.Time

func (t Time) MarshalFastJSON(w *fastjson.Writer) error {
	tt := time.Time(t)
	if tt.Location() == time.UTC {
		if unix := tt.Unix(); unix >= 0 && unix < 253402300800 {
			// Fast path for UTC timestamps in [1970-01-01, 9999-12-31]:
			// format `"2006-01-02T15:04:05.000Z"` directly without layout parsing.
			days := unix / 86400
			secOfDay := unix - days*86400
			// Howard Hinnant's civil_from_days algorithm.
			z := days + 719468
			era := z / 146097
			doe := z - era*146097
			yoe := (doe - doe/1460 + doe/36524 - doe/146096) / 365
			year := yoe + era*400
			doy := doe - (365*yoe + yoe/4 - yoe/100)
			mp := (5*doy + 2) / 153
			day := doy - (153*mp+2)/5 + 1
			month := mp + 3
			if mp >= 10 {
				month = mp - 9
				year++
			}
			hour := secOfDay / 3600
			secOfDay -= hour * 3600
			min := secOfDay / 60
			sec := secOfDay - min*60
			ms := tt.Nanosecond() / 1_000_000

			var buf [26]byte
			buf[0] = '"'
			buf[1] = byte('0' + year/1000)
			buf[2] = byte('0' + (year/100)%10)
			buf[3] = byte('0' + (year/10)%10)
			buf[4] = byte('0' + year%10)
			buf[5] = '-'
			buf[6] = byte('0' + month/10)
			buf[7] = byte('0' + month%10)
			buf[8] = '-'
			buf[9] = byte('0' + day/10)
			buf[10] = byte('0' + day%10)
			buf[11] = 'T'
			buf[12] = byte('0' + hour/10)
			buf[13] = byte('0' + hour%10)
			buf[14] = ':'
			buf[15] = byte('0' + min/10)
			buf[16] = byte('0' + min%10)
			buf[17] = ':'
			buf[18] = byte('0' + sec/10)
			buf[19] = byte('0' + sec%10)
			buf[20] = '.'
			buf[21] = byte('0' + ms/100)
			buf[22] = byte('0' + (ms/10)%10)
			buf[23] = byte('0' + ms%10)
			buf[24] = 'Z'
			buf[25] = '"'
			w.RawBytes(buf[:])
			return nil
		}
	}
	w.RawByte('"')
	w.Time(tt, timestampFormat)
	w.RawByte('"')
	return nil
}

func (t Time) isZero() bool {
	return time.Time(t).IsZero()
}

type DataStream struct {
	Type      string `json:"type,omitempty"`
	Dataset   string `json:"dataset,omitempty"`
	Namespace string `json:"namespace,omitempty"`
}
