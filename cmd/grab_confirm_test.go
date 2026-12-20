package cmd

import (
	"bufio"
	"bytes"
	"strings"
	"testing"

	"github.com/intransigent-iconoclast/lamplight-cli/pkg/dao"
	"github.com/intransigent-iconoclast/lamplight-cli/pkg/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func reader(s string) *bufio.Reader { return bufio.NewReader(strings.NewReader(s)) }

func TestPromptConfirm_DefaultsToNo(t *testing.T) {
	cases := map[string]bool{
		"y\n":     true,
		"Y\n":     true,
		"yes\n":   true,
		" YES \n": true,
		"\n":      false, // bare Enter must NOT approve
		"n\n":     false,
		"no\n":    false,
		"maybe\n": false,
		"":        false, // EOF / closed stdin must NOT approve
	}
	for input, want := range cases {
		got, err := promptConfirm(reader(input), &bytes.Buffer{}, "ok?")
		require.NoError(t, err)
		assert.Equalf(t, want, got, "input %q", input)
	}
}

func TestPromptIndex_SharedReaderKeepsLaterAnswers(t *testing.T) {
	// two answers arrive in one buffered chunk — a per-call reader would lose the second
	in := reader("2\ny\n")
	idx, err := promptIndex(in, &bytes.Buffer{}, "pick", 3)
	require.NoError(t, err)
	assert.Equal(t, 2, idx)

	ok, err := promptConfirm(in, &bytes.Buffer{}, "go?")
	require.NoError(t, err)
	assert.True(t, ok, "second answer must survive on the shared reader")
}

func TestConfirmGrab_YesApprovesWithoutPrompting(t *testing.T) {
	var out bytes.Buffer
	ok, err := confirmGrab(reader(""), &out, dao.Book{Title: "A Trade of Blood"}, dao.SearchResult{Title: "rel"}, false, true, true)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Contains(t, out.String(), "Ready to download", "must still show what is being approved")
}

func TestConfirmGrab_NonInteractiveWithoutYesIsRefused(t *testing.T) {
	ok, err := confirmGrab(reader("y\n"), &bytes.Buffer{}, dao.Book{Title: "x"}, dao.SearchResult{Title: "r"}, false, false, true)
	require.Error(t, err, "a pipe/cron must never download on an implicit yes")
	assert.False(t, ok)
}

func TestConfirmGrab_InteractiveRequiresExplicitYes(t *testing.T) {
	book, rel := dao.Book{Title: "x"}, dao.SearchResult{Title: "r"}

	ok, err := confirmGrab(reader("y\n"), &bytes.Buffer{}, book, rel, true, false, true)
	require.NoError(t, err)
	assert.True(t, ok)

	for _, in := range []string{"\n", "n\n", ""} {
		ok, err = confirmGrab(reader(in), &bytes.Buffer{}, book, rel, true, false, true)
		require.NoError(t, err)
		assert.Falsef(t, ok, "input %q must not approve", in)
	}
}

func TestChooseWork_NoTerminalStopsAfterTable(t *testing.T) {
	svc := service.NewMatchService(nil)
	cands := []service.WorkCandidate{{Book: dao.Book{Title: "A Trade of Blood"}}}
	var out bytes.Buffer
	_, ok, err := chooseWork(reader("1\n"), &out, svc, "a trade of blood", cands, false, false)
	require.NoError(t, err, "piping lookup is just a lookup — not an error")
	assert.False(t, ok)
	assert.Contains(t, out.String(), "--yes")
}

func TestChooseWork_YesNeedsConfidentMatch(t *testing.T) {
	svc := service.NewMatchService(nil)
	cands := []service.WorkCandidate{{Book: dao.Book{Title: "Something Else Entirely"}}}
	_, ok, err := chooseWork(reader(""), &bytes.Buffer{}, svc, "a trade of blood", cands, false, true)
	require.Error(t, err)
	assert.False(t, ok)

	cands = []service.WorkCandidate{{Book: dao.Book{Title: "A Trade of Blood"}}}
	book, ok, err := chooseWork(reader(""), &bytes.Buffer{}, svc, "a trade of blood", cands, false, true)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "A Trade of Blood", book.Title)
}

func TestChooseWork_InteractivePickAndQuit(t *testing.T) {
	svc := service.NewMatchService(nil)
	cands := []service.WorkCandidate{{Book: dao.Book{Title: "One"}}, {Book: dao.Book{Title: "Two"}}}

	book, ok, err := chooseWork(reader("2\n"), &bytes.Buffer{}, svc, "x", cands, true, false)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "Two", book.Title)

	_, ok, err = chooseWork(reader("q\n"), &bytes.Buffer{}, svc, "x", cands, true, false)
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestChooseRelease_NoTerminalWithoutYesNeverPicks(t *testing.T) {
	ranked := []dao.SearchResult{{Title: "r1"}}
	_, ok, err := chooseRelease(reader("1\n"), &bytes.Buffer{}, ranked, false, false)
	require.NoError(t, err)
	assert.False(t, ok)
}
