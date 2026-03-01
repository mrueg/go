// Copyright 2025 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package http

import (
	"fmt"
	"strings"
	"testing"
)

func TestNegotiateContent(t *testing.T) {
	for _, tt := range []struct {
		accept string
		offers []string
		expect string
	}{
		// Encodings.
		{"", []string{"identity", "gzip"}, "identity"},
		{"*", []string{"identity", "gzip"}, "identity"},
		{"*/*", []string{"identity", "gzip"}, "identity"},
		{"*;q=0", []string{"identity", "gzip"}, ""},
		{"gzip", []string{"identity", "gzip"}, "gzip"},
		{"gzip;q=1.0, identity; q=0.5, *;q=0", []string{"identity", "gzip"}, "gzip"},

		// Content types.
		{"text/html, */*;q=0", []string{"x/y"}, ""},
		{"text/html, */*", []string{"x/y"}, "x/y"},
		{"text/html, image/png", []string{"text/html", "image/png"}, "text/html"},
		{"text/html, image/png", []string{"image/png", "text/html"}, "image/png"},
		{"text/html, image/png; q=0.5", []string{"image/png"}, "image/png"},
		{"text/html, image/png; q=0.5", []string{"text/html"}, "text/html"},
		{"text/html, image/png; q=0.5", []string{"foo/bar"}, ""},
		{"text/html, image/png; q=0.5", []string{"image/png", "text/html"}, "text/html"},
		{"text/html, image/png; q=0.5", []string{"text/html", "image/png"}, "text/html"},
		{"text/html;q=0.5, image/png", []string{"image/png"}, "image/png"},
		{"text/html;q=0.5, image/png", []string{"text/html"}, "text/html"},
		{"text/html;q=0.5, image/png", []string{"image/png", "text/html"}, "image/png"},
		{"text/html;q=0.5, image/png", []string{"text/html", "image/png"}, "image/png"},
		{"image/png, image/*;q=0.5", []string{"image/jpg", "image/png"}, "image/png"},
		{"image/png, image/*;q=0.5", []string{"image/jpg"}, "image/jpg"},
		{"image/png, image/*;q=0.5", []string{"image/jpg", "image/gif"}, "image/jpg"},
		{"image/png, image/*", []string{"image/jpg", "image/gif"}, "image/jpg"},
		{"image/png, image/*", []string{"image/gif", "image/jpg"}, "image/gif"},
		{"image/png, image/*", []string{"image/gif", "image/png"}, "image/png"},
		{"image/png, image/*", []string{"image/png", "image/gif"}, "image/png"},
		{"text/plain; q=0.5, text/html, text/x-dvi; q=0.8, text/x-c", []string{"text/plain", "text/html", "text/x-dvi", "text/x-c"}, "text/html"},
		{"text/plain;q=0.5,text/html,text/x-dvi;q=0.8,text/x-c", []string{"text/plain", "text/html", "text/x-dvi", "text/x-c"}, "text/html"}, // No space.
		{"text/plain; q=0.5, text/html, text/x-dvi; q=0.8, text/x-c", []string{"text/plain", "text/x-dvi", "text/x-c"}, "text/x-c"},
		{"text/plain; q=0.5, text/html, text/x-dvi; q=0.8, text/x-c", []string{"text/plain", "text/x-dvi"}, "text/x-dvi"},
		{"text/plain; q=0.5, text/html, text/x-dvi; q=0.8, text/x-c", []string{"text/plain"}, "text/plain"},
		{"text/*;q=0.3, text/html;q=0.7, text/html;level=1, text/html;level=2;q=0.4, */*;q=0.5", []string{"text/html;level=3", "text/html;level=2", "image/jpeg", "text/plain", "text/html", "text/html;level=1"}, "text/html;level=1"},
		{"text/*;q=0.3, text/html;q=0.7, text/html; level=1, text/html ; level=2;q=0.4, */*;q=0.5", []string{"text/html;level=3", "text/html;level=2", "image/jpeg", "text/plain", "text/html", "text/html;level=1"}, "text/html;level=1"}, // With spaces in params.
		{"text/*;q=0.3, text/html;q=0.7, text/html; level=1, text/html;level=2;q=0.4, */*;q=0.5", []string{"text/html;level=different"}, "text/html;level=different"},
		{"text/*;q=0.3, text/html;q=0.7, text/html; level=1, text/html;q=0.4;level=2, */*;q=0.5", []string{"text/html;level=different"}, "text/html;level=different"}, // qvalue being not the last param.
		{"text/html;q=0.8;charset=UTF-8", []string{"text/html"}, ""},
		{"text/html;q=0.8;charset=UTF-8", []string{"text/html;charset=UTF-8"}, "text/html;charset=UTF-8"},
		{"text/plain; q=0.001, text/html;q=0.002", []string{"text/plain", "text/html"}, "text/html"}, // 3 fraction digits.
		{"text/plain; q=0.1, text/html;Q=0.2", []string{"text/plain", "text/html"}, "text/html"},     // case insensitive quality value.
		{"text/plain; q=1.0, text/html; q=1.123", []string{"text/plain", "text/html"}, "text/plain"}, // q=1.123 is malformed per RFC 9110 §12.4.2; entry discarded.

		// Charsets.
		{"iso-8859-5, unicode-1-1;q=0.8", []string{"unicode-1-1"}, "unicode-1-1"},

		// Languages.
		{"da, en-gb;q=0.8, en;q=0.7", []string{"en-gb", "en"}, "en-gb"},
		{"da, en-gb;q=0.8, en;q=0.9", []string{"en-gb", "en"}, "en"},
		{"da, en-gb;q=0.8, EN;q=0.9", []string{"en-gb", "en"}, "en"},          // Case-insensitive: EN matches en (q=0.9 > 0.8).

		// Ranges.
		{"bytes", []string{"bytes", "none"}, "bytes"},

		// Invalid accept values.
		{"text/plain; q=0.0001", []string{"text/plain", "text/html"}, ""},

		// Offers containing wildcards are silently ignored.
		{"text/plain, text/html", []string{"text/*", "text/html"}, "text/html"},
		{"text/plain, text/*", []string{"text/*", "text/html"}, "text/html"}, // text/* offer skipped.

		// Sanitizing large inputs; we expect text/html to be ignored due to too large entry
		// before it.
		{string(make([]byte, 9*1024)) + ", text/html", []string{"default", "text/html"}, "default"},

		// Case-insensitive type/subtype and parameter name matching (RFC 9110 §8.3.1, §5.6.6).
		{"TEXT/HTML", []string{"text/html"}, "text/html"},
		{"text/HTML", []string{"text/html"}, "text/html"},
		{"IMAGE/*", []string{"image/png"}, "image/png"},
		{"text/html;CHARSET=UTF-8", []string{"text/html;charset=UTF-8"}, "text/html;charset=UTF-8"},

		// Subset parameter matching: accept params must be a subset of offer params.
		{"text/html;charset=utf-8", []string{"text/html;format=flowed;charset=utf-8"}, "text/html;format=flowed;charset=utf-8"},
		{"text/html;charset=utf-8", []string{"text/html"}, ""},                    // missing param in offer.
		{"text/html;charset=utf-8", []string{"text/html;charset=iso-8859-1"}, ""}, // wrong param value.

		// Empty list elements are ignored per RFC 9110 §5.6.1.2.
		{"text/html, , image/png", []string{"image/png", "text/html"}, "image/png"},
		{"text/html,, image/png", []string{"image/png", "text/html"}, "image/png"},
		{", text/html", []string{"text/html"}, "text/html"},
		{"text/html, ", []string{"text/html"}, "text/html"},

		// Quoted-string parameter values per RFC 9110 §5.6.4.
		{`text/html;charset="UTF-8"`, []string{"text/html;charset=UTF-8"}, "text/html;charset=UTF-8"},
		{`text/html;charset="UTF-8"`, []string{"text/html"}, ""},
		{"text/html;charset=UTF-8", []string{`text/html;charset="UTF-8"`}, `text/html;charset="UTF-8"`},
		// Quoted-string with backslash-escaped character inside.
		{`text/html;boundary="a\"b"`, []string{`text/html;boundary=a"b`}, ""},         // offer value contains unquoted DQUOTE (not a valid token); no match
		{`text/html;boundary="a\"b"`, []string{`text/html;boundary="a\"b"`}, `text/html;boundary="a\"b"`}, // offer also quoted; values match after unquoting
	} {
		t.Run(fmt.Sprintf("Negotiate(%q, %q)=%q", trimString(tt.accept, 32), tt.offers, tt.expect), func(t *testing.T) {
			actual := NegotiateContent([]string{tt.accept}, tt.offers)
			if actual != tt.expect {
				t.Errorf("want %q, got %q", tt.expect, actual)
			}
		})

		// Test the same, but in a form of multiple values.
		t.Run(fmt.Sprintf("(slice) Negotiate(%q, %q)=%q", trimString(tt.accept, 32), tt.offers, tt.expect), func(t *testing.T) {
			actual := NegotiateContent(strings.Split(tt.accept, ","), tt.offers)
			if actual != tt.expect {
				t.Errorf("want %q, got %q", tt.expect, actual)
			}
		})
	}
}

func trimString(s string, max int) string {
	if len(s) > max {
		return fmt.Sprintf("%s...", s[:max])
	}
	return s
}

// TestNegotiateContentCountLimit verifies that the 32-entry accept value limit
// is enforced: accept values beyond the limit are not considered.
func TestNegotiateContentCountLimit(t *testing.T) {
	// Build an accept header with 32 "text/x-dummy" entries followed by "text/plain".
	accept := strings.Repeat("text/x-dummy, ", 32) + "text/plain"
	got := NegotiateContent([]string{accept}, []string{"text/plain", "text/x-dummy"})
	if got != "text/x-dummy" {
		t.Errorf("NegotiateContent with 33 entries: got %q, want %q", got, "text/x-dummy")
	}
}

/*
	export bench=v1 && go test \
		-run '^$' -bench '^BenchmarkNegotiate' \
		-benchmem -benchtime 5s -count 6 -cpu 2 -timeout 999m \
		| tee ${bench}.txt
*/
func BenchmarkNegotiateContent(b *testing.B) {
	accept := []string{"text/*;q=0.3, text/html;q=0.7, text/html;level=1, text/html;level=2;q=0.4, */*;q=0.5"}
	offers := []string{"text/html;level=3", "text/html;level=2", "image/jpeg", "text/plain", "text/html", "text/html;level=1"}
	for i := 0; i < b.N; i++ {
		_ = NegotiateContent(accept, offers)
	}
}
