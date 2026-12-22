package cmd

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"golang.org/x/term"
)

// stdinIsInteractive reports whether we can prompt the user — i.e. stdin is a
// real terminal, not a pipe or file. Guards the guided flow so it never blocks
// when scripted.
func stdinIsInteractive() bool {
	return term.IsTerminal(int(os.Stdin.Fd()))
}

// promptIndex asks the user to choose 1..max (or blank/q to cancel) and returns
// the chosen 1-based index, or 0 to cancel. It re-prompts on invalid input.
// Callers share one *bufio.Reader across prompts so buffered input isn't lost
// between questions.
func promptIndex(in *bufio.Reader, out io.Writer, label string, max int) (int, error) {
	for {
		fmt.Fprintf(out, "%s [1-%d, or q to cancel]: ", label, max)
		line, err := in.ReadString('\n')
		if err != nil && line == "" {
			// EOF with no input — treat as cancel rather than erroring.
			if err == io.EOF {
				return 0, nil
			}
			return 0, err
		}
		s := strings.TrimSpace(line)
		if s == "" || strings.EqualFold(s, "q") {
			return 0, nil
		}
		n, convErr := strconv.Atoi(s)
		if convErr != nil || n < 1 || n > max {
			fmt.Fprintf(out, "  please enter a number between 1 and %d\n", max)
			continue
		}
		return n, nil
	}
}

// promptConfirm asks a yes/no question and defaults to NO: only an explicit
// "y"/"yes" returns true. Blank input, anything else, or EOF returns false, so
// an accidental Enter or a closed stdin never approves an action.
func promptConfirm(in *bufio.Reader, out io.Writer, question string) (bool, error) {
	fmt.Fprintf(out, "%s [y/N]: ", question)
	line, err := in.ReadString('\n')
	if err != nil && line == "" {
		if err == io.EOF {
			return false, nil
		}
		return false, err
	}
	s := strings.ToLower(strings.TrimSpace(line))
	return s == "y" || s == "yes", nil
}
