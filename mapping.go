package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"sharingiscaring/internal/router"
)

// Persist the intended owner before sending AddPortMapping. Never save
// the user's permission, a share secret or a router-supplied control URL.
type mappingRecord struct {
	Local, Gateway netip.Addr
	Label          string
}

func (n network) recordPath() string {
	if path := n.modePath(); path != "" {
		return strings.TrimSuffix(path, ".mode") + ".mapping"
	}
	return ""
}

func saveMapping(path string, record mappingRecord) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), "mapping-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (n network) recoverMapping(ctx context.Context) error {
	path := n.recordPath()
	if path == "" {
		return nil
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil
	}
	lock, err := lockMapping(path)
	if err != nil {
		return err
	}
	defer lock.Close()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var record mappingRecord
	if json.Unmarshal(data, &record) != nil {
		return router.ErrCleanup
	}
	i := slices.IndexFunc(n.V4, func(r router.Route) bool { return r.Local == record.Local && r.Gateway == record.Gateway })
	if i < 0 || !n.current(n.V4[i]) {
		return fmt.Errorf("network address changed. %w", router.ErrCleanup)
	}
	fmt.Print(ui.pending("Checking the previous router rule"))
	probe, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	err = router.RecoverUPnP(probe, n.V4[i], record.Label)
	fmt.Print(ui.clear())
	if err != nil {
		return fmt.Errorf("%w. Previous rule: %w", router.ErrCleanup, err)
	}
	if err = os.Remove(path); err != nil {
		return err
	}
	fmt.Println(ui.ok("Previous router rule cleared."))
	return nil
}

func (n network) permanent(ctx context.Context, listen func(netip.Addr) (net.Listener, error)) (*binding, error) {
	path := n.recordPath()
	if path == "" || len(n.V4) == 0 {
		return nil, errors.New("cannot save cleanup information on this network")
	}
	r := n.V4[0]
	if !n.current(r) || ctx.Err() != nil {
		return nil, errChangedNetwork
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	lock, err := lockMapping(path)
	if err != nil {
		return nil, err
	}
	// The binding retains this lock until shutdown. A crash releases it.
	owned := false
	defer func() {
		if !owned {
			lock.Close()
		}
	}()
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		return nil, router.ErrCleanup
	}
	listener, err := listen(r.Local)
	if err != nil {
		return nil, err
	}
	record := mappingRecord{r.Local, r.Gateway, router.NewMappingLabel()}
	if err = saveMapping(path, record); err != nil {
		listener.Close()
		return nil, err
	}
	probe, cancel := context.WithTimeout(ctx, 6*time.Second)
	lease, err := router.PermanentUPnP(probe, r, record.Label)
	cancel()
	if lease == nil {
		// The library returns a cleanup handle whenever an Add was attempted.
		listener.Close()
		return nil, errors.Join(err, os.Remove(path))
	}
	b := &binding{route: r, listener: listener, external: lease.External, protocol: "UPnP", lease: lease, current: n.current, finish: func(removed bool) error {
		defer lock.Close()
		if removed {
			return os.Remove(path)
		}
		return router.ErrCleanup
	}}
	owned = true
	if err != nil || ctx.Err() != nil || !n.current(r) {
		if err == nil {
			err = errChangedNetwork
		}
		return nil, errors.Join(err, b.close())
	}
	return b, nil
}

func askPermanent(in *bufio.Reader) (bool, error) {
	fmt.Println("\n" + ui.section("One more step"))
	fmt.Println(ui.ok("Your router supports UPnP. It only accepts permanent rules."))
	fmt.Println(ui.note("Allow TCP " + port + "? Press Q when done to remove the rule."))
	fmt.Println(ui.warn("The rule has no expiry and can stay open after a crash."))
	fmt.Println(ui.note("Run Automatic on this network again to retry cleanup."))
	for {
		answer, err := ask(in, ui.prompt(ui.key("Y", "Allow permanent rule"), ui.key("M", "Manual"), ui.key("Enter", "Cancel")))
		if err != nil {
			return false, err
		}
		switch strings.ToLower(answer) {
		case "yes", "y":
			return true, nil
		case "m", "manual":
			return false, nil
		case "", "n", "no", "q":
			return false, errors.New("setup cancelled")
		}
	}
}
