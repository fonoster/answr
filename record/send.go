package record

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/fonoster/answr/providers/secret"
)

const (
	maxWaiting = 1000 // records. After that a new one is lost
	senders    = 4    // so that one slow answer doesn't hold up the rest
	sendLimit  = 10 * time.Second
)

// pauses are the times between tries. The last one is long enough for a receiver that restarts.
var pauses = []time.Duration{time.Second, 5 * time.Second, 30 * time.Second}

// Sender sends records to an address, in the background. What it logs has the uuid of a record and nothing that was said.
type Sender struct {
	url    string
	key    secret.Value
	log    *slog.Logger
	client *http.Client

	ctx      context.Context // of every request
	cancel   context.CancelFunc
	stopping chan struct{} // closed when there is no more time for pauses
	workers  sync.WaitGroup

	mu    sync.Mutex // for closing queue
	queue chan VCon
}

// NewSender starts one. The zero key sends none. Stop ends it.
func NewSender(address string, key secret.Value, log *slog.Logger) *Sender {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableKeepAlives = true // net/http prints what a server sends after its answer, which can have what was said
	s := &Sender{
		url: address, key: key, log: log, stopping: make(chan struct{}), queue: make(chan VCon, maxWaiting),
		client: &http.Client{
			Transport: transport, Timeout: sendLimit,
			// Another address isn't the one that somebody chose for what callers say.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	for range senders {
		s.workers.Go(func() {
			for v := range s.queue {
				if err := s.deliver(v); err != nil {
					s.lost(v, err)
				}
			}
		})
	}
	return s
}

// Send puts a record in the queue. It never waits.
func (s *Sender) Send(v VCon) {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.stopping:
		s.lost(v, errors.New("the server stopped"))
		return
	default:
	}
	select {
	case s.queue <- v:
	default:
		s.lost(v, fmt.Errorf("%d others are waiting", maxWaiting))
	}
}

// Stop sends what is waiting, without pauses between tries, and gives up when ctx is done.
func (s *Sender) Stop(ctx context.Context) {
	s.mu.Lock()
	close(s.stopping)
	close(s.queue)
	s.mu.Unlock()
	defer context.AfterFunc(ctx, s.cancel)()
	s.workers.Wait()
	s.cancel()
}

func (s *Sender) lost(v VCon, err error) {
	s.log.Error("a record was not sent", "uuid", v.UUID, "reason", err)
}

func (s *Sender) deliver(v VCon) error {
	data, err := json.Marshal(v)
	if err != nil {
		return errors.New("it can't be written as JSON") // the error can quote it
	}
	for i := 0; ; i++ {
		again, err := s.post(data)
		switch {
		case s.ctx.Err() != nil && err != nil:
			return errors.New("the server stopped")
		case err == nil || !again || i == len(pauses):
			return err
		}
		select {
		case <-time.After(pauses[i]):
		case <-s.stopping:
		}
	}
}

// post says whether to try again after an error.
func (s *Sender) post(data []byte) (again bool, _ error) {
	req, err := http.NewRequestWithContext(s.ctx, http.MethodPost, s.url, bytes.NewReader(data))
	if err != nil {
		return false, errors.New("the address is wrong")
	}
	req.Header.Set("Content-Type", "application/vcon")
	if key := s.key.Reveal(); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := s.client.Do(req)
	if failed, ok := errors.AsType[*url.Error](err); ok {
		err = failed.Err // the rest has the address, which can have a secret
	}
	if err != nil {
		return true, err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode/100 == 2 {
		return false, nil
	}
	again = resp.StatusCode >= 500 || resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooManyRequests
	return again, fmt.Errorf("HTTP %d", resp.StatusCode)
}
