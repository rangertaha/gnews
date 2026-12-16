// SPDX-License-Identifier: MIT

package main

import (
	"io"

	"github.com/urfave/cli/v3"
)

// helpWidth is the column help output wraps at.
const helpWidth = 80

func init() {
	cli.HelpPrinter = func(w io.Writer, tmpl string, data any) {
		cli.HelpPrinterCustom(w, tmpl, data, map[string]any{"wrapAt": func() int { return helpWidth }})
	}
}
