package client

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"time"

	"github.com/intransigent-iconoclast/lamplight-cli/pkg/dao"
	"github.com/intransigent-iconoclast/lamplight-cli/pkg/domain/entity"
)

type DelugeClient struct {
	client        *http.Client
	clientDetails *entity.Downloader
}

func NewDelugeClient(
	client *http.Client,
	clientDetails *entity.Downloader,
) *DelugeClient {

	if client == nil {
		jar, _ := cookiejar.New(nil)
		client = &http.Client{
			Jar:     jar,
			Timeout: 10 * time.Second,
		}
	} else if client.Jar == nil {
		jar, _ := cookiejar.New(nil)
		client.Jar = jar
	}

	return &DelugeClient{
		client:        client,
		clientDetails: clientDetails,
	}
}

func (c *DelugeClient) Supports(kind entity.DownloaderType) bool {
	return kind == entity.Deluge
}

func (c *DelugeClient) Add(ctx context.Context, resolved *ResolvedTorrent) (string, error) {
	if err := c.Authenticate(ctx); err != nil {
		return "", fmt.Errorf("authenticate: %w", err)
	}

	if resolved.Magnet != "" {
		return c.addMagnet(ctx, resolved.Magnet)
	}

	if len(resolved.FileBytes) > 0 {
		return c.addFile(ctx, resolved.FileBytes)
	}

	return "", fmt.Errorf("invalid resolved torrent")
}

func (c *DelugeClient) addMagnet(ctx context.Context, magnet string) (string, error) {
	body := dao.DelugeAddMagnetBody{
		Method: "core.add_torrent_magnet",
		Params: []any{magnet, map[string]any{}},
		ID:     2,
	}
	return c.sendRPC(ctx, body)
}

func (c *DelugeClient) addFile(ctx context.Context, torrentBytes []byte) (string, error) {
	encoded := base64.StdEncoding.EncodeToString(torrentBytes)
	body := dao.DelugeAddFileBody{
		Method: "core.add_torrent_file",
		Params: []any{"lamplight.torrent", encoded, map[string]any{}},
		ID:     2,
	}
	return c.sendRPC(ctx, body)
}

// Remove removes a torrent from Deluge. Pass deleteData=true to also delete the downloaded files.
func (c *DelugeClient) Remove(ctx context.Context, hash string, deleteData bool) error {
	if err := c.Authenticate(ctx); err != nil {
		return fmt.Errorf("authenticate: %w", err)
	}

	body := map[string]any{
		"method": "core.remove_torrent",
		"params": []any{hash, deleteData},
		"id":     4,
	}

	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("marshal rpc body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, buildDelugeUrl(*c.clientDetails), bytes.NewBuffer(bodyBytes))
	if err != nil {
		return fmt.Errorf("create request: %w", redactError(err))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", redactError(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("deluge returned status %d", resp.StatusCode)
	}

	return nil
}

// GetTorrentStatus queries Deluge for the current state of a torrent by hash.
func (c *DelugeClient) GetTorrentStatus(ctx context.Context, hash string) (*TorrentStatus, error) {
	if err := c.Authenticate(ctx); err != nil {
		return nil, fmt.Errorf("authenticate: %w", err)
	}

	body := map[string]any{
		"method": "core.get_torrent_status",
		"params": []any{hash, []string{"state", "progress", "save_path", "name", "files"}},
		"id":     3,
	}

	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal rpc body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, buildDelugeUrl(*c.clientDetails), bytes.NewBuffer(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", redactError(err))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", redactError(err))
	}
	defer resp.Body.Close()

	var result dao.DelugeTorrentStatusResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}

	s := result.Result
	filePath := ""
	if len(s.Files) > 1 {
		// multi-file torrent — store the containing folder so organize can handle it as a group
		filePath = s.SavePath + "/" + s.Name
	} else if len(s.Files) == 1 {
		filePath = s.SavePath + "/" + s.Files[0].Path
	} else if s.Name != "" {
		filePath = s.SavePath + "/" + s.Name
	}

	return &TorrentStatus{
		State:    s.State,
		Progress: s.Progress,
		FilePath: filePath,
	}, nil
}

// sendRPC sends a JSON-RPC call and returns the string result (torrent hash).
func (c *DelugeClient) sendRPC(ctx context.Context, payload any) (string, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal rpc body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, buildDelugeUrl(*c.clientDetails), bytes.NewBuffer(bodyBytes))
	if err != nil {
		return "", fmt.Errorf("create rpc request: %w", redactError(err))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("rpc request failed: %w", redactError(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("deluge returned status %d", resp.StatusCode)
	}

	var result dao.DelugeAddResponseBody
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("decode response: %w", err)
	}

	return result.Result, nil
}

// this feels very verbose
func (c *DelugeClient) Authenticate(ctx context.Context) error {
	reqBody := dao.DelugeAuthBody{
		Method: "auth.login",
		Params: []string{c.clientDetails.Password},
		ID:     1,
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return fmt.Errorf("marshal auth body: %w", err)
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		buildDelugeUrl(*c.clientDetails),
		bytes.NewBuffer(bodyBytes),
	)
	if err != nil {
		return fmt.Errorf("create auth request: %w", redactError(err))
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("auth request failed: %w", redactError(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("auth returned status %d", resp.StatusCode)
	}

	var respBody dao.DelugeAuthResponseBody
	if err := json.NewDecoder(resp.Body).Decode(&respBody); err != nil {
		return fmt.Errorf("decode auth response: %w", err)
	}

	// If Deluge returned an error object (not null)
	if respBody.Error != nil && string(respBody.Error) != "null" {
		return fmt.Errorf("deluge auth error: %s", string(respBody.Error))
	}

	// If result is false
	if !respBody.Result {
		return fmt.Errorf("deluge authentication failed (invalid password?)")
	}

	return nil
}

func buildDelugeUrl(details entity.Downloader) string {
	return fmt.Sprintf("%s://%s:%d/json", details.Scheme, details.Host, details.Port)
}
