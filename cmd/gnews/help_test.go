// SPDX-License-Identifier: MIT

package main

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/urfave/cli/v3"
)

// Every command's help fits in 80 columns.
func TestHelpFitsWidth(t *testing.T) {
	var walk func(path []string, cmd *cli.Command)
	walk = func(path []string, cmd *cli.Command) {
		r := runCLI(t, "", append(append([]string{}, path...), "--help")...)
		if r.code != 0 {
			t.Errorf("%v --help: exit %d %s", path, r.code, r.stderr)
		}
		for _, line := range strings.Split(r.stdout, "\n") {
			if n := utf8.RuneCountInString(line); n > helpWidth {
				t.Errorf("gnews %s --help: %d columns: %q", strings.Join(path, " "), n, line)
			}
		}
		for _, sub := range cmd.Commands {
			if !sub.Hidden && sub.Name != "help" {
				walk(append(append([]string{}, path...), sub.Name), sub)
			}
		}
	}
	walk(nil, newApp())
}
