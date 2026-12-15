package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

const logLimit = 5 << 20

// Sent means the response body was written and flushed. A browser cannot
// tell the server whether the recipient saved it to disk.
type activity struct {
	At     time.Time `json:"at"`
	Status string    `json:"status"`
	File   string    `json:"file"`
	Client int       `json:"client"`
	IP     string    `json:"ip,omitempty"`
	Bytes  int64     `json:"bytes"`
	Offset int64     `json:"offset,omitempty"`
	Size   int64     `json:"size"`
}

type rangeKey struct {
	client        int
	name, version string
}
type span struct{ start, end int64 }

type activityLog struct {
	mu      sync.Mutex
	prefs   preferences
	recent  []activity
	last    activity
	partial map[rangeKey][]span
	failed  bool
}

func ensureActivityFile(path string) error {
	f, err := openActivity(path)
	if err != nil {
		return err
	}
	return f.Close()
}

func openActivity(path string) (*os.File, error) {
	if i, err := os.Lstat(path); err == nil && !i.Mode().IsRegular() {
		return nil, errors.New("activity log must be a regular file")
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
}

func newActivityLog(p preferences) *activityLog {
	l := &activityLog{prefs: p, partial: make(map[rangeKey][]span)}
	if p.log != "" {
		l.readTail(p.log + ".1")
		l.readTail(p.log)
	}
	return l
}

func (l *activityLog) readTail(path string) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	const limit = 128 << 10
	if st.Size() > limit {
		if _, err = f.Seek(-limit, io.SeekEnd); err != nil {
			return
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		var row activity
		if json.Unmarshal([]byte(line), &row) == nil && row.File != "" {
			l.remember(row)
		}
	}
}

func (l *activityLog) remember(row activity) {
	l.recent = append(l.recent, row)
	if len(l.recent) > 25 {
		l.recent = l.recent[1:]
	}
}

// Keep previous sessions off the main dashboard. L shows persisted history.
func (l *activityLog) latest() (activity, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.last, l.failed
}

func (l *activityLog) snapshot() ([]activity, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.recent), l.failed
}

// Track the union of ranges per client and file revision. Overlapping
// requests must never double count. On eviction we underreport completion.
func (l *activityLog) covered(key rangeKey, part span, size int64) bool {
	if part.start == 0 && part.end == size {
		delete(l.partial, key)
		return true
	}
	parts := append(l.partial[key], part)
	slices.SortFunc(parts, func(a, b span) int {
		if a.start < b.start {
			return -1
		}
		if a.start > b.start {
			return 1
		}
		return 0
	})
	merged := parts[:0]
	for _, s := range parts {
		if len(merged) == 0 || merged[len(merged)-1].end < s.start {
			merged = append(merged, s)
			continue
		}
		last := &merged[len(merged)-1]
		last.end = max(last.end, s.end)
	}
	done := len(merged) == 1 && merged[0] == (span{0, size})
	if done || len(merged) > 128 {
		delete(l.partial, key)
		return done
	}
	if len(l.partial) >= 256 && l.partial[key] == nil {
		clear(l.partial)
	}
	l.partial[key] = merged
	return false
}

func (l *activityLog) record(t *transfer, v string, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row := activity{At: time.Now().Truncate(time.Second), File: t.file, Client: t.clientID, Bytes: t.sent.Load(), Offset: t.offset, Size: t.size, Status: "Interrupted"}
	if l.prefs.logIP {
		row.IP = t.ip
	}
	if ok {
		row.Status = "Range"
		if l.covered(rangeKey{t.clientID, t.file, v}, span{t.offset, t.offset + row.Bytes}, t.size) {
			row.Status = "Sent"
		}
	}
	l.last = row
	l.remember(row)
	if l.prefs.log != "" {
		l.failed = l.append(row) != nil
	}
}

func (l *activityLog) append(row activity) error {
	data, err := json.Marshal(row)
	if err != nil {
		return err
	}
	path := l.prefs.log
	if st, err := os.Lstat(path); err == nil && st.Mode().IsRegular() && st.Size() >= logLimit {
		if err := os.Rename(path, path+".1"); err != nil {
			return err
		}
	}
	f, err := openActivity(path)
	if err != nil {
		return err
	}
	_, err = f.Write(append(data, '\n'))
	return errors.Join(err, f.Close())
}
