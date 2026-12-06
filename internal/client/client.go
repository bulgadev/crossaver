// Package client talks to a transaver server. It is the reference client
// for the protocol in docs/protocol.md; the PC agent uses it, and so do the
// end-to-end tests.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bulgadev/transaver/internal/protocol"
)

// Client is an authenticated connection to one server.
type Client struct {
	BaseURL string // e.g. "https://saves.example.com"
	Token   string
	HTTP    *http.Client
}

// New returns a client with sensible timeouts.
func New(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		HTTP:    &http.Client{Timeout: 5 * time.Minute},
	}
}

// Error is a protocol error returned by the server.
type Error struct {
	Status  int
	Code    string
	Message string
	Missing []string
}

func (e *Error) Error() string {
	return fmt.Sprintf("server: %s (%d): %s", e.Code, e.Status, e.Message)
}

// IsCode reports whether err is a server error with this code.
func IsCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

func (c *Client) do(ctx context.Context, method, path string, body io.Reader, contentType string) (*http.Response, error) {
	return c.doSized(ctx, method, path, body, -1, contentType)
}

// doSized sends a request and turns 4xx and 5xx answers into *Error. A size
// of -1 leaves the content length to net/http.
func (c *Client) doSized(ctx context.Context, method, path string, body io.Reader, size int64, contentType string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return nil, err
	}
	if size >= 0 {
		req.ContentLength = size
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	req.Header.Set(protocol.HeaderProtocol, strconv.Itoa(protocol.Version))
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		var body protocol.Error
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil || body.Code == "" {
			body.Code, body.Message = protocol.ErrInternal, resp.Status
		}
		return nil, &Error{Status: resp.StatusCode, Code: body.Code, Message: body.Message, Missing: body.Missing}
	}
	return resp, nil
}

func (c *Client) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	resp, err := c.do(ctx, method, path, body, "application/json")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Info checks that the server is a transaver server speaking our protocol.
func (c *Client) Info(ctx context.Context) (protocol.Info, error) {
	var info protocol.Info
	if err := c.call(ctx, http.MethodGet, "/api/v1/info", nil, &info); err != nil {
		return info, err
	}
	if info.Server != "transaver" {
		return info, errors.New("client: not a transaver server")
	}
	if info.Protocol != protocol.Version {
		return info, fmt.Errorf("client: server speaks protocol %d, this client %d", info.Protocol, protocol.Version)
	}
	return info, nil
}

// StartPair asks the server for a pairing code. No token is needed.
func StartPair(ctx context.Context, baseURL, name, kind string) (protocol.PairResponse, error) {
	c := New(baseURL, "")
	var start protocol.PairResponse
	if _, err := c.Info(ctx); err != nil {
		return start, err
	}
	err := c.call(ctx, http.MethodPost, "/api/v1/pair", protocol.PairRequest{Name: name, Kind: kind}, &start)
	return start, err
}

// PollPair asks once whether the code was approved.
func PollPair(ctx context.Context, baseURL, pollSecret string) (protocol.PollResponse, error) {
	var poll protocol.PollResponse
	err := New(baseURL, "").call(ctx, http.MethodPost, "/api/v1/pair/poll", protocol.PollRequest{PollSecret: pollSecret}, &poll)
	return poll, err
}

// Pair runs the whole pairing flow: it asks for a code, calls show with
// the server's answer (the code, and a link that approves it), and polls
// until the user approves it in the panel. It returns the device token.
func Pair(ctx context.Context, baseURL, name, kind string, show func(protocol.PairResponse)) (string, error) {
	start, err := StartPair(ctx, baseURL, name, kind)
	if err != nil {
		return "", err
	}
	show(start)

	interval := time.Duration(max(start.Interval, 1)) * time.Second
	deadline := time.Now().Add(time.Duration(start.ExpiresIn) * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(interval):
		}
		poll, err := PollPair(ctx, baseURL, start.PollSecret)
		if err != nil {
			return "", err
		}
		if poll.Status == "approved" {
			return poll.Token, nil
		}
	}
	return "", errors.New("client: pairing code expired")
}

// Profiles reports the device's profiles.
func (c *Client) Profiles(ctx context.Context, profiles []protocol.Profile) (protocol.ProfilesResponse, error) {
	var out protocol.ProfilesResponse
	err := c.call(ctx, http.MethodPut, "/api/v1/profiles", protocol.ProfilesRequest{Profiles: profiles}, &out)
	return out, err
}

// Sync asks for a plan.
func (c *Client) Sync(ctx context.Context, req protocol.SyncRequest) (protocol.SyncResponse, error) {
	var out protocol.SyncResponse
	err := c.call(ctx, http.MethodPost, "/api/v1/sync", req, &out)
	return out, err
}

// Commit stores the save after its blobs are uploaded.
func (c *Client) Commit(ctx context.Context, req protocol.SyncRequest) (protocol.CommitResponse, error) {
	var out protocol.CommitResponse
	err := c.call(ctx, http.MethodPost, "/api/v1/commit", req, &out)
	return out, err
}

// Lines lists the games with a save for the profile's player.
func (c *Client) Lines(ctx context.Context, profile string) (protocol.LinesResponse, error) {
	var out protocol.LinesResponse
	err := c.call(ctx, http.MethodGet, "/api/v1/lines?profile="+url.QueryEscape(profile), nil, &out)
	return out, err
}

// Ack confirms a pulled snapshot was written.
func (c *Client) Ack(ctx context.Context, req protocol.AckRequest) error {
	return c.call(ctx, http.MethodPost, "/api/v1/ack", req, nil)
}

// PutBlob uploads one blob of the given size.
func (c *Client) PutBlob(ctx context.Context, hash string, body io.Reader, size int64) error {
	resp, err := c.doSized(ctx, http.MethodPut, "/api/v1/blobs/"+hash, body, size, "application/octet-stream")
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// GetBlob downloads one blob. The caller closes the reader and must verify
// the hash; the sync engine does.
func (c *Client) GetBlob(ctx context.Context, hash string) (io.ReadCloser, error) {
	resp, err := c.do(ctx, http.MethodGet, "/api/v1/blobs/"+hash, nil, "")
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}
