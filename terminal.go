package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"unicode/utf8"

	"sharingiscaring/internal/router"
)

// Keep color and cursor capabilities separate. NO_COLOR terminals can still
// update a pending check in place. Pipes get a simple line per result.
type terminal struct{ interactive, color bool }

var ui terminal

const (
	appVersion = "1.3.4"
	mint       = "\033[38;2;100;235;193m"
	lilac      = "\033[38;2;187;163;255m"
	sky        = "\033[38;2;119;204;255m"
	rose       = "\033[38;2;255;122;143m"
	gold       = "\033[38;2;255;199;112m"
	muted      = "\033[38;2;157;170;192m"
	rule       = "\033[38;2;71;84;108m"
	keycap     = "\033[38;2;16;27;41;48;2;187;163;255;1m"
	reset      = "\033[0m"
	bold       = "\033[1m"
)

func (t terminal) paint(style, text string) string {
	if !t.color {
		return text
	}
	return style + text + reset
}
func (t terminal) glyph(glyph, fallback string) string {
	if t.interactive {
		return glyph
	}
	return fallback
}
func (t terminal) brand() string {
	if !t.interactive {
		return "  SHARING IS CARING  v" + appVersion + "  /  HTTPS  /  Read only"
	}
	row := func(a, b string) string { return "  " + t.paint(mint, a) + t.paint(lilac, b) + "   " }
	return row("▄██▄", "▄██▄") + t.paint(bold, "Sharing is ") + t.paint(bold+mint, "Caring") + t.paint(muted, "  v"+appVersion) + "\n" +
		row("▀███", "███▀") + t.paint(sky, "HTTPS") + t.paint(muted, "  ·  Read only  ·  TCP "+port) + "\n" +
		row("  ▀█", "█▀  ")
}

func (t terminal) section(name string) string {
	width, _ := terminalSize()
	return t.heading(name, width)
}
func (t terminal) heading(name string, width int) string {
	line := strings.Repeat(t.glyph("─", "-"), max(0, min(width, 78)-utf8.RuneCountInString(name)-7))
	return "  " + t.paint(lilac, t.glyph("◆", "*")) + "  " + t.paint(bold+lilac, name) + "  " + t.paint(rule, line)
}
func (t terminal) key(key, label string) string {
	if !t.color {
		return "[" + key + "] " + label
	}
	return t.paint(keycap, " "+key+" ") + " " + label
}
func (t terminal) prompt(options ...string) string {
	return "  " + strings.Join(options, "   ") + "  " + t.paint(bold+mint, t.glyph("❯", ">")) + " "
}
func (t terminal) field(label, value string) string {
	return "     " + t.paint(muted, fmt.Sprintf("%-11s", label)) + value
}
func (t terminal) ok(s string) string   { return "  " + t.paint(mint, t.glyph("✓", "[OK]")) + "  " + s }
func (t terminal) warn(s string) string { return "  " + t.paint(gold, t.glyph("!", "[!]")+"  "+s) }
func (t terminal) fail(s string) string { return "  " + t.paint(rose, t.glyph("✗", "[X]")+"  "+s) }
func (t terminal) note(s string) string { return "     " + t.paint(muted, s) }
func (t terminal) pending(text string) string {
	if !t.interactive {
		return ""
	}
	return "  " + t.paint(sky, "◌  "+text+" …")
}
func (t terminal) clear() string { return t.glyph("\r\033[2K", "") }

type attempt struct {
	family, method string
	pending        bool
	err            error
}

func reason(err error) string {
	var timeout net.Error
	switch {
	case errors.Is(err, router.ErrPermanentOnly):
		return "Permanent rule required (725)"
	case errors.Is(err, router.ErrUpstreamNAT):
		return "Upstream NAT"
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout():
		return "Timed out"
	case errors.Is(err, context.Canceled):
		return "Cancelled"
	default:
		return "Unavailable"
	}
}
func (t terminal) result(a attempt) string {
	label := t.paint(sky, a.family) + "   " + fmt.Sprintf("%-8s", a.method)
	if a.pending {
		return t.pending(fmt.Sprintf("%s   %-8s  Checking", a.family, a.method))
	}
	icon, style, summary := t.glyph("✓", "[OK]"), mint, "Ready"
	if errors.Is(a.err, router.ErrPermanentOnly) {
		icon, style, summary = t.glyph("!", "[!]"), gold, reason(a.err)
	} else if a.err != nil {
		icon, style, summary = t.glyph("✗", "[X]"), rose, reason(a.err)
	}
	return t.clear() + "  " + t.paint(style+bold, icon) + "  " + label + "  " + t.paint(style, summary) + "\n"
}
