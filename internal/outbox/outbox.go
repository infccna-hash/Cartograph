// Package outbox is the collector's offline-first queue.
//
// Every run's batch is written to disk BEFORE any attempt to send it. A
// background sender pushes the oldest batch to the central server and only
// deletes the file once the server confirms it. If the network or the server
// is down, batches pile up on disk and are sent in order when it returns.
// Nothing is lost if the collector restarts: the files are still there.
//
// Sending twice is harmless: the server stores each (collector, run) once.
package outbox

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/infccna-hash/Cartograph/internal/api"
)

// Outbox is a folder of batches waiting to be sent.
type Outbox struct{ Dir string }

// Put saves a batch. The write is atomic (temporary file, then rename), so
// a crash never leaves half a batch that would be sent later.
func (o Outbox) Put(b *api.Batch) error {
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	name := fmt.Sprintf("%d-%s.json", time.Now().UTC().UnixNano(), b.RunID)
	tmp := filepath.Join(o.Dir, "."+name+".tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(o.Dir, name))
}

// Pending lists waiting batch files, oldest first.
func (o Outbox) Pending() ([]string, error) {
	entries, err := os.ReadDir(o.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, filepath.Join(o.Dir, e.Name()))
		}
	}
	sort.Strings(out) // names start with a timestamp
	return out, nil
}

// Flush sends pending batches in order and stops at the first failure, so
// the server always receives runs in the order they happened.
// It returns how many were sent.
func (o Outbox) Flush(ctx context.Context, c *Client) (int, error) {
	files, err := o.Pending()
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return sent, err
		}
		if err := c.Send(ctx, data); err != nil {
			return sent, err
		}
		if err := os.Remove(f); err != nil {
			return sent, err
		}
		sent++
	}
	return sent, nil
}

// Client posts batches to the central server.
type Client struct {
	URL   string // e.g. https://cartograph.lab:8443
	Token string
	HTTP  *http.Client
}

// NewClient builds a client. caFile (optional) is the CA certificate that
// signed the server's certificate, for a self-hosted server with its own CA.
func NewClient(url, token, caFile string) (*Client, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("%s: no certificate found", caFile)
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &Client{URL: strings.TrimRight(url, "/"), Token: token, HTTP: &http.Client{Transport: tr, Timeout: 30 * time.Second}}, nil
}

// Send posts one encoded batch.
func (c *Client) Send(ctx context.Context, batch []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/api/v1/ingest", bytes.NewReader(batch))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("server answered %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	return nil
}
