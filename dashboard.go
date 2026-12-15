package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"sharingiscaring/internal/router"
)

func pretty(n int64) string {
	v := float64(n)
	for _, unit := range []string{"B", "KiB", "MiB", "GiB", "TiB"} {
		if v < 1024 || unit == "TiB" {
			return fmt.Sprintf("%.1f %s", v, unit)
		}
		v /= 1024
	}
	return ""
}

func clean(text string, width int) string {
	r := []rune(strings.Map(func(c rune) rune {
		if !unicode.IsPrint(c) {
			return '?'
		}
		return c
	}, text))
	if len(r) > width && width > 3 {
		return "..." + string(r[len(r)-width+3:])
	}
	return string(r)
}

func (m *session) frame(notice string, speed int64, up time.Duration, width, height int) string {
	s := m.share
	var buf strings.Builder
	buf.WriteString("\033[H")
	line := func(text string) { buf.WriteString(text + "\033[K\r\n"); height-- }
	heading := func(name string) { line(ui.heading(name, width)) }
	s.mu.Lock()
	defer s.mu.Unlock()
	state, action := ui.paint(mint, "● Listening"), "Pause"
	if s.paused {
		state, action = ui.paint(gold, "Ⅱ Paused"), "Resume"
	}
	lock := ui.paint(muted, "read locks")
	if !s.lockFiles {
		lock = ui.paint(gold, "unlocked")
	}
	title := ui.paint(mint, "♥  ") + ui.paint(bold, "Sharing is Caring")
	if width >= 60 {
		title += ui.paint(muted, "  v"+appVersion)
	}
	line("  " + title + "     " + state + "   " + ui.paint(muted, up.Truncate(time.Second).String()))
	line("     " + ui.paint(sky, clean(s.root.Name(), max(4, width-5))))
	line("     " + ui.paint(muted, m.fw+"   ·   ") + lock)
	local := m.primary.route.Local.IsLoopback()
	twoRows := width < 74 || width < 92 && (m.other != nil || m.addIPv4 != nil) && !local
	if twoRows {
		height--
	}
	roomy := height >= 23 || m.other == nil && height >= 20 || local && height >= 18
	if roomy {
		line("")
	}
	heading("Share links")
	if !local {
		line("  " + ui.key("C", sendHint))
		line(ui.note(restartHint))
		line("     " + ui.paint(gold, certHint))
		if width < 75 {
			line(ui.note("Browsers can't verify you. Match SHA-256 with"))
			line(ui.note("friends before bypassing the warning."))
		} else {
			line(ui.note(checkHint))
		}
	}
	for _, e := range []*endpoint{m.primary, m.other} {
		if e == nil {
			continue
		}
		host := e.host()
		state := ui.paint(gold, "unverified")
		if e.route.Local.IsLoopback() {
			state = ui.paint(muted, "local preview")
		}
		for _, c := range s.clients {
			if c.host == host {
				state = ui.paint(mint, "✓ authenticated")
				break
			}
		}
		line("     " + ui.paint(sky, e.status()) + "   " + state)
		link := "https://" + host + "/#" + s.token
		line("     " + ui.paint(bold+mint, link))
		line(ui.note("SHA-256  " + e.fp))
		// The URL and fingerprint must remain complete, even on a narrow screen.
		height -= (len(link)+4)/width + (len(e.fp)+13)/width
	}
	if roomy {
		line("")
	}
	heading("Transfers")
	line(fmt.Sprintf("     %s   %s   %s", ui.paint(mint+bold, "↑ "+pretty(speed)+"/s"), pretty(s.total.Load())+" sent", ui.paint(sky, fmt.Sprintf("%d active", len(s.active)))))
	var transfers []*transfer
	for t := range s.active {
		transfers = append(transfers, t)
	}
	sort.Slice(transfers, func(i, j int) bool { return transfers[i].started.Before(transfers[j].started) })
	if s.activity != nil {
		last, failed := s.activity.latest()
		if failed {
			line(ui.warn("Activity log unavailable. Press L for details."))
		} else if !last.At.IsZero() && height > 5 && (len(transfers) == 0 || height >= 7) {
			line(fmt.Sprintf("     %s  %s  %s", ui.paint(muted, last.At.Local().Format("02 Jan 15:04")), ui.paint(statusColor(last.Status), clean(last.Status, 11)), clean(last.File, max(4, width-33))))
		}
	}
	// Leave room for one activity row, the latest notice and the controls.
	for _, t := range transfers {
		if height < 6 {
			break
		}
		n := t.offset + t.sent.Load()
		progress := min(1, float64(n)/float64(max(1, t.size)))
		bar := max(6, min(30, width-41))
		fill := int(progress * float64(bar))
		nameWidth := max(4, width-len(t.ip)-len(t.proto)-15)
		line(fmt.Sprintf("  %s  %s  %s  %s", ui.paint(lilac, fmt.Sprintf("#%02d", t.clientID)), t.ip, ui.paint(muted, t.proto), ui.paint(bold, clean(t.file, nameWidth))))
		line(fmt.Sprintf("     %s%s  %s   %s", ui.paint(mint, strings.Repeat("━", fill)), ui.paint(rule, strings.Repeat("─", bar-fill)), ui.paint(mint, fmt.Sprintf("%5.1f%%", progress*100)), ui.paint(muted, pretty(n)+" / "+pretty(t.size))))
	}
	var tabs []string
	for _, c := range s.clients {
		for k, p := range c.tabs {
			if time.Since(p.at) > 40*time.Second {
				delete(c.tabs, k)
				continue
			}
			state := ui.paint(mint, "● viewing   ")
			if p.background {
				state = ui.paint(muted, "○ background")
			}
			folder := "/" + p.folder
			if p.folder == "." {
				folder = "/"
			}
			tabs = append(tabs, fmt.Sprintf("  %s  %s  %s  %s", ui.paint(lilac, fmt.Sprintf("#%02d", c.id)), c.ip, state, clean(folder, max(4, width-len(c.ip)-25))))
		}
	}
	sort.Strings(tabs)
	if roomy && height > 5 {
		line("")
	}
	if height >= 4 {
		heading("Browser activity")
		if len(tabs) == 0 {
			line(ui.note("Waiting for friends …"))
		}
		for _, tab := range tabs[:min(len(tabs), max(0, height-2))] {
			line(tab)
		}
	}
	if height > 2 {
		line("")
	}
	line(notice)
	keys := []string{ui.key("C", "Copy link")}
	if m.other != nil {
		keys = append(keys, ui.key("4", "Copy IPv4"))
	} else if m.addIPv4 != nil {
		keys = append(keys, ui.key("4", "Add IPv4"))
	}
	if !local {
		keys = append(keys, ui.key("M", "Phone QR"))
	}
	if s.activity != nil {
		keys = append(keys, ui.key("L", "Activity"))
	}
	keys = append(keys, ui.key("P", action), ui.key("R", "Revoke"), ui.key("Q", "Quit"))
	sep := "  "
	if width < 82 {
		sep = " "
	}
	if twoRows {
		split := (len(keys) + 1) / 2
		line("  " + strings.Join(keys[:split], "  "))
		keys = keys[split:]
	}
	buf.WriteString("  " + strings.Join(keys, sep) + "\033[J")
	return buf.String()
}

func dashboard(in *bufio.Reader, m *session) error {
	s := m.share
	pending := false
	interactive, restore := console()
	defer restore()
	keys := make(chan byte)
	go func() {
		defer close(keys)
		for {
			b, err := in.ReadByte()
			if err != nil {
				return
			}
			keys <- b
		}
	}()
	start := time.Now()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var speed, previous int64
	notice := ui.note("Keep this link private.")
	if !interactive {
		fmt.Printf("\n  %s  /  %s\n  %s\n  SHA-256 %s\n  C copy / P pause / R rotate / Q quit\n", m.fw, m.primary.status(), s.link(), m.primary.fp)
		if !m.primary.route.Local.IsLoopback() {
			fmt.Println(ui.note(sendHint), restartHint)
			fmt.Println(ui.note(certHint))
			fmt.Println(ui.note(checkHint))
		}
		if s.activity != nil && s.activity.prefs.log != "" {
			fmt.Println("  Activity log", s.activity.prefs.log)
		}
		if m.addIPv4 != nil {
			fmt.Println("  4 add IPv4")
		}
	}
	var confirm, view byte
	var phone *endpoint
	var rows []string
	showPhone := func(e *endpoint) {
		if !interactive || e.route.Local.IsLoopback() {
			notice = ui.note("Phone QR needs a network share in an interactive terminal.")
			return
		}
		var err error
		rows, err = qrRows(s.linkFor(e.host()))
		if err != nil {
			notice = ui.fail("Unable to generate QR code.")
			return
		}
		phone, view = e, 'm'
	}
	requestIPv4 := func(open func(context.Context) (*binding, error)) {
		pending = true
		notice = ui.note("Requesting IPv4 access ...")
		m.tasks.Go(func() {
			b, err := open(m.ctx)
			m.send(endpointEvent{added: b, err: err})
		})
	}
	for {
		if interactive {
			width, height := terminalSize()
			switch view {
			case 'm':
				fmt.Print(phonePanel(rows, family(phone.route.Local), m.other != nil, width, height))
			case 'l':
				fmt.Print(s.activity.historyPanel(width, height))
			default:
				fmt.Print(m.frame(notice, speed, time.Since(start), width, height))
			}
		}
		select {
		case <-m.ctx.Done():
			return nil
		case event := <-m.events:
			view, rows = 0, nil
			if event.source == m.primary {
				return event.err
			}
			if event.source != nil {
				if m.other != event.source {
					continue
				}
				m.other.stop()
				m.other.server.Close()
				<-m.other.finished
				cleanup := m.other.binding.close()
				m.other = nil
				notice = ui.warn("IPv4 link stopped. Primary link still active.")
				if cleanup != nil {
					m.cleanupErr = cleanup
					m.addIPv4 = nil
					notice = ui.fail("IPv4 stopped. Check TCP " + port + " on your router. IPv6 is active.")
				}
			} else {
				pending = false
				err := event.err
				if err == nil {
					m.other, err = m.start(event.added)
				}
				if err != nil {
					notice = ui.warn("No automatic IPv4 route. Try -manual next launch.")
					if errors.Is(err, router.ErrUpstreamNAT) {
						notice = ui.warn("Possible double NAT or carrier-grade NAT. IPv6 remains active.")
					}
					if errors.Is(err, router.ErrCleanup) {
						m.cleanupErr = err
						m.addIPv4 = nil
						notice = ui.fail("Check TCP " + port + " on your router. IPv6 is still active.")
					} else if errors.Is(err, router.ErrPermanentOnly) && m.permanentIPv4 != nil {
						confirm = '4'
						notice = ui.warn("Permanent rule can survive a crash. Q removes it. [Y] Allow  [N] Skip")
					}
				} else {
					notice = ui.ok("IPv4 ready. Press 4 to copy.")
					if !interactive {
						fmt.Println(s.linkFor(m.other.host()), "SHA-256", m.other.fp)
					}
				}
			}
			if !interactive {
				fmt.Println(notice)
			}
		case <-tick.C:
			total := s.total.Load()
			speed = total - previous
			previous = total
		case b, ok := <-keys:
			if !ok {
				return nil
			}
			if b == '\r' || b == '\n' {
				continue
			}
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if confirm == '4' {
				confirm = 0
				switch b {
				case 'y':
					requestIPv4(m.permanentIPv4)
				case 'q': // Continue to the normal quit confirmation.
				default:
					notice = ui.note("IPv4 skipped. Your IPv6 link is still active.")
				}
				if b != 'q' {
					if !interactive {
						fmt.Println(notice)
					}
					continue
				}
			}
			if view != 0 {
				prev := view
				view, rows = 0, nil
				if b == prev || b == 27 {
					continue
				}
				if prev == 'm' && b == '4' && m.other != nil {
					if phone == m.primary {
						showPhone(m.other)
					} else {
						showPhone(m.primary)
					}
					continue
				}
			}
			switch b {
			case 'm':
				showPhone(m.primary)
			case 'l':
				if s.activity != nil {
					if interactive {
						view = 'l'
					} else {
						notice = ui.note("Activity log " + s.activity.prefs.log)
					}
				}
			case 'q':
				s.mu.Lock()
				busy := len(s.active) > 0
				s.mu.Unlock()
				if busy && confirm != 'q' {
					notice = ui.warn("Transfers active. Press Q again to stop immediately.")
					if !interactive {
						fmt.Println(notice)
					}
					confirm = 'q'
					continue
				}
				return nil
			case '4':
				switch {
				case m.other != nil:
					if copyText(s.linkFor(m.other.host())) != nil {
						notice = ui.fail("Clipboard unavailable")
					} else {
						notice = ui.ok("IPv4 link copied")
					}
				case m.addIPv4 == nil:
					notice = ui.warn("No additional IPv4 route available")
				case pending:
					notice = ui.note("Requesting IPv4 access ...")
				default:
					requestIPv4(m.addIPv4)
				}
			case 'c':
				if err := copyText(s.link()); err != nil {
					notice = ui.fail("Clipboard unavailable")
				} else {
					notice = ui.ok("Link copied. Send it privately and keep this app open.")
				}
			case 'p':
				s.mu.Lock()
				s.paused = !s.paused
				paused := s.paused
				s.mu.Unlock()
				if paused {
					notice = ui.warn("New downloads paused. Active transfers continue.")
				} else {
					notice = ui.ok("Accepting downloads")
				}
			case 'r':
				if confirm != 'r' {
					notice = ui.warn("Press R again to end transfers and invalidate all links.")
					if !interactive {
						fmt.Println(notice)
					}
					confirm = 'r'
					continue
				}
				s.rotate()
				notice = ui.ok("Link replaced. Copy the new link.")
				if !interactive {
					fmt.Println(s.link())
					if m.other != nil {
						fmt.Println(s.linkFor(m.other.host()))
					}
				}
			default:
				notice = ""
			}
			confirm = 0
			if !interactive {
				fmt.Println(notice)
			}
		}
	}
}
