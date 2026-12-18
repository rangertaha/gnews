// SPDX-License-Identifier: MIT

// Command newspaper downloads news articles and extracts their title, authors,
// date, text, images, keywords and summary. It accepts the same options as
// newspaper4k's `python -m newspaper`, and adds subcommands for crawling sites,
// searching Google News, topic modeling and more. See docs/cli.md.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/rangertaha/gnews/internal/paths"

	"github.com/urfave/cli/v3"
)

// Exit codes.
const (
	exitOK      = 0
	exitRuntime = 1 // network, parse, or I/O failure
	exitUsage   = 2 // bad flags or arguments
)

func main() {
	// SIGTERM is how systemd, Docker and Kubernetes ask a process to stop.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args, os.Stdin, os.Stdout, os.Stderr))
}

// run executes the CLI and returns its exit code. It never calls os.Exit, so
// tests can drive it in-process.
func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	for _, d := range paths.Migrate() {
		_, _ = fmt.Fprintf(stderr, "gnews: moved %s\n", d)
	}
	app := newApp()
	app.Reader, app.Writer, app.ErrWriter = stdin, stdout, stderr
	err := app.Run(ctx, args)
	if err == nil {
		return exitOK
	}
	var ue usageError
	if errors.As(err, &ue) {
		_, _ = fmt.Fprintf(stderr, "newspaper: %s\n", clean(ue.err.Error()))
		return exitUsage
	}
	var ec cli.ExitCoder
	if errors.As(err, &ec) {
		if msg := ec.Error(); msg != "" {
			_, _ = fmt.Fprintf(stderr, "newspaper: %s\n", clean(msg))
		}
		return ec.ExitCode()
	}
	_, _ = fmt.Fprintf(stderr, "newspaper: %s\n", clean(err.Error()))
	return exitRuntime
}

// clean drops the "newspaper: " prefixes that library errors carry, since the
// CLI prefixes every message itself.
func clean(msg string) string {
	return strings.ReplaceAll(msg, "newspaper: ", "")
}

// usageError marks a mistake in how the command was invoked.
type usageError struct{ err error }

func (u usageError) Error() string { return u.err.Error() }
func (u usageError) Unwrap() error { return u.err }

func usagef(format string, a ...any) error { return usageError{fmt.Errorf(format, a...)} }

func onUsageError(_ context.Context, _ *cli.Command, err error, _ bool) error {
	return usageError{err}
}

// failed is returned when some inputs could not be processed; the details were
// already printed.
var errSomeFailed = cli.Exit("", exitRuntime)
