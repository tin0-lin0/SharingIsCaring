package main

import (
	"bufio"
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sharingiscaring/internal/router"
)

func TestPermanentChoice(t *testing.T) {
	for _, tc := range []struct {
		input       string
		yes, cancel bool
	}{
		{"Y\n", true, false}, {"yes\n", true, false}, {"m\n", false, false}, {"\n", false, true}, {"no\n", false, true}, {"q\n", false, true}, {"invalid\n", false, true}, {"", false, true},
	} {
		yes, err := askPermanent(bufio.NewReader(strings.NewReader(tc.input)))
		if yes != tc.yes || (err != nil) != tc.cancel {
			t.Fatalf("%q: %v, %v", tc.input, yes, err)
		}
	}
	a := attempt{family: "IPv4", method: "UPnP", err: errors.Join(context.DeadlineExceeded, router.ErrPermanentOnly)}
	if s := ui.result(a); !strings.Contains(s, "Permanent rule required (725)") {
		t.Fatal(s)
	}
}

func TestRecoveryRecord(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	n := sampleNetwork()
	path := n.recordPath()
	if err := n.recoverMapping(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	lock, err := lockMapping(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if second, err := lockMapping(path); err == nil {
		second.Close()
		t.Fatal("second instance obtained live lock")
	}
	if err := saveMapping(path, mappingRecord{netip.MustParseAddr("192.0.2.3"), n.V4[0].Gateway, router.NewMappingLabel()}); err != nil {
		t.Fatal(err)
	}
	if err := n.recoverMapping(t.Context()); err == nil {
		t.Fatal("active session ignored")
	}
	lock.Close()
	if err := n.recoverMapping(t.Context()); !errors.Is(err, router.ErrCleanup) {
		t.Fatal("different address", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("recovery record lost")
	}
	n.ID = "different"
	if n.recordPath() == path {
		t.Fatal("record reused on another network")
	}
	if err := n.recoverMapping(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestPermanentBindingCleanup(t *testing.T) {
	for _, tc := range []struct{ current, removed bool }{{true, true}, {true, false}, {false, false}} {
		called, finished := false, false
		b := &binding{listener: localListener(t, true), current: func(router.Route) bool { return tc.current }, lease: &router.Lease{Permanent: true, Remove: func(context.Context) error {
			called = true
			if !tc.removed {
				return router.ErrCleanup
			}
			return nil
		}}, finish: func(ok bool) error {
			finished = true
			if ok != tc.removed {
				t.Fatal("wrong cleanup status")
			}
			return nil
		}}
		if status := (&endpoint{binding: b}).status(); !strings.Contains(status, "permanent") || strings.Contains(status, "lease 0") {
			t.Fatal(status)
		}
		if err := b.close(); (err == nil) != tc.removed || called != tc.current || !finished {
			t.Fatal("cleanup", err, called, finished)
		}
	}
}
