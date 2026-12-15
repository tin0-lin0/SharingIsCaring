package main

import (
	"fmt"
	"strings"

	"rsc.io/qr"
)

const (
	sendHint    = "Copy the full link and send it privately to friends."
	restartHint = "Link expires on exit. Send a new one after restarting."
	certHint    = "Self-signed certificate. HTTPS encrypts the transfer."
	checkHint   = "Browsers can't verify you. Match SHA-256 before bypassing the warning."
)

// Render two rows per cell with a four-module white margin on all sides.
// No URL leaves the process and no QR image is written to disk.
func qrRows(link string) ([]string, error) {
	code, err := qr.Encode(link, qr.L)
	if err != nil {
		return nil, err
	}
	rows := make([]string, 0, (code.Size+9)/2)
	for y := -4; y < code.Size+4; y += 2 {
		var row strings.Builder
		for x := -4; x < code.Size+4; x++ {
			top, bottom := code.Black(x, y), code.Black(x, y+1)
			switch {
			case top && bottom:
				row.WriteRune(' ')
			case top:
				row.WriteRune('▄')
			case bottom:
				row.WriteRune('▀')
			default:
				row.WriteRune('█')
			}
		}
		rows = append(rows, row.String())
	}
	return rows, nil
}

func panel(lines []string) string {
	return "\033[H" + strings.Join(lines, "\033[K\r\n") + "\033[J"
}

func phonePanel(rows []string, ip string, both bool, width, height int) string {
	if len(rows) == 0 {
		return panel([]string{ui.fail("QR unavailable. Press M to go back.")})
	}
	size := len([]rune(rows[0]))
	if width < size || height < len(rows)+1 && (height < len(rows) || width < size+30) {
		return panel([]string{ui.heading("Phone QR", width), ui.note(fmt.Sprintf("Resize to %d columns by %d rows or zoom out.", size+1, len(rows)+1)), ui.prompt(ui.key("M", "Back"))})
	}
	back := ui.key("M", "Back")
	if both {
		back = ui.key("4", "Switch IP") + "  " + back
	}
	title := ui.paint(bold+mint, "Scan with your phone") + "  " + ui.paint(sky, ip)
	var lines []string
	if width >= size+30 {
		info := map[int]string{
			1:  ui.paint(bold+mint, "Scan with your phone"),
			2:  ui.paint(sky, ip+" share link"),
			5:  "Open your phone camera",
			6:  "and scan this code.",
			9:  ui.paint(gold, "Wi-Fi won't connect?"),
			10: "Turn off Wi-Fi and try",
			11: "mobile data.",
			14: ui.paint(muted, "Keep this code private."),
			18: back,
		}
		for i, row := range rows {
			lines = append(lines, "  "+ui.paint("\033[38;2;255;255;255;48;2;0;0;0m", row)+"   "+info[i])
		}
	} else {
		for _, row := range rows {
			lines = append(lines, ui.paint("\033[38;2;255;255;255;48;2;0;0;0m", row))
		}
		if len(lines)+2 <= height {
			lines = append(lines, ui.paint(gold, "Wi-Fi trouble? Try mobile data."))
		}
		if width < 52 {
			title = ui.paint(mint, "Phone "+ip)
		}
		lines = append(lines, title+"  "+back)
	}
	return panel(lines)
}

func statusColor(status string) string {
	switch status {
	case "Sent":
		return mint
	case "Range":
		return sky
	default:
		return gold
	}
}

func (l *activityLog) historyPanel(width, height int) string {
	rows, failed := l.snapshot()
	lines := []string{ui.heading("Download activity", width), ui.note("Sent = server finished sending. Range = part of a file.")}
	if l.prefs.log == "" {
		lines = append(lines, ui.note("History is in memory for this session only."))
	} else {
		lines = append(lines, ui.field("Log", clean(l.prefs.log, max(4, width-16))))
	}
	if l.prefs.ini != "" {
		lines = append(lines, ui.field("Settings", clean(l.prefs.ini, max(4, width-16))))
	}
	if failed {
		lines = append(lines, ui.warn("Couldn't write the activity log."))
	}
	lines = append(lines, "")
	if len(rows) == 0 {
		lines = append(lines, ui.note("No downloads yet."))
	}
	for i := len(rows) - 1; i >= 0 && len(lines) < height-2; i-- {
		a := rows[i]
		client := fmt.Sprintf("#%02d", a.Client)
		if l.prefs.logIP && a.IP != "" && width >= 90 {
			client += " " + clean(a.IP, 40)
		}
		count := a.Bytes
		if a.Status == "Sent" {
			count = a.Size
		}
		lines = append(lines, fmt.Sprintf("  %s  %s  %s  %9s  %s", ui.paint(muted, a.At.Local().Format("02 Jan 15:04")), ui.paint(statusColor(a.Status), fmt.Sprintf("%-11s", clean(a.Status, 11))), ui.paint(lilac, client), pretty(count), clean(a.File, max(4, width-45-len(client)))))
	}
	lines = append(lines, "", "  "+ui.key("L", "Back")+"   "+ui.paint(muted, "Newest first"))
	return panel(lines)
}
