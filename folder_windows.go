package main

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func downloadsFolder() string {
	// Resolve the user's actual Downloads location, including redirected folders.
	dir, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, windows.KF_FLAG_DONT_VERIFY)
	if err == nil && filepath.IsAbs(dir) {
		return dir
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		return filepath.Join(home, "Downloads")
	}
	return "" // Never substitute the home or working directory.
}

func consolePicker() folderPicker {
	var mode uint32
	if windows.GetConsoleMode(windows.Stdin, &mode) != nil {
		return nil
	}
	return browseFolder
}
