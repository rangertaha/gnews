// SPDX-License-Identifier: MIT

package newspaper

import (
	"unicode/utf8"

	"golang.org/x/net/html/charset"
)

// toUTF8 converts an HTML page to UTF-8 using the encoding it declares (a byte
// order mark or <meta charset>), or windows-1252 when it declares none.
//
// Pages whose Content-Type header names a charset arrive here already
// converted, and so does valid UTF-8, which is returned unchanged: many pages
// that declare a legacy charset are in fact UTF-8, so the bytes take priority
// over the declaration.
func toUTF8(html string) string {
	if utf8.ValidString(html) {
		return html
	}
	enc, _, _ := charset.DetermineEncoding([]byte(html), "text/html")
	out, err := enc.NewDecoder().String(html)
	if err != nil {
		return html
	}
	return out
}
