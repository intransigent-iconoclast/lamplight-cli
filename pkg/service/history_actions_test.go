package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"

	"github.com/intransigent-iconoclast/lamplight-cli/pkg/domain/entity"
	"github.com/intransigent-iconoclast/lamplight-cli/pkg/domain/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type rpcCall struct {
	Method string `json:"method"`
	Params []any  `json:"params"`
}

type actionFixture struct {
	svc  *DownloadService
	repo *repository.HistoryRepository
	// calls returns the non-login calls the fake Deluge has received.
	calls func() []rpcCall
	// failing makes the fake Deluge refuse everything but logins.
	failing func()
}

// newActionFixture wires a DownloadService to a fake Deluge on localhost.
func newActionFixture(t *testing.T) actionFixture {
	t.Helper()
	var mu sync.Mutex
	var calls []rpcCall
	fail := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c rpcCall
		_ = json.NewDecoder(r.Body).Decode(&c)
		mu.Lock()
		defer mu.Unlock()
		if c.Method == "auth.login" {
			_ = json.NewEncoder(w).Encode(map[string]any{"result": true})
			return
		}
		calls = append(calls, c)
		if fail {
			http.Error(w, "no", http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"result": "newhash"})
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	require.NoError(t, err)
	port, err := strconv.Atoi(u.Port())
	require.NoError(t, err)

	db := openServiceTestDB(t)
	downRepo := repository.NewDownloaderRepository(db)
	require.NoError(t, downRepo.SaveClient(context.Background(), &entity.Downloader{
		Name: "fake", ClientType: entity.Deluge, Scheme: "http", Host: u.Hostname(), Port: port,
	}))
	repo := repository.NewHistoryRepository(db)
	return actionFixture{
		svc:  NewDownloadService(repo, downRepo, srv.Client()),
		repo: repo,
		calls: func() []rpcCall {
			mu.Lock()
			defer mu.Unlock()
			return append([]rpcCall(nil), calls...)
		},
		failing: func() {
			mu.Lock()
			defer mu.Unlock()
			fail = true
		},
	}
}

func (f actionFixture) add(t *testing.T, title, hash string) uint {
	t.Helper()
	e := &entity.DownloadHistory{Title: title, Link: "magnet:?xt=" + title, TorrentHash: hash, Status: entity.StatusFailed}
	require.NoError(t, f.repo.Save(context.Background(), e))
	return e.ID
}

func TestRetry_ByIDAndByIndex(t *testing.T) {
	ctx := context.Background()
	// "old" is the first row (ID 1) but the second list position.
	for name, retry := range map[string]func(f actionFixture, id uint) (*IndexResult, error){
		"id":    func(f actionFixture, id uint) (*IndexResult, error) { return f.svc.RetryByID(ctx, id) },
		"index": func(f actionFixture, _ uint) (*IndexResult, error) { return f.svc.RetryByIndex(ctx, 2) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newActionFixture(t)
			oldID := f.add(t, "old", "h1")
			newID := f.add(t, "new", "h2")

			res, err := retry(f, oldID)
			require.NoError(t, err)
			assert.Equal(t, &IndexResult{Title: "old"}, res)
			require.Len(t, f.calls(), 1)
			assert.Equal(t, "magnet:?xt=old", f.calls()[0].Params[0])

			got, err := f.repo.FindByID(ctx, oldID)
			require.NoError(t, err)
			assert.Equal(t, entity.StatusSnatched, got.Status)
			assert.Equal(t, "newhash", got.TorrentHash)
			untouched, err := f.repo.FindByID(ctx, newID)
			require.NoError(t, err)
			assert.Equal(t, "h2", untouched.TorrentHash)
		})
	}
}

func TestRetryByID_AddFailure_MarksFailed(t *testing.T) {
	ctx := context.Background()
	f := newActionFixture(t)
	id := f.add(t, "old", "")
	require.NoError(t, f.repo.UpdateStatus(ctx, id, entity.StatusSnatched))
	f.failing()

	_, err := f.svc.RetryByID(ctx, id)
	require.Error(t, err)
	got, err := f.repo.FindByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, entity.StatusFailed, got.Status)
}

func TestCancel_ByIDAndByIndex(t *testing.T) {
	ctx := context.Background()
	for name, cancel := range map[string]func(f actionFixture, id uint) (*IndexResult, error){
		"id":    func(f actionFixture, id uint) (*IndexResult, error) { return f.svc.CancelByID(ctx, id, true) },
		"index": func(f actionFixture, _ uint) (*IndexResult, error) { return f.svc.CancelByIndex(ctx, 2, true) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newActionFixture(t)
			oldID := f.add(t, "old", "h1")
			newID := f.add(t, "new", "h2")

			res, err := cancel(f, oldID)
			require.NoError(t, err)
			assert.Equal(t, &IndexResult{Title: "old", HadHash: true}, res)
			require.Len(t, f.calls(), 1)
			assert.Equal(t, []any{"h1", true}, f.calls()[0].Params)

			_, err = f.repo.FindByID(ctx, oldID)
			assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
			_, err = f.repo.FindByID(ctx, newID)
			assert.NoError(t, err)
		})
	}
}

func TestCancelByID_RemoveFailureIsAWarning(t *testing.T) {
	ctx := context.Background()
	f := newActionFixture(t)
	id := f.add(t, "old", "h1")
	f.failing()

	res, err := f.svc.CancelByID(ctx, id, false)
	require.NoError(t, err)
	assert.Contains(t, res.Warning, "couldn't remove from client")
	_, err = f.repo.FindByID(ctx, id)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestHistoryActions_UnknownTarget(t *testing.T) {
	ctx := context.Background()
	f := newActionFixture(t)
	f.add(t, "only", "h1")

	for _, id := range []uint{0, 42} {
		_, err := f.svc.RetryByID(ctx, id)
		assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
		_, err = f.svc.CancelByID(ctx, id, false)
		assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	}
	for _, index := range []int{0, 2} {
		_, err := f.svc.RetryByIndex(ctx, index)
		assert.ErrorContains(t, err, "out of range (have 1 entries)")
		_, err = f.svc.CancelByIndex(ctx, index, false)
		assert.ErrorContains(t, err, "out of range (have 1 entries)")
	}
	assert.Empty(t, f.calls())
}
