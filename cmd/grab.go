package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/intransigent-iconoclast/lamplight-cli/internal/render"
	"github.com/intransigent-iconoclast/lamplight-cli/pkg/client"
	"github.com/intransigent-iconoclast/lamplight-cli/pkg/constants"
	"github.com/intransigent-iconoclast/lamplight-cli/pkg/dao"
	"github.com/intransigent-iconoclast/lamplight-cli/pkg/domain/repository"
	"github.com/intransigent-iconoclast/lamplight-cli/pkg/service"
	utils "github.com/intransigent-iconoclast/lamplight-cli/pkg/util"
	"github.com/spf13/cobra"
	"gorm.io/gorm"
)

// The steps of `lamplight lookup` after the book is chosen. Each step calls a
// service that returns plain data; only the picking and confirming here are
// CLI-specific, so a web UI can reuse the same services with its own screens.

type grabOptions struct {
	plain           bool
	interactive     bool
	yes             bool
	force           bool
	preferredFormat string
}

// grabWork searches the indexers for a chosen book, lets the user pick a
// release, confirms, and downloads it with the book's metadata attached.
func grabWork(ctx context.Context, db *gorm.DB, cmd *cobra.Command, in *bufio.Reader, work dao.Book, opts grabOptions) error {
	out := cmd.OutOrStdout()
	canon := dao.CanonicalFromBook(work)

	// --- step 2: search the indexers for that book ---
	indexerQuery := service.IndexerQueryForWork(work)
	fmt.Fprintf(out, "\nSearching your indexers for %q...\n\n", indexerQuery)
	releases, err := fetchReleases(ctx, db, indexerQuery)
	if err != nil {
		return fmt.Errorf("search: %w", err)
	}
	if len(releases) == 0 {
		fmt.Fprintln(out, "No releases found on your indexers. Try 'lamplight search' with a looser query.")
		return nil
	}
	ranked := service.RankReleasesForWork(canon, releases, opts.preferredFormat)

	// Cache now (with the book attached) so stopping here and running
	// `lamplight download <n>` later still files it under the right book.
	cacheRepo := repository.NewCacheRepository(db)
	if err := cacheRepo.AddResultsWithWorkToCache(ctx, &ranked, &canon); err != nil {
		fmt.Fprintf(out, "warning: failed to cache results: %v\n", err)
	}

	fmt.Fprintln(out, "Releases on your indexers, best match first:")
	fmt.Fprintln(out)
	render.Releases(out, ranked, render.Options{Plain: opts.plain, Width: utils.TerminalWidth()})
	chosen, ok, err := chooseRelease(in, out, ranked, opts.interactive, opts.yes)
	if err != nil {
		return err
	}
	if !ok {
		fmt.Fprintln(out, "Stopped — nothing was downloaded. 'lamplight download <n>' still works for these results.")
		return nil
	}

	// --- step 3: confirm. Nothing reaches the download client without a yes. ---
	approved, err := confirmGrab(in, out, work, chosen, opts.interactive, opts.yes, opts.plain)
	if err != nil {
		return err
	}
	if !approved {
		fmt.Fprintln(out, "Cancelled — nothing was downloaded.")
		return nil
	}

	downloadSvc := service.NewDownloadService(
		repository.NewHistoryRepository(db),
		repository.NewDownloaderRepository(db),
		&http.Client{Timeout: 20 * time.Second},
	)
	res, err := downloadSvc.Dispatch(ctx, chosen, opts.force, &canon)
	if err != nil {
		if errors.Is(err, service.ErrAlreadyInHistory) {
			return fmt.Errorf("that release is already in your history — re-run with --force to download it again")
		}
		return err
	}
	if res.HistoryWarning != nil {
		fmt.Fprintf(out, "warning: failed to record download history: %v\n", res.HistoryWarning)
	}

	fmt.Fprintf(out, "\nSent to %s. It'll be filed as: %s\n", res.ClientName, workLabel(work))
	return nil
}

// chooseWork picks the book. In a terminal the user picks from the table. With
// --yes the top match is taken, but only when it's a confident title match.
// Without a terminal and without --yes, stop after showing the table — piping
// `lamplight lookup` is just a lookup. ok=false means stop (not an error).
func chooseWork(in *bufio.Reader, out io.Writer, svc *service.MatchService, query string, candidates []service.WorkCandidate, interactive, yes bool) (dao.Book, bool, error) {
	if yes {
		best, confident, _ := svc.BestGuess(query, candidates)
		if !confident {
			return dao.Book{}, false, fmt.Errorf("no confident match for %q to take automatically — run it in a terminal and pick one", query)
		}
		fmt.Fprintf(out, "Taking #1: %s\n", workLabel(best.Book))
		return best.Book, true, nil
	}
	if !interactive {
		fmt.Fprintln(out, "Not a terminal, so stopping here. Run it in a terminal to pick a book, or add --yes to take the top match.")
		return dao.Book{}, false, nil
	}
	idx, err := promptIndex(in, out, "Pick a book to search your indexers for", len(candidates))
	if err != nil {
		return dao.Book{}, false, err
	}
	if idx == 0 {
		fmt.Fprintln(out, "Stopped.")
		return dao.Book{}, false, nil
	}
	return candidates[idx-1].Book, true, nil
}

// chooseRelease picks the release: the user picks in a terminal, --yes takes the
// top-ranked one. ok=false means stop.
func chooseRelease(in *bufio.Reader, out io.Writer, ranked []dao.SearchResult, interactive, yes bool) (dao.SearchResult, bool, error) {
	if yes {
		return ranked[0], true, nil
	}
	if !interactive {
		return dao.SearchResult{}, false, nil
	}
	idx, err := promptIndex(in, out, "Pick a release", len(ranked))
	if err != nil {
		return dao.SearchResult{}, false, err
	}
	if idx == 0 {
		return dao.SearchResult{}, false, nil
	}
	return ranked[idx-1], true, nil
}

// confirmGrab shows exactly what will be downloaded and how it will be filed,
// then asks. It defaults to NO.
//   - --yes approves without asking (explicit opt-in, for scripts).
//   - No terminal and no --yes is refused: a pipe or cron job must never start
//     a download on an implicit yes.
func confirmGrab(in *bufio.Reader, out io.Writer, work dao.Book, release dao.SearchResult, interactive, yes, plain bool) (bool, error) {
	render.Confirm(out, work, release, render.Options{Plain: plain, Width: utils.TerminalWidth()})
	if yes {
		return true, nil
	}
	if !interactive {
		return false, fmt.Errorf("refusing to download without confirmation in a non-interactive shell — re-run with --yes to approve")
	}
	return promptConfirm(in, out, "\n  Send to your download client?")
}

// fetchReleases runs an indexer search and returns the raw results, so the
// caller can rank and render them.
func fetchReleases(ctx context.Context, db *gorm.DB, query string) ([]dao.SearchResult, error) {
	repo := repository.NewIndexerRepository(db)
	torznabClient := client.NewTorznabClient(nil)
	torznabBackend := service.NewTorznabBackend(torznabClient)
	searchService := service.NewSearchService(repo, []service.SearchBackend{torznabBackend})

	req := dao.SearchRequest{Query: query, Limit: 15}
	criteria := dao.FilterCriteria{AllowedCategories: constants.BookCategories}
	return searchService.Search(ctx, req, criteria)
}

func workLabel(b dao.Book) string {
	label := b.Title
	if len(b.Authors) > 0 && b.Authors[0] != "" {
		label += " — " + b.Authors[0]
	}
	if b.Year > 0 {
		label += fmt.Sprintf(" (%d)", b.Year)
	}
	return label
}
