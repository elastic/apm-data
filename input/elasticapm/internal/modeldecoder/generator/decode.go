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
	"path/filepath"
	"strings"
)

const (
	decodeMethod  = "DecodeJSON"
	generatedFile = "model_generated.go"
	nullablePkg   = "github.com/elastic/apm-data/input/elasticapm/internal/modeldecoder/nullable"
)

// decodeField describes a struct field decoded from a JSON object member,
// which may be a field promoted from an embedded struct.
type decodeField struct {
	structField
	// selector holds the Go selector expression for the field.
	selector string
}

// generateDecode creates a `DecodeJSON` method for the struct, decoding it
// from the next JSON value of a jsontext.Decoder; and a `decodeJSONField`
// method decoding the value of a single named object member.
//
// Decoded strings are interned in a decoder.StringCache, except for fields
// tagged with `intern:"false"`, which is meant for values that are not
// expected to be repeated, such as the ID of an event.
//
// Member names are matched like encoding/json does: by exact match, falling
// back to a case-insensitive match. Unknown members are skipped, and a null
// value leaves the target untouched.
//
// No method is generated for types with a hand written DecodeJSON method.
func (g *CodeGenerator) generateDecode(structTyp structType) error {
	if g.hasCustomDecode(structTyp) {
		return nil
	}
	fields, err := g.decodeFields(structTyp, "val.")
	if err != nil {
		return err
	}
	fmt.Fprintf(&g.buf, `
func (val *%[1]s) DecodeJSON(dec *jsontext.Decoder, strs *decoder.StringCache) error {
	if ok, err := decoder.ReadObjectStart(dec); !ok {
		return err
	}
	for {
		name, err := dec.ReadToken()
		if err != nil {
			return err
		}
		if name.Kind() == '}' {
			return nil
		}
		if err := val.decodeJSONField(dec, strs, name.String()); err != nil {
			return err
		}
	}
}

func (val *%[1]s) decodeJSONField(dec *jsontext.Decoder, strs *decoder.StringCache, name string) error {
	switch name {
`, structTyp.name)
	seen := make(map[string]struct{})
	for _, f := range fields {
		name := jsonName(f.structField)
		if _, ok := seen[name]; ok {
			return fmt.Errorf("duplicate JSON name '%s' in %s", name, structTyp.name)
		}
		seen[name] = struct{}{}
		fmt.Fprintf(&g.buf, "case %q:\n", name)
		if err := g.generateDecodeField(f); err != nil {
			return fmt.Errorf("error generating DecodeJSON() for '%s.%s': %w", structTyp.name, f.Name(), err)
		}
	}
	fmt.Fprint(&g.buf, `
	}
	if lower := strings.ToLower(name); lower != name {
		return val.decodeJSONField(dec, strs, lower)
	}
	return dec.SkipValue()
}
`[1:])
	return nil
}

// decodeFields returns the fields of structTyp which are decoded from JSON,
// including the fields promoted from embedded structs.
func (g *CodeGenerator) decodeFields(structTyp structType, selector string) ([]decodeField, error) {
	var fields []decodeField
	for _, f := range structTyp.fields {
		if _, hasTag := f.tag.Lookup("json"); f.Embedded() && !hasTag {
			embedded, ok := g.customStruct(f.Type())
			if !ok {
				return nil, fmt.Errorf("unhandled embedded type %s in %s", f.Type(), structTyp.name)
			}
			promoted, err := g.decodeFields(embedded, selector+f.Name()+".")
			if err != nil {
				return nil, err
			}
			fields = append(fields, promoted...)
			continue
		}
		if !f.Exported() || parseTag(f.tag, "json") == nil {
			// unexported field, or `json:"-"`
			continue
		}
		fields = append(fields, decodeField{structField: f, selector: selector + f.Name()})
	}
	return fields, nil
}

func (g *CodeGenerator) generateDecodeField(f decodeField) error {
	// strs is the decoder.StringCache that strings are interned in.
	strs := "strs"
	if f.tag.Get("intern") == "false" {
		strs = "nil"
	}
	// elemDecode returns the method call for decoding into a value of
	// the given type, if it is a nullable type or a custom struct.
	elemDecode := func(typ types.Type) (string, bool) {
		if named, ok := typ.(*types.Named); ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == nullablePkg {
			switch named.Obj().Name() {
			case "String", "Interface", "HTTPHeader":
				// types holding strings
				return decodeMethod + "(dec, " + strs + ")", true
			}
			return "UnmarshalJSONFrom(dec)", true
		}
		if _, ok := g.customStruct(typ); ok {
			return decodeMethod + "(dec, " + strs + ")", true
		}
		return "", false
	}
	if method, ok := elemDecode(f.Type()); ok {
		fmt.Fprintf(&g.buf, "return %s.%s\n", f.selector, method)
		return nil
	}
	switch typ := f.Type().Underlying().(type) {
	case *types.Slice:
		if method, ok := elemDecode(typ.Elem()); ok {
			elem := types.TypeString(typ.Elem(), g.qualifier)
			fmt.Fprintf(&g.buf, `
if ok, err := decoder.ReadArrayStart(dec); !ok {
	if err == nil {
		%[1]s = nil
	}
	return err
}
if %[1]s = %[1]s[:0]; %[1]s == nil {
	%[1]s = []%[2]s{}
}
for dec.PeekKind() != ']' {
	%[1]s = append(%[1]s, %[2]s{})
	if err := %[1]s[len(%[1]s)-1].%[3]s; err != nil {
		return err
	}
}
return decoder.ReadEnd(dec)
`[1:], f.selector, elem, method)
			return nil
		}
		if basic, ok := typ.Elem().(*types.Basic); ok {
			switch basic.Kind() {
			case types.String:
				fmt.Fprintf(&g.buf, "return decoder.ReadStringSlice(dec, %s, &%s)\n", strs, f.selector)
				return nil
			case types.Float64:
				fmt.Fprintf(&g.buf, "return decoder.ReadFloat64Slice(dec, &%s)\n", f.selector)
				return nil
			case types.Uint64:
				fmt.Fprintf(&g.buf, "return decoder.ReadUint64Slice(dec, &%s)\n", f.selector)
				return nil
			}
		}
	case *types.Map:
		if basic, ok := typ.Key().(*types.Basic); !ok || basic.Kind() != types.String {
			break
		}
		if method, ok := elemDecode(typ.Elem()); ok {
			elem := types.TypeString(typ.Elem(), g.qualifier)
			fmt.Fprintf(&g.buf, `
if ok, err := decoder.ReadObjectStart(dec); !ok {
	if err == nil {
		%[1]s = nil
	}
	return err
}
if %[1]s == nil {
	%[1]s = make(map[string]%[2]s)
}
for {
	key, ok, err := decoder.ReadName(dec, %[4]s)
	if !ok {
		return err
	}
	var elem %[2]s
	if err := elem.%[3]s; err != nil {
		return err
	}
	%[1]s[key] = elem
}
`[1:], f.selector, elem, method, strs)
			return nil
		}
		switch elem := typ.Elem().(type) {
		case *types.Basic:
			if elem.Kind() == types.Float64 {
				fmt.Fprintf(&g.buf, "return decoder.ReadFloat64Map(dec, %s, &%s)\n", strs, f.selector)
				return nil
			}
		case *types.Interface, *types.Alias:
			if types.Unalias(elem).Underlying().(*types.Interface).Empty() {
				fmt.Fprintf(&g.buf, "return decoder.ReadMap(dec, %s, &%s)\n", strs, f.selector)
				return nil
			}
		}
	}
	return fmt.Errorf("unhandled type %s", f.Type())
}

// qualifier returns the name used for referring to pkg in generated code;
// types of the package being generated are unqualified.
func (g *CodeGenerator) qualifier(pkg *types.Package) string {
	if pkg.Name() == g.parsed.pkgName {
		return ""
	}
	return pkg.Name()
}

// hasCustomDecode returns true if a DecodeJSON method
// is implemented for the type in a file that is not generated.
func (g *CodeGenerator) hasCustomDecode(structTyp structType) bool {
	for _, f := range g.parsed.customDecoders {
		if f == structTyp.name {
			return true
		}
	}
	return false
}

// isGeneratedFile returns true if the file is written by the code generator.
func isGeneratedFile(filename string) bool {
	return strings.EqualFold(filepath.Base(filename), generatedFile)
}
