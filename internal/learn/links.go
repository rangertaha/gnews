// SPDX-License-Identifier: MIT

package learn

import _ "embed"

// links.model is the general link model (GeneralLinkFeatures only, so
// nothing about any one site) learned by the service over a crawl of
// thousands of sites and checked before it ships: a service with no link
// model of its own starts from it. Empty until one has been trained.
//
//go:embed links.model
var linksModel []byte

// ShippedLinkModel returns a copy of the shipped general link model, or an
// untrained model when none ships.
func ShippedLinkModel() *Model {
	m := NewModel()
	if len(linksModel) > 0 && m.UnmarshalBinary(linksModel) != nil {
		return NewModel()
	}
	return m
}

// ShipsLinkModel reports whether a trained link model is embedded.
func ShipsLinkModel() bool { return len(linksModel) > 0 }
