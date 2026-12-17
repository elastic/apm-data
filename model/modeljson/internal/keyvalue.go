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
	"errors"
	"math"

	"github.com/elastic/apm-data/model/modelpb"
	"go.elastic.co/fastjson"
	"google.golang.org/protobuf/types/known/structpb"
)

type KeyValueSlice []*modelpb.KeyValue

func (s *KeyValueSlice) MarshalFastJSON(w *fastjson.Writer) error {
	var firstErr error
	w.RawByte('{')
	for i, kv := range *s {
		if i != 0 {
			w.RawByte(',')
		}
		w.String(kv.Key)
		w.RawByte(':')
		if err := marshalStructPBValue(w, kv.Value); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	w.RawByte('}')
	return firstErr
}

func marshalStructPBValue(w *fastjson.Writer, v *structpb.Value) error {
	if v == nil {
		w.RawString("null")
		return nil
	}
	switch k := v.Kind.(type) {
	case nil, *structpb.Value_NullValue:
		w.RawString("null")
		return nil
	case *structpb.Value_StringValue:
		w.String(k.StringValue)
		return nil
	case *structpb.Value_NumberValue:
		if math.IsNaN(k.NumberValue) {
			return errors.New("json: unsupported value: NaN")
		}
		if math.IsInf(k.NumberValue, 0) {
			return errors.New("json: unsupported value: Inf")
		}
		w.Float64(k.NumberValue)
		return nil
	case *structpb.Value_BoolValue:
		w.Bool(k.BoolValue)
		return nil
	case *structpb.Value_ListValue:
		w.RawByte('[')
		var firstErr error
		if k.ListValue != nil {
			for i, elem := range k.ListValue.Values {
				if i != 0 {
					w.RawByte(',')
				}
				if err := marshalStructPBValue(w, elem); err != nil && firstErr == nil {
					firstErr = err
				}
			}
		}
		w.RawByte(']')
		return firstErr
	case *structpb.Value_StructValue:
		w.RawByte('{')
		var firstErr error
		if k.StructValue != nil {
			first := true
			for fk, fv := range k.StructValue.Fields {
				if first {
					first = false
				} else {
					w.RawByte(',')
				}
				w.String(fk)
				w.RawByte(':')
				if err := marshalStructPBValue(w, fv); err != nil && firstErr == nil {
					firstErr = err
				}
			}
		}
		w.RawByte('}')
		return firstErr
	default:
		return fastjson.Marshal(w, v.AsInterface())
	}
}
