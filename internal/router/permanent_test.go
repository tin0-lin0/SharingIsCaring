package router

import (
	"errors"
	"strings"
	"testing"
)

func TestUPnPPermanentOnly(t *testing.T) {
	m := mockIGD{wan: "8.8.8.8", permanentOnly: true}
	g, err := m.discover(t, false)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := g.mapping(t.Context(), "")
	if !errors.Is(err, ErrPermanentOnly) || pending == nil {
		t.Fatal("missing 725", err)
	}
	if err := pending.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	actions := strings.Join(m.actions, ",")
	m.mu.Unlock()
	if strings.Count(actions, "AddPortMapping") != 1 || strings.Contains(actions, "DeletePortMapping") {
		t.Fatal("unexpected automatic retry", actions)
	}
	label := NewMappingLabel()
	lease, err := g.mapping(t.Context(), label)
	if err != nil || !lease.Permanent || lease.Lifetime != 0 {
		t.Fatal("permanent mapping", err)
	}
	if _, err := lease.Renew(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := g.removeMapping(t.Context(), NewMappingLabel(), true); !errors.Is(err, mappingConflict) {
		t.Fatal("foreign label", err)
	}
	if err := lease.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	actions = strings.Join(m.actions, ",")
	if m.label != "" || strings.Count(actions, "AddPortMapping") != 2 || strings.Count(actions, "DeletePortMapping") != 1 || !strings.HasSuffix(actions, "DeletePortMapping,GetSpecificPortMappingEntry") {
		t.Fatal(actions)
	}
}

func TestPermanentRecovery(t *testing.T) {
	m := mockIGD{wan: "8.8.8.8", permanentOnly: true, failVerification: true, ignoreDelete: true}
	g, err := m.discover(t, false)
	if err != nil {
		t.Fatal(err)
	}
	label := NewMappingLabel()
	pending, err := g.mapping(t.Context(), label)
	if err == nil || pending == nil || !pending.Permanent {
		t.Fatal("missing cleanup handle")
	}
	if !errors.Is(pending.Remove(t.Context()), ErrCleanup) {
		t.Fatal("unverified removal accepted")
	}
	m.mu.Lock()
	m.ignoreDelete = false
	m.mu.Unlock()
	if err := g.removeMapping(t.Context(), label, true); err != nil {
		t.Fatal(err)
	}
	if err := g.removeMapping(t.Context(), label, true); err != nil {
		t.Fatal("already absent", err)
	}
}
