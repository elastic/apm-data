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

package generator

import (
	"fmt"
	"go/types"
	"io"
	"strings"
)

type decodeField struct {
	jsonKey  string
	selector string
	field    structField
}

func (g *CodeGenerator) generateDecodeJSON(structTyp structType, key string) error {
	if structTyp.hasDecodeJSON {
		fmt.Fprintf(&g.buf, `
func (val *%s) DecodeJSON(s *decoder.Scanner) error {
	return val.decodeJSON(s)
}
`, structTyp.name)
		return nil
	}
	if structTyp.hasUnmarshalJSON {
		fmt.Fprintf(&g.buf, `
func (val *%s) DecodeJSON(s *decoder.Scanner) error {
	raw, err := s.ReadRawValue()
	if err != nil {
		return err
	}
	if len(raw) == 4 && string(raw) == "null" {
		return nil
	}
	return val.UnmarshalJSON(raw)
}
`, structTyp.name)
		return nil
	}

	fields := g.collectDecodeFields(structTyp)
	allLowerASCII := true
	for _, df := range fields {
		for i := 0; i < len(df.jsonKey); i++ {
			c := df.jsonKey[i]
			if c >= 'A' && c <= 'Z' {
				allLowerASCII = false
				break
			}
		}
		if !allLowerASCII {
			break
		}
	}

	fmt.Fprintf(&g.buf, `
func (val *%s) DecodeJSON(s *decoder.Scanner) error {
	more, err := s.ReadObjectStart()
	if err != nil || !more {
		return err
	}
	for {
		key, err := s.ReadKey()
		if err != nil {
			return err
		}
`, structTyp.name)

	if len(fields) == 0 {
		fmt.Fprint(&g.buf, `		if err := s.SkipValue(); err != nil {
			return err
		}
`)
	} else {
		if allLowerASCII {
			fmt.Fprint(&g.buf, `		folded := false
	dispatch:
`)
		}
		fmt.Fprint(&g.buf, `		switch string(key) {
`)
		for _, df := range fields {
			fmt.Fprintf(&g.buf, "		case %q:\n", df.jsonKey)
			if err := g.generateFieldDecode(&g.buf, df); err != nil {
				return fmt.Errorf("error generating DecodeJSON() for '%s': %w", flattenName(key, df.field), err)
			}
		}
		fmt.Fprint(&g.buf, `		default:
`)
		if allLowerASCII {
			fmt.Fprint(&g.buf, `			var foldBuf [64]byte
			if !folded && decoder.FoldASCII(key, &foldBuf) {
				key = foldBuf[:len(key)]
				folded = true
				goto dispatch
			}
`)
		}
		fmt.Fprint(&g.buf, `			if err := s.SkipValue(); err != nil {
				return err
			}
		}
`)
	}

	fmt.Fprint(&g.buf, `		more, err = s.ReadObjectMore()
		if err != nil {
			return err
		}
		if !more {
			return nil
		}
	}
}
`)
	return nil
}

func (g *CodeGenerator) collectDecodeFields(structTyp structType) []decodeField {
	var out []decodeField
	seen := make(map[string]struct{})

	// First pass: direct fields take precedence over promoted embedded fields.
	var embedded []structField
	for _, f := range structTyp.fields {
		if !f.Exported() {
			continue
		}
		tag, hasTag := f.tag.Lookup("json")
		if tag == "-" {
			continue
		}
		tagName := ""
		if hasTag {
			tagName = strings.Split(tag, ",")[0]
		}
		if f.Anonymous() && tagName == "" {
			if _, ok := g.customStruct(f.Type()); ok {
				embedded = append(embedded, f)
				continue
			}
		}
		if tagName == "" {
			tagName = f.Name()
		}
		seen[tagName] = struct{}{}
		out = append(out, decodeField{
			jsonKey:  tagName,
			selector: f.Name(),
			field:    f,
		})
	}

	// Second pass: promote fields from anonymous embedded structs.
	for _, emb := range embedded {
		child, _ := g.customStruct(emb.Type())
		for _, cf := range g.collectDecodeFields(child) {
			if _, exists := seen[cf.jsonKey]; exists {
				continue
			}
			seen[cf.jsonKey] = struct{}{}
			out = append(out, decodeField{
				jsonKey:  cf.jsonKey,
				selector: emb.Name() + "." + cf.selector,
				field:    cf.field,
			})
		}
	}
	return out
}

func parseDecodeNoCache(f structField) (bool, error) {
	tag, ok := f.tag.Lookup("decode")
	if !ok || tag == "" {
		return false, nil
	}
	var noCache bool
	for _, opt := range strings.Split(tag, ",") {
		switch opt {
		case "nocache":
			noCache = true
		default:
			return false, fmt.Errorf("unknown decode tag option %q", opt)
		}
	}
	return noCache, nil
}

func isStringSlice(t types.Type) bool {
	s, ok := t.Underlying().(*types.Slice)
	if !ok {
		return false
	}
	b, ok := s.Elem().Underlying().(*types.Basic)
	return ok && b.Kind() == types.String
}

func (g *CodeGenerator) generateFieldDecode(w io.Writer, df decodeField) error {
	f := df.field
	sel := "val." + df.selector
	noCache, err := parseDecodeNoCache(f)
	if err != nil {
		return err
	}
	if noCache && f.Type().String() != nullableTypeString && !isStringSlice(f.Type()) {
		return fmt.Errorf("decode:\"nocache\" is only supported on nullable.String and []string fields")
	}

	switch f.Type().String() {
	case nullableTypeString:
		method := "ReadNullableString"
		if noCache {
			method = "ReadNullableStringUncached"
		}
		fmt.Fprintf(w, "\t\t\tif err := s.%s(&%s); err != nil {\n\t\t\t\treturn err\n\t\t\t}\n", method, sel)
		return nil
	case nullableTypeInt:
		fmt.Fprintf(w, "\t\t\tif err := s.ReadNullableInt(&%s); err != nil {\n\t\t\t\treturn err\n\t\t\t}\n", sel)
		return nil
	case nullableTypeInt64:
		fmt.Fprintf(w, "\t\t\tif err := s.ReadNullableInt64(&%s); err != nil {\n\t\t\t\treturn err\n\t\t\t}\n", sel)
		return nil
	case nullableTypeFloat64:
		fmt.Fprintf(w, "\t\t\tif err := s.ReadNullableFloat64(&%s); err != nil {\n\t\t\t\treturn err\n\t\t\t}\n", sel)
		return nil
	case nullableTypeBool:
		fmt.Fprintf(w, "\t\t\tif err := s.ReadNullableBool(&%s); err != nil {\n\t\t\t\treturn err\n\t\t\t}\n", sel)
		return nil
	case nullableTypeInterface:
		fmt.Fprintf(w, "\t\t\tif err := s.ReadNullableInterface(&%s); err != nil {\n\t\t\t\treturn err\n\t\t\t}\n", sel)
		return nil
	case nullableTypeTimeMicrosUnix:
		fmt.Fprintf(w, "\t\t\tif err := s.ReadNullableTimeMicrosUnix(&%s); err != nil {\n\t\t\t\treturn err\n\t\t\t}\n", sel)
		return nil
	case nullableTypeHTTPHeader:
		fmt.Fprintf(w, "\t\t\tif err := s.ReadNullableHTTPHeader(&%s); err != nil {\n\t\t\t\treturn err\n\t\t\t}\n", sel)
		return nil
	}

	switch t := f.Type().Underlying().(type) {
	case *types.Struct:
		if _, ok := g.customStruct(f.Type()); ok {
			fmt.Fprintf(w, "\t\t\tif err := %s.DecodeJSON(s); err != nil {\n\t\t\t\treturn err\n\t\t\t}\n", sel)
			return nil
		}
		return fmt.Errorf("unhandled struct type %s", f.Type())
	case *types.Slice:
		if basic, ok := t.Elem().Underlying().(*types.Basic); ok {
			switch basic.Kind() {
			case types.String:
				method := "ReadStringSlice"
				if noCache {
					method = "ReadStringSliceUncached"
				}
				fmt.Fprintf(w, "\t\t\tif err := s.%s(&%s); err != nil {\n\t\t\t\treturn err\n\t\t\t}\n", method, sel)
				return nil
			case types.Float64:
				fmt.Fprintf(w, "\t\t\tif err := s.ReadFloat64Slice(&%s); err != nil {\n\t\t\t\treturn err\n\t\t\t}\n", sel)
				return nil
			case types.Uint64:
				fmt.Fprintf(w, "\t\t\tif err := s.ReadUint64Slice(&%s); err != nil {\n\t\t\t\treturn err\n\t\t\t}\n", sel)
				return nil
			}
		}
		if child, ok := g.customStruct(t.Elem()); ok {
			fmt.Fprintf(w, `			elemMore, err := s.ReadArrayStart()
			if err != nil {
				return err
			}
			if !elemMore {
				%s = nil
			} else {
				if cap(%s) == 0 {
					%s = make([]%s, 0, 8)
				} else {
					%s = %s[:0]
				}
				for elemMore {
					%s = append(%s, %s{})
					if err := %s[len(%s)-1].DecodeJSON(s); err != nil {
						return err
					}
					elemMore, err = s.ReadArrayMore()
					if err != nil {
						return err
					}
				}
			}
`, sel, sel, sel, child.name, sel, sel, sel, sel, child.name, sel, sel)
			return nil
		}
		return fmt.Errorf("unhandled slice element type %s", t.Elem())
	case *types.Map:
		keyBasic, ok := t.Key().Underlying().(*types.Basic)
		if !ok || keyBasic.Kind() != types.String {
			return fmt.Errorf("unhandled map key type %s", t.Key())
		}
		if types.IsInterface(t.Elem()) {
			fmt.Fprintf(w, "\t\t\tif err := s.ReadMapStringAny(&%s); err != nil {\n\t\t\t\treturn err\n\t\t\t}\n", sel)
			return nil
		}
		if child, ok := g.customStruct(t.Elem()); ok {
			fmt.Fprintf(w, `			mapMore, err := s.ReadObjectStart()
			if err != nil {
				return err
			}
			if mapMore && %s == nil {
				%s = make(map[string]%s)
			}
			for mapMore {
				mk, err := s.ReadKeyString()
				if err != nil {
					return err
				}
				var mv %s
				if err := mv.DecodeJSON(s); err != nil {
					return err
				}
				%s[mk] = mv
				mapMore, err = s.ReadObjectMore()
				if err != nil {
					return err
				}
			}
`, sel, sel, child.name, child.name, sel)
			return nil
		}
		return fmt.Errorf("unhandled map value type %s", t.Elem())
	default:
		return fmt.Errorf("unhandled field type %s", f.Type())
	}
}
