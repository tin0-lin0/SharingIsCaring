package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"

	"sharingiscaring/internal/router"
)

// One endpoint owns one listener, HTTPS identity and (in automatic mode)
// mapping. Both listeners share authentication, transfer limits and controls.
type endpoint struct {
	*binding
	fp       string
	server   *http.Server
	stop     context.CancelFunc
	finished chan struct{}
	mu       sync.Mutex
	expires  time.Time
	retry    bool
}

func (e *endpoint) status() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	text := family(e.route.Local) + " / " + e.protocol
	if e.lease != nil && e.lease.Permanent {
		return text + " / permanent, Q removes rule"
	}
	if e.lease != nil {
		text += fmt.Sprintf(" / lease %s", max(time.Duration(0), time.Until(e.expires).Round(time.Second)))
		if e.retry {
			text += " (retrying)"
		}
	}
	return text
}

func (e *endpoint) maintain(ctx context.Context) error {
	if e.route.Local.IsLoopback() || e.current == nil {
		return nil
	}
	expires := e.expires
	next := time.Now().Add(10 * time.Second)
	if e.lease != nil && e.lease.Permanent {
		next = time.Now().Add(time.Minute)
	} else if e.lease != nil {
		next = expires.Add(-e.lease.Lifetime / 2)
	}
	for {
		// Re-check Windows network identity even during long leases.
		timer := time.NewTimer(min(10*time.Second, time.Until(next)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		if !e.current(e.route) {
			return errors.New("network changed. Restart to approve the new network")
		}
		now := time.Now()
		if e.lease == nil {
			next = now.Add(10 * time.Second)
			continue
		}
		if now.Before(next) {
			continue
		}
		if e.lease.Permanent {
			verify, cancel := context.WithTimeout(ctx, 6*time.Second)
			_, err := e.lease.Renew(verify)
			cancel()
			if ctx.Err() != nil {
				return nil
			}
			if err != nil {
				return fmt.Errorf("cannot verify permanent rule: %w", err)
			}
			next = now.Add(time.Minute)
			continue
		}
		if !now.Before(expires) {
			return errors.New("router lease expired. Restart to get a new link")
		}
		renewal, cancel := context.WithDeadline(ctx, minTime(expires, now.Add(6*time.Second)))
		duration, err := e.lease.Renew(renewal)
		cancel()
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, router.ErrEndpointChanged) || errors.Is(err, router.ErrUpstreamNAT) {
			return err
		}
		if err == nil && duration > 0 {
			expires = now.Add(duration)
			next = now.Add(duration / 2)
		} else {
			next = now.Add(min(15*time.Second, max(time.Second, time.Until(expires)/4)))
			if next.After(expires) {
				next = expires
			}
		}
		e.mu.Lock()
		e.expires = expires
		e.retry = err != nil
		e.mu.Unlock()
	}
}
func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

type session struct {
	*share
	ctx            context.Context
	cancel         context.CancelFunc
	tasks          sync.WaitGroup
	primary, other *endpoint
	fw             string
	addIPv4        func(context.Context) (*binding, error)
	permanentIPv4  func(context.Context) (*binding, error)
	cleanupErr     error
	events         chan endpointEvent
}
type endpointEvent struct {
	source *endpoint
	added  *binding
	err    error
}

func (m *session) send(ev endpointEvent) {
	select {
	case m.events <- ev:
	case <-m.ctx.Done():
		if ev.added != nil {
			m.cleanupErr = errors.Join(m.cleanupErr, ev.added.close())
		} else if ev.source == nil && errors.Is(ev.err, router.ErrCleanup) {
			m.cleanupErr = errors.Join(m.cleanupErr, ev.err)
		}
	}
}

func (m *session) start(b *binding) (*endpoint, error) {
	cert, fp, err := certificate(b.external.Addr())
	if err != nil {
		return nil, errors.Join(err, b.close())
	}
	srv := server(m.share, cert)
	host := b.host()
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { m.serveHost(host, w, r) })
	ctx, stop := context.WithCancel(m.ctx)
	e := &endpoint{binding: b, server: srv, fp: fp, stop: stop, finished: make(chan struct{})}
	if b.lease != nil {
		e.expires = time.Now().Add(b.lease.Lifetime)
	}
	m.tasks.Go(func() {
		err := srv.ServeTLS(b.listener, "", "")
		if !errors.Is(err, http.ErrServerClosed) {
			m.send(endpointEvent{source: e, err: err})
		}
	})
	m.tasks.Go(func() {
		err := e.maintain(ctx)
		close(e.finished)
		if err != nil {
			m.send(endpointEvent{source: e, err: err})
		}
	})
	return e, nil
}

func (m *session) close() error {
	m.cancel()
	m.mu.Lock()
	m.paused = true
	m.mu.Unlock()
	m.rotate()
	for _, e := range []*endpoint{m.primary, m.other} {
		if e != nil {
			e.server.Close()
		}
	}
	// Wait for in-flight renewals to stop before issuing deletes.
	m.tasks.Wait()
	for _, e := range []*endpoint{m.primary, m.other} {
		if e != nil {
			m.cleanupErr = errors.Join(m.cleanupErr, e.binding.close())
		}
	}
	m.downloads.Wait()
	return m.cleanupErr
}

func launch(parent context.Context, in *bufio.Reader, root *os.Root, lock, local, manual, forget bool, prefs preferences) (result error) {
	var n network
	var err error
	mode := "local"
	if !local {
		n, err = chooseNetwork(in)
		if err != nil {
			return err
		}
		mode = "manual"
		if !manual {
			mode, err = chooseMode(in, n, forget)
			if err != nil {
				return err
			}
		}
	}
	b, fw, err := selectBinding(parent, in, n, mode)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	m := &session{share: newShare(root, b.host(), lock), ctx: ctx, cancel: cancel, fw: fw, events: make(chan endpointEvent)}
	m.activity = newActivityLog(prefs)
	defer func() { result = errors.Join(result, m.close()) }()
	m.primary, err = m.start(b)
	if err != nil {
		return err
	}
	if b.lease != nil && b.route.Local.Is6() && len(n.V4) > 0 && n.V4[0].Gateway.IsValid() {
		m.permanentIPv4 = func(ctx context.Context) (*binding, error) { return n.permanent(ctx, bind) }
		m.addIPv4 = func(ctx context.Context) (*binding, error) {
			c := connector{protocols, bind, n.current, func(attempt) {}}
			return c.automatic(ctx, n.V4[0])
		}
	}
	return dashboard(in, m)
}
