package service

import (
	"cmp"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	utils "github.com/intransigent-iconoclast/lamplight-cli/pkg/util"
)

// identity says which book files are named after, and whether that is known. A chosen
// book always gives the title. Only an author it lacks comes from the files' tags.
func identity(files []string, chosen *utils.BookMetadata) (*utils.BookMetadata, bool) {
	if chosen != nil && utils.IsComplete(chosen) {
		return chosen, true
	}
	tags := bestMetadata(files)
	if chosen == nil || chosen.Title == "" {
		return tags, tags != nil && utils.IsComplete(tags)
	}
	meta := *chosen
	if tags != nil {
		meta.Author = tags.Author
	}
	return &meta, true // without an author the template says "Unknown"
}

// namesForBook gives the files of one book their names in its folder, where name is the
// name of the book. A file keeps its own when that may say more than which part it is:
// a chapter, another book of a collection, or the number of a comic.
func namesForBook(files []string, name string) []string {
	names := namesInFolder(files)
	var audio, ebooks []int
	for i, f := range files {
		switch ext := strings.ToLower(filepath.Ext(f)); {
		case audioExtensions[ext]:
			audio = append(audio, i)
		case !comicExtensions[ext]:
			ebooks = append(ebooks, i)
		}
	}
	for _, kind := range [][]int{audio, ebooks} {
		if oneOfEach(files, kind) {
			for _, i := range kind {
				names[i] = name + strings.ToLower(filepath.Ext(files[i]))
			}
		}
	}
	if order, ok := partOrder(files, audio); ok {
		width := max(2, len(fmt.Sprint(len(order))))
		for n, i := range order {
			names[i] = fmt.Sprintf("%s - %0*d%s", name, width, n+1, strings.ToLower(filepath.Ext(files[i])))
		}
	}
	return names
}

// oneOfEach reports whether no two of the files have the same format.
func oneOfEach(files []string, which []int) bool {
	seen := map[string]bool{}
	for _, i := range which {
		ext := strings.ToLower(filepath.Ext(files[i]))
		if seen[ext] {
			return false
		}
		seen[ext] = true
	}
	return true
}

var digits = regexp.MustCompile(`[0-9]+`)

// partOrder puts files in order whose paths differ only in numbers. It reports false for
// others: their order isn't certain, or their names say something.
func partOrder(files []string, which []int) ([]int, bool) {
	if len(which) < 2 {
		return nil, false
	}
	text := func(i int) string { return digits.ReplaceAllString(strings.ToLower(files[i]), "0") }
	numbers := func(i int) []string {
		found := digits.FindAllString(files[i], -1)
		for n, d := range found {
			found[n] = strings.TrimLeft(d, "0")
		}
		return found
	}
	compare := func(a, b int) int {
		return slices.CompareFunc(numbers(a), numbers(b), func(x, y string) int {
			return cmp.Or(cmp.Compare(len(x), len(y)), cmp.Compare(x, y)) // any length of number
		})
	}
	order := slices.Clone(which)
	slices.SortStableFunc(order, compare)
	for n, i := range order[1:] {
		if text(i) != text(order[0]) || compare(order[n], i) == 0 {
			return nil, false
		}
	}
	return order, true
}
