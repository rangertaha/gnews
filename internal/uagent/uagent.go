// SPDX-License-Identifier: MIT

// Package uagent holds browser User-Agent strings, taken from the
// BROWSERS list of github.com/rangertaha/uagent (src/uagent/uastrings.py,
// MIT licence), one per line in browsers.txt.
package uagent

import (
	_ "embed"
	"strings"
	"sync"
)

//go:embed browsers.txt
var browsers string

// Browsers returns the browser User-Agent strings.
var Browsers = sync.OnceValue(func() []string {
	return strings.Split(strings.TrimSpace(browsers), "\n")
})
