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
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/elastic/apm-data/model/modelpb"
)

var matchInputs = []string{
	"", " ", "a", "z", "A", "Z", "0", "9", "_", "-", "*", `"`, "/", "@", "[", "`", "{", ":",
	"abc", "aBc 0_9-", "a*b", `a"b`, "a\nb", "a\tb", "a.b", "é", "aé", "日本語", "a\x00b",
	"\xff", "a\xffb", "\xc3", "a/b", "a/", "/b", "a/b/c", "a/b_C9", "a/b-c", "a/é", "A/b",
	"0/_", "postgresql", "mysql/testdb", "http://localhost:8080", "a//b", "a/b ", " a/b",
	strings.Repeat("a", 2000), strings.Repeat("a", 2000) + "*",
}

func TestMatchPattern(t *testing.T) {
	for name, tc := range map[string]struct {
		pattern string
		match   func(string) bool
	}{
		"patternAlphaNumericExt": {patternAlphaNumericExt, matchpatternAlphaNumericExt},
		"patternNoAsteriskQuote": {patternNoAsteriskQuote, matchpatternNoAsteriskQuote},
	} {
		t.Run(name, func(t *testing.T) {
			re := regexp.MustCompile(tc.pattern)
			for _, s := range matchInputs {
				assert.Equal(t, re.MatchString(s), tc.match(s), "%q", s)
			}
		})
	}
}

func FuzzMatchPattern(f *testing.F) {
	alphaNumericExt := regexp.MustCompile(patternAlphaNumericExt)
	noAsteriskQuote := regexp.MustCompile(patternNoAsteriskQuote)
	for _, s := range matchInputs {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		assert.Equal(t, alphaNumericExt.MatchString(s), matchpatternAlphaNumericExt(s))
		assert.Equal(t, noAsteriskQuote.MatchString(s), matchpatternNoAsteriskQuote(s))
	})
}

func TestTargetFromDestinationResource(t *testing.T) {
	// the expression that used to be evaluated for every destination resource
	re := regexp.MustCompile(`^([a-z0-9]+)(?:/(\w+))?$`)
	for _, res := range matchInputs {
		expected := &modelpb.ServiceTarget{Name: res}
		if submatch := re.FindStringSubmatch(res); len(submatch) == 3 {
			expected = &modelpb.ServiceTarget{Type: submatch[1], Name: submatch[2]}
		}
		assert.Equal(t, expected, targetFromDestinationResource(res), "%q", res)
	}
}
