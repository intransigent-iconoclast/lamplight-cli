package dao

// CanonicalWork is the confirmed, canonical identity of a book resolved from a
// metadata provider (OpenLibrary). It travels through the discovery pipeline —
// resolved during lookup, carried through download, and consumed by organize —
// so naming no longer depends on unreliable embedded file tags.
//
// It is a pure, serializable value: the match service produces it from a
// dao.Book, the download service attaches it to history, and the history row
// persists it. Keep it free of behavior so the web frontend can marshal it.
type CanonicalWork struct {
	Title    string   `json:"title"`
	Authors  []string `json:"authors"`
	Year     int      `json:"year"`
	WorkKey  string   `json:"workKey"`  // OpenLibrary work key, e.g. "/works/OL123W"
	CoverURL string   `json:"coverUrl"` // medium cover URL ("" = none)
}

// CanonicalFromBook derives the canonical identity we persist from a resolved
// OpenLibrary book.
func CanonicalFromBook(b Book) CanonicalWork {
	return CanonicalWork{
		Title:    b.Title,
		Authors:  b.Authors,
		Year:     b.Year,
		WorkKey:  b.WorkKey,
		CoverURL: b.CoverURL,
	}
}

// PrimaryAuthor returns the first author, or "" when none is known.
func (w CanonicalWork) PrimaryAuthor() string {
	if len(w.Authors) > 0 {
		return w.Authors[0]
	}
	return ""
}

// IsZero reports whether the work carries no usable identity.
func (w CanonicalWork) IsZero() bool {
	return w.Title == "" && len(w.Authors) == 0 && w.WorkKey == ""
}
