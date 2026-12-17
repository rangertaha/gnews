// SPDX-License-Identifier: MIT

package learn

import (
	_ "embed"
	"sync"
)

// body.model was trained by tools/trainbody from labelled pages
// (ScrapingHub's benchmark, scored Dragnet pages, e2e/compare's fixtures),
// then retrained by the service over a live crawl of 14,344 news sites
// from pages it labelled itself. A retrained model ships only when
// tools/evalbody scores it at least as high as the one it replaces on
// pages neither saw.
//
//go:embed body.model
var bodyModel []byte

var (
	bodyOnce sync.Once
	body     *Model
)

// BodyModel returns the shipped body model, which scores how likely a
// block of a page is article text.
func BodyModel() *Model {
	bodyOnce.Do(func() {
		body = NewModel()
		if err := body.UnmarshalBinary(bodyModel); err != nil {
			panic("learn: the embedded body model is broken: " + err.Error())
		}
	})
	return body
}
