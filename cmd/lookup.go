package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/intransigent-iconoclast/lamplight-cli/internal/render"
	"github.com/intransigent-iconoclast/lamplight-cli/pkg/client"
	"github.com/intransigent-iconoclast/lamplight-cli/pkg/dao"
	"github.com/intransigent-iconoclast/lamplight-cli/pkg/domain/repository"
	"github.com/intransigent-iconoclast/lamplight-cli/pkg/service"
	utils "github.com/intransigent-iconoclast/lamplight-cli/pkg/util"
	"github.com/spf13/cobra"
	"gorm.io/gorm"
)

// lookupCmd is the lookup-first way to grab a book: find it on OpenLibrary,
// then search your indexers for exactly that book, then download it with the
// book's real metadata attached so organize names it correctly.
//
// `lamplight search` is still the raw indexer search; lookup is the guided path.
var lookupCmd = &cobra.Command{
	Use:   "lookup <title or author>",
	Short: "find a book on OpenLibrary, then search your indexers for it and download it.",
	Long: `find a book on OpenLibrary, then search your indexers for that exact book.

  lamplight lookup "project hail mary"
  lamplight lookup "becky chambers"            # an author works too
  lamplight lookup "dune" --type m4b           # prefer audiobook releases
  lamplight lookup "dune" --json               # just the OpenLibrary matches, as JSON

you'll go through three steps, and can press q at any of them to stop:

  1. pick the book from the OpenLibrary matches (✓ = you already have it)
  2. pick a release from your indexers, ranked for that book
  3. confirm — nothing is sent to your download client until you say yes

the download remembers which book it is, so 'lamplight organize' names the files
from the book's real title and author instead of whatever the release is called.
if you stop at step 2, 'lamplight download <n>' still works and keeps that link.`,
	Args: cobra.ArbitraryArgs,
	RunE: runLookup,
}

func runLookup(cmd *cobra.Command, args []string) error {
	// From here on, errors are runtime problems (network, no match, refusal) —
	// not misuse — so don't bury them under the full flag list.
	cmd.SilenceUsage = true

	ctx := cmd.Context()
	out := cmd.OutOrStdout()
	in := bufio.NewReader(cmd.InOrStdin())

	query := strings.TrimSpace(strings.Join(args, " "))
	if query == "" {
		return fmt.Errorf(`tell me what to look up — a title or an author, e.g. lamplight lookup "project hail mary"`)
	}

	limit, _ := cmd.Flags().GetInt("limit")
	yes, _ := cmd.Flags().GetBool("yes")
	force, _ := cmd.Flags().GetBool("force")
	preferredFormat, _ := cmd.Flags().GetString("type")
	plain, _ := cmd.Flags().GetBool("plain")
	asJSON, _ := cmd.Flags().GetBool("json")
	interactive := stdinIsInteractive()

	db, err := utils.Open("lamplight-cli", false)
	if err != nil {
		return fmt.Errorf("open db: %w", err)
	}

	// --- step 1: find the book on OpenLibrary ---
	owned, err := buildOwnedIndex(ctx, db)
	if err != nil {
		return err
	}
	matchSvc := service.NewMatchService(client.NewOpenLibraryClient(nil))
	candidates, err := matchSvc.Candidates(ctx, query)
	if err != nil {
		return err
	}
	if len(candidates) == 0 {
		fmt.Fprintf(out, "No matches on OpenLibrary for %q.\n", query)
		return nil
	}
	if limit > 0 && len(candidates) > limit {
		candidates = candidates[:limit]
	}
	books := make([]dao.Book, len(candidates))
	for i, c := range candidates {
		books[i] = c.Book
		books[i].OwnedFormats = owned.OwnedKinds(c.Book.Title)
		books[i].Owned = len(books[i].OwnedFormats) > 0
	}

	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(books)
	}

	fmt.Fprintf(out, "OpenLibrary matches for %q:\n\n", query)
	render.Books(out, books, render.Options{Plain: plain, Width: utils.TerminalWidth()})

	work, ok, err := chooseWork(in, out, matchSvc, query, candidates, interactive, yes)
	if err != nil || !ok {
		return err
	}
	return grabWork(ctx, db, cmd, in, work, grabOptions{
		plain:           plain,
		interactive:     interactive,
		yes:             yes,
		force:           force,
		preferredFormat: preferredFormat,
	})
}

// buildOwnedIndex loads download history into an ownership matcher, so the
// OpenLibrary table can mark books you already have.
func buildOwnedIndex(ctx context.Context, db *gorm.DB) (*service.HistoryOwnedIndex, error) {
	entries, err := repository.NewHistoryRepository(db).FindAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("load history: %w", err)
	}
	// The file path rides along with the title: its extension (.m4b, .epub)
	// is the clearest signal of which format you have.
	titles := make([]string, len(entries))
	for i, e := range entries {
		titles[i] = strings.TrimSpace(e.Title + " " + e.FilePath)
	}
	return service.NewHistoryOwnedIndex(titles), nil
}

func init() {
	rootCmd.AddCommand(lookupCmd)

	lookupCmd.Flags().IntP("limit", "l", 10, "how many OpenLibrary matches to show.")
	lookupCmd.Flags().StringP("type", "t", "", "prefer releases of this format: epub, m4b, pdf, mobi, audiobook, ...")
	lookupCmd.Flags().BoolP("yes", "y", false, "no prompts: take the top book and release and download it (needs a confident title match).")
	lookupCmd.Flags().BoolP("force", "f", false, "download even if it's already in your history.")
	lookupCmd.Flags().Bool("plain", false, "plain output — no color.")
	lookupCmd.Flags().Bool("json", false, "print the OpenLibrary matches as JSON and stop (no indexer search).")
}
