// Copyright 2025 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package http

import (
	"strings"

	"golang.org/x/net/http/httpguts"
)

// NegotiateContent returns the best content to offer from a set of possible
// values, based on the preferences represented by the accept values.
//
// For example, NegotiateContent can be used on HTTP servers to find the
// best "Content-Type" to provide to HTTP user agents, based on the "Accept"
// request header. This is also known as proactive negotiation (or "server-driven"
// negotiation).
//
// NegotiateContent may be used to negotiate several fields, for example:
//
//	Response field    Request header
//	--------------    --------------
//	Content-Type      Accept
//	Content-Charset   Accept-Charset
//	Content-Encoding  Accept-Encoding
//
// Note: Accept-Language negotiation requires additional semantics not handled
// by this function, such as case-insensitive prefix matching (for example,
// "de" matching "de-DE").
//
// The accepts parameter is the appropriate request header value(s) and is
// interpreted as in RFC 9110 section 12. The offers parameter is a list of
// possible values to offer. Wildcards are supported in the accepts parameter,
// but not the offers. For example, an accept of "text/*" will match an offer
// of "text/plain", but not vice-versa. Offers containing wildcards are
// silently ignored.
//
// Notable edge cases:
//   - If no offers match, empty string is returned.
//   - If more than one offer matches with equal weight and specificity, the
//     earliest offer in the offers list is returned.
//   - If no accept values are provided, it represents a no-preference case
//     (as per RFC 9110 section 12.4.1), which causes all offers to match.
//
// To avoid excessive resource consumption, NegotiateContent considers at most
// 32 accept values and 8KB of combined accept header data.
func NegotiateContent(accepts []string, offers []string) string {
	// RFC 9110 does not define limits on headers, so we define our own to
	// bound resource use.
	const (
		maxAcceptsChars  = 8 * 1024
		maxAcceptsValues = 32
	)

	qValues := parseQualityFactors(accepts, maxAcceptsChars, maxAcceptsValues)
	if len(qValues) == 0 {
		// As per RFC 9110 section 12.4.1, no headers means no preference.
		for _, offer := range offers {
			if !strings.ContainsRune(offer, '*') {
				return offer
			}
		}
		return ""
	}

	var (
		bestOffer = ""
		bestQ     = 0.0 // accepts with q=0 are never better than "no match"
		bestWild  = 4   // wildcard level; lower is more specific; 4 = no match yet
	)

	for _, offer := range offers {
		// Wildcards in offers are not supported; silently skip them.
		if strings.ContainsRune(offer, '*') {
			continue
		}
		offerType, offerParams := parseMediaType(offer)
		if offerType == "" {
			continue
		}
		for _, acc := range qValues {
			wl, ok := matchAcceptOffer(acc, offerType, offerParams)
			if !ok {
				continue
			}
			if acc.q > 0 && (acc.q > bestQ || (acc.q == bestQ && wl < bestWild)) {
				bestQ = acc.q
				bestWild = wl
				bestOffer = offer
			}
		}
	}
	return bestOffer
}

// matchAcceptOffer reports whether acc matches the given parsed offer, and
// returns the wildcard level of the match (lower = more specific):
//
//	0: exact type/subtype with all accept parameters present in offer
//	1: exact type/subtype with no accept parameters
//	2: type/* wildcard
//	3: */* or * wildcard
func matchAcceptOffer(acc qValue, offerType string, offerParams []param) (wildcardLevel int, ok bool) {
	switch {
	case acc.typeSubtype == "*" || acc.typeSubtype == "*/*":
		wildcardLevel = 3
	case strings.HasSuffix(acc.typeSubtype, "/*"):
		accMainType := acc.typeSubtype[:len(acc.typeSubtype)-2]
		offerMainType, _, _ := strings.Cut(offerType, "/")
		if accMainType != offerMainType {
			return 0, false
		}
		wildcardLevel = 2
	default:
		if acc.typeSubtype != offerType {
			return 0, false
		}
		if len(acc.params) > 0 {
			wildcardLevel = 0
		} else {
			wildcardLevel = 1
		}
	}
	// All accept parameters must be present in the offer parameters.
	for _, ap := range acc.params {
		found := false
		for _, op := range offerParams {
			if op.name == ap.name && op.value == ap.value {
				found = true
				break
			}
		}
		if !found {
			return 0, false
		}
	}
	return wildcardLevel, true
}

// isOWS reports whether b is an optional whitespace byte,
// as defined by RFC 9110 section 5.6.3.
func isOWS(b byte) bool {
	return b == ' ' || b == '\t' // SP or HTAB.
}

func skipOWS(s string) string {
	i := 0
	for ; i < len(s); i++ {
		if !isOWS(s[i]) {
			break
		}
	}
	return s[i:]
}

// parseQuotedString parses a quoted-string per RFC 9110 §5.6.4.
// s must start with a DQUOTE. Returns the unescaped value, the remaining
// string after the closing DQUOTE, and whether parsing succeeded.
func parseQuotedString(s string) (value, rest string, ok bool) {
	if len(s) == 0 || s[0] != '"' {
		return "", s, false
	}
	s = s[1:] // consume opening DQUOTE
	var b []byte
	for len(s) > 0 {
		c := s[0]
		s = s[1:]
		switch c {
		case '"':
			return string(b), s, true
		case '\\':
			// quoted-pair: the next byte is used literally.
			if len(s) == 0 {
				return "", s, false
			}
			b = append(b, s[0])
			s = s[1:]
		default:
			b = append(b, c)
		}
	}
	return "", s, false // unterminated quoted-string
}

func indexMediaRange(s string) (i int) {
	for ; i < len(s); i++ {
		b := s[i]
		if !httpguts.IsTokenRune(rune(b)) && b != '/' {
			break
		}
	}
	return i
}

func indexParam(s string) (i int) {
	for ; i < len(s); i++ {
		b := s[i]
		if !httpguts.IsTokenRune(rune(b)) && b != '=' {
			break
		}
	}
	return i
}

// expectQualityValue parses a quality value as per RFC 9110 section 12.4.2.
// Returns -1 if the value is malformed.
func expectQualityValue(s string) (q float64, rest string) {
	switch {
	case len(s) == 0:
		return -1, ""
	case s[0] == '0':
		q = 0
	case s[0] == '1':
		q = 1
	default:
		return -1, ""
	}
	s = s[1:]
	if !strings.HasPrefix(s, ".") {
		return q, s
	}
	s = s[1:]
	i := 0
	n := 0
	d := 1
	// Only 3 fraction digits are allowed.
	for ; i < 3 && i < len(s); i++ {
		b := s[i]
		if b < '0' || b > '9' {
			break
		}
		n = n*10 + int(b) - '0'
		d *= 10
	}
	if q == 1 {
		// RFC 9110 §12.4.2: q=1 allows only '0' fractional digits (e.g. "1.000").
		if n != 0 {
			return -1, s[i:]
		}
		return 1, s[i:]
	}
	return q + float64(n)/float64(d), s[i:]
}

// param is a media-type parameter with a lowercase name and original-case value.
type param struct {
	name  string
	value string
}

// qValue holds a parsed accept entry with its normalized type, parameters, and quality factor.
type qValue struct {
	typeSubtype string  // always lowercase; e.g. "text/html", "text/*", "*"
	params      []param // non-q parameters; names are lowercase, values are as-is
	q           float64
}

// parseMediaType parses a media type string into its type/subtype and parameters.
// typeSubtype is returned in lowercase. Parameter names are lowercase; values are as-is.
// Returns empty typeSubtype if the string is malformed.
func parseMediaType(s string) (typeSubtype string, params []param) {
	i := indexMediaRange(s)
	if i == 0 {
		return "", nil
	}
	typeSubtype = strings.ToLower(s[:i])
	s = s[i:]
	for {
		s = skipOWS(s)
		if !strings.HasPrefix(s, ";") {
			break
		}
		s = skipOWS(s[1:])
		j := indexParam(s)
		if j == 0 {
			break
		}
		paramStr := s[:j]
		s = s[j:]
		eqIdx := strings.IndexByte(paramStr, '=')
		if eqIdx < 0 {
			continue // param without '='; skip
		}
		pName := strings.ToLower(paramStr[:eqIdx])
		pValue := paramStr[eqIdx+1:]
		if pValue == "" && len(s) > 0 && s[0] == '"' {
			// Quoted-string value per RFC 9110 §5.6.4.
			var ok bool
			pValue, s, ok = parseQuotedString(s)
			if !ok {
				break
			}
		}
		params = append(params, param{name: pName, value: pValue})
	}
	return typeSubtype, params
}

// parseQualityFactors parses Accept* header values into qValues.
// It stops after parsing maxCount values or consuming maxTotalLen bytes.
func parseQualityFactors(values []string, maxTotalLen, maxCount int) (vals []qValue) {
loop:
	for _, s := range values {
		maxTotalLen -= len(s)
		if maxTotalLen <= 0 {
			return vals
		}

		for {
			if len(vals) >= maxCount {
				return vals
			}

			var v qValue
			s = skipOWS(s)

			// Mandatory media-range. Empty list elements are ignored per RFC 9110 §5.6.1.2.
			i := indexMediaRange(s)
			if i == 0 {
				if len(s) > 0 && s[0] == ',' {
					// Empty list element; skip it.
					s = s[1:]
					continue
				}
				// End of value or malformed; stop parsing this header value.
				continue loop
			}
			v.typeSubtype = strings.ToLower(s[:i])
			s = s[i:]

			// Optional accept-params: non-q params are stored; "q" sets the quality factor.
			// The quality factor does not need to be last, though it SHOULD be (RFC 9110 §12.4.2).
			v.q = 1.0
			for {
				s = skipOWS(s)
				if !strings.HasPrefix(s, ";") {
					break
				}
				s = skipOWS(s[1:])
				// "q" (or "Q") introduces the quality factor (RFC 9110 §12.4.2).
				if strings.HasPrefix(s, "q=") || strings.HasPrefix(s, "Q=") {
					v.q, s = expectQualityValue(s[2:])
					if v.q < 0.0 {
						continue loop // malformed quality factor; discard entry
					}
					continue
				}
				j := indexParam(s)
				if j == 0 {
					continue loop // malformed param; discard entry
				}
				paramStr := s[:j]
				s = s[j:]
				eqIdx := strings.IndexByte(paramStr, '=')
				if eqIdx < 0 {
					continue // param without '='; skip this param
				}
				pName := strings.ToLower(paramStr[:eqIdx])
				pValue := paramStr[eqIdx+1:]
				if pValue == "" && len(s) > 0 && s[0] == '"' {
					// Quoted-string value per RFC 9110 §5.6.4.
					var ok bool
					pValue, s, ok = parseQuotedString(s)
					if !ok {
						continue loop // malformed quoted-string; discard entry
					}
				}
				v.params = append(v.params, param{name: pName, value: pValue})
			}

			vals = append(vals, v)

			s = skipOWS(s)
			if !strings.HasPrefix(s, ",") {
				continue loop
			}
			s = s[1:]
		}
	}
	return vals
}
