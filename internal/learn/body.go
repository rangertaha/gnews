// SPDX-License-Identifier: MIT

package learn

import (
	_ "embed"
	"sync"
)

// body.model is trained by tools/trainbody from labelled pages
// (ScrapingHub's benchmark, scored Dragnet pages, e2e/compare's fixtures).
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
