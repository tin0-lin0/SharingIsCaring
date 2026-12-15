package main

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// Enable VT before the first prompt, but leave line editing and echo alone
// until the dashboard needs single-key input.
func initTerminal() func() {
	out := windows.Stdout
	var original uint32
	if os.Getenv("TERM") == "dumb" || windows.GetConsoleMode(out, &original) != nil ||
		windows.SetConsoleMode(out, original|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) != nil {
		return func() {}
	}
	ui = terminal{interactive: true, color: os.Getenv("NO_COLOR") == ""}
	return func() { windows.SetConsoleMode(out, original) }
}

func stderrTerminal() terminal {
	var mode uint32
	if windows.GetConsoleMode(windows.Stderr, &mode) != nil || mode&windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING == 0 {
		return terminal{}
	}
	return ui
}

func console() (bool, func()) {
	in := windows.Stdin
	var mode uint32
	if !ui.interactive || windows.GetConsoleMode(in, &mode) != nil ||
		windows.SetConsoleMode(in, mode&^(windows.ENABLE_LINE_INPUT|windows.ENABLE_ECHO_INPUT)) != nil {
		return false, func() {}
	}
	fmt.Print("\033[?1049h\033[?25l")
	return true, func() {
		fmt.Print("\033[?25h\033[?1049l")
		windows.SetConsoleMode(in, mode)
	}
}

func terminalSize() (int, int) {
	var info windows.ConsoleScreenBufferInfo
	if windows.GetConsoleScreenBufferInfo(windows.Stdout, &info) != nil {
		return 80, 30
	}
	return max(1, int(info.Window.Right-info.Window.Left)), max(1, int(info.Window.Bottom-info.Window.Top)+1)
}
