package client

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/intransigent-iconoclast/lamplight-cli/pkg/domain/entity"
	utils "github.com/intransigent-iconoclast/lamplight-cli/pkg/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const secret = "s3cr3tkey"

// assertNoSecret checks the error, and any *url.Error reachable from it.
func assertNoSecret(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	assert.NotContains(t, err.Error(), secret)
	assert.NotContains(t, fmt.Sprintf("%+v", err), secret)
	for e := err; e != nil; e = errors.Unwrap(e) {
		assert.NotContains(t, e.Error(), secret)
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		assert.NotContains(t, ue.URL, secret)
		assert.NotContains(t, ue.Error(), secret)
	}
}

func fetch(ctx context.Context, c *http.Client, base string) error {
	_, err := NewTorznabClient(c).Fetch(ctx, utils.NewTorznabQuery(), entity.Indexer{BaseURL: base, APIKey: secret})
	return err
}

func resolve(ctx context.Context, c *http.Client, base string) error {
	_, err := Resolve(ctx, c, base+"?apikey="+secret)
	return err
}

var requesters = map[string]func(context.Context, *http.Client, string) error{
	"torznab": fetch,
	"resolve": resolve,
}

func closedServerURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	return srv.URL
}

func TestErrors_ConnectionRefused(t *testing.T) {
	base := closedServerURL(t)
	for name, do := range requesters {
		t.Run(name, func(t *testing.T) {
			err := do(context.Background(), &http.Client{}, base+"/api")
			assertNoSecret(t, err)
			assert.Contains(t, err.Error(), base+"/api", "host and path should stay for diagnosis")
			var op *net.OpError
			assert.ErrorAs(t, err, &op)
		})
	}
}

func TestErrors_TimeoutAndCancellation(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)

	for name, do := range requesters {
		t.Run(name+" client timeout", func(t *testing.T) {
			err := do(context.Background(), &http.Client{Timeout: 20 * time.Millisecond}, srv.URL)
			assertNoSecret(t, err)
			assert.ErrorIs(t, err, context.DeadlineExceeded)
			var ne net.Error
			require.ErrorAs(t, err, &ne)
			assert.True(t, ne.Timeout())
		})
		t.Run(name+" context deadline", func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			defer cancel()
			err := do(ctx, &http.Client{}, srv.URL)
			assertNoSecret(t, err)
			assert.ErrorIs(t, err, context.DeadlineExceeded)
		})
		t.Run(name+" cancelled", func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			err := do(ctx, &http.Client{}, srv.URL)
			assertNoSecret(t, err)
			assert.ErrorIs(t, err, context.Canceled)
		})
	}
}

func TestErrors_Redirects(t *testing.T) {
	dead := closedServerURL(t)
	for name, location := range map[string]string{
		"to dead host":       dead + "/dl?apikey=" + secret,
		"unparseable port":   "http://host:bad/dl?apikey=" + secret,
		"unparseable escape": "http://host/%zz?apikey=" + secret,
		"space and quote":    `http://ho st/"x?q=a b&apikey=` + secret,
		"password":           "http://user:" + secret + "/x@host/",
		"unknown scheme":     "gopher://user:" + secret + "@host/?apikey=" + secret,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", location)
			w.WriteHeader(http.StatusFound)
		}))
		for client, do := range requesters {
			t.Run(client+" "+name, func(t *testing.T) {
				assertNoSecret(t, do(context.Background(), &http.Client{}, srv.URL))
			})
		}
		srv.Close()
	}

	t.Run("redirect loop", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/again?apikey="+secret, http.StatusFound)
		}))
		defer srv.Close()
		for name, do := range requesters {
			// The timeout only stops the test hanging if the limit is lost.
			err := do(context.Background(), &http.Client{Timeout: 5 * time.Second}, srv.URL)
			assertNoSecret(t, err)
			assert.Contains(t, err.Error(), "stopped after 10 redirects", name)
		}
	})
}

func TestErrors_URLParseFailures(t *testing.T) {
	for _, base := range []string{
		"http://host:bad/api?apikey=" + secret,
		"http://host/%zz?apikey=" + secret,
		"http://host/\x7f?apikey=" + secret,
		"http://user:" + secret + "/x@host/",
		"http://user:" + secret + "?x@host/",
		"://host?apikey=" + secret,
		"192.168.0.1:9696/api?apikey=" + secret,
	} {
		for name, do := range requesters {
			t.Run(name+" "+strconv.Quote(base), func(t *testing.T) {
				assertNoSecret(t, do(context.Background(), &http.Client{}, base))
			})
		}
	}

	err := fetch(context.Background(), nil, "http://host:bad/")
	assert.Contains(t, err.Error(), "invalid port", "the reason should survive")
}

func TestErrors_ProvidersAndDeluge(t *testing.T) {
	ctx := context.Background()
	u, err := url.Parse(closedServerURL(t))
	require.NoError(t, err)
	port, err := strconv.Atoi(u.Port())
	require.NoError(t, err)

	// One unreachable host, one that can't be parsed.
	for _, host := range []string{"user:" + secret + "@127.0.0.1", "user:" + secret + "/@ 127.0.0.1"} {
		p := &entity.Provider{Scheme: "http", Host: host, Port: port, APIKey: secret}
		_, err = NewJackettClient().RetrieveIndexers(ctx, p)
		assertNoSecret(t, err)
		_, err = NewProwlarrClient().RetrieveIndexers(ctx, p)
		assertNoSecret(t, err)

		dc := NewDelugeClient(nil, &entity.Downloader{Scheme: "http", Host: host, Port: port, Password: secret})
		_, err = dc.Add(ctx, &ResolvedTorrent{Magnet: "magnet:?xt=x"})
		assertNoSecret(t, err)
		_, err = dc.GetTorrentStatus(ctx, "h")
		assertNoSecret(t, err)
		assertNoSecret(t, dc.Remove(ctx, "h", false))
	}

	ol := NewOpenLibraryClient(nil)
	ol.BaseURL = "http://user:" + secret + "@" + u.Host
	_, err = ol.SearchBooks(ctx, secret)
	assertNoSecret(t, err)
}

func TestRedactError(t *testing.T) {
	assert.NoError(t, redactError(nil))

	plain := errors.New("connection reset")
	assert.Same(t, plain, redactError(plain), "clean errors pass through untouched")

	// A raw *url.Error buried under another error is cleaned when extracted.
	inner := &url.Error{Op: "Get", URL: "http://h/p?apikey=" + secret, Err: context.DeadlineExceeded}
	err := redactError(&url.Error{Op: "Get", URL: "http://h/", Err: fmt.Errorf("proxy: %w", inner)})
	assertNoSecret(t, err)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	var ne net.Error
	require.ErrorAs(t, err, &ne)
	assert.True(t, ne.Timeout())
	assert.Contains(t, err.Error(), "http://h/p")
}
