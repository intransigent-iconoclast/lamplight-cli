package client

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Indexer and download links carry API keys in their query string, and net/http
// and net/url put the whole URL in their error text. Every error that comes from
// building or performing a request goes through redactError before it leaves this
// package, so callers can show or log it as is.

const redacted = "[redacted]"

var (
	quotedText = regexp.MustCompile(`"(?:\\.|[^"\\])*"`)
	bareURL    = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s"]+`)
	// secretParam catches key=value secrets outside a well-formed query string.
	secretParam = regexp.MustCompile(`(?i)([\w-]*(?:api[_-]?key|passkey|authkey|rsskey|torrent_pass|token|secret|password|passwd)=)[^&\s"]+`)
)

// redactError returns err with query strings and credentials removed from its
// text. errors.Is, errors.As and Timeout() keep working, and a *url.Error found
// through errors.As is itself redacted.
func redactError(err error) error {
	if err == nil {
		return nil
	}
	if ue, ok := err.(*url.Error); ok {
		return redactURLError(ue)
	}
	return redactText(err, false)
}

func redactURLError(ue *url.Error) *url.Error {
	out := &url.Error{Op: ue.Op, URL: redactURL(ue.URL)}
	switch inner := ue.Err.(type) {
	case nil:
	case *url.Error:
		out.Err = redactURLError(inner)
	default:
		out.Err = redactText(inner, ue.Op == "parse")
	}
	return out
}

// redactURL drops the query, fragment and user info. A URL that doesn't parse is
// replaced entirely, since there's no telling which part of it is secret.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return redacted
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.RawFragment = ""
	if i := strings.LastIndex(u.Opaque, "@"); i >= 0 {
		u.Opaque = u.Opaque[i+1:]
	}
	return secretParam.ReplaceAllString(u.String(), "${1}"+redacted)
}

// redactText cleans an error whose message may embed a URL. net/http flattens
// some errors to text (a bad redirect Location, for one), so the message is all
// there is to work with. fromParse marks the reason for a URL parse failure.
func redactText(err error, fromParse bool) error {
	msg := err.Error()

	// Parse failures quote fragments of the URL ("invalid port \":pa\" after
	// host" may be part of a password), so none of their quoted text is kept.
	dropQuoted := fromParse || strings.Contains(msg, `parse "`) || strings.Contains(msg, "Location header")

	clean := quotedText.ReplaceAllStringFunc(msg, func(q string) string {
		if dropQuoted {
			return strconv.Quote(redacted)
		}
		s, unquoteErr := strconv.Unquote(q)
		switch {
		case unquoteErr != nil:
			return strconv.Quote(redacted)
		case strings.Contains(s, "://"):
			return strconv.Quote(redactURL(s))
		case strings.ContainsAny(s, "?@="):
			return strconv.Quote(redacted)
		}
		return q
	})
	clean = bareURL.ReplaceAllStringFunc(clean, redactURL)
	clean = secretParam.ReplaceAllString(clean, "${1}"+redacted)

	if clean == msg {
		return err
	}
	return &redactedError{msg: clean, err: err}
}

// redactedError shows cleaned text for err. It answers errors.Is and errors.As on
// err's behalf instead of offering Unwrap, which would hand out the original text.
type redactedError struct {
	msg string
	err error
}

func (e *redactedError) Error() string { return e.msg }

func (e *redactedError) Is(target error) bool { return errors.Is(e.err, target) }

func (e *redactedError) As(target any) bool {
	if !errors.As(e.err, target) {
		return false
	}
	if ue, ok := target.(**url.Error); ok {
		*ue = redactURLError(*ue)
	}
	return true
}

// Timeout and Temporary are looked up directly on the wrapped error by url.Error.
func (e *redactedError) Timeout() bool {
	var t interface{ Timeout() bool }
	return errors.As(e.err, &t) && t.Timeout()
}

func (e *redactedError) Temporary() bool {
	var t interface{ Temporary() bool }
	return errors.As(e.err, &t) && t.Temporary()
}
