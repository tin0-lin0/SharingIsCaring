package main

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFolderSuggestion(t *testing.T) {
	if dir := folderSuggestion("", ""); !filepath.IsAbs(dir) || dir != downloadsFolder() {
		t.Fatal("missing Downloads suggestion")
	}
	if folderSuggestion("", "saved") != "saved" || folderSuggestion("once", "saved") != "once" {
		t.Fatal("incorrect precedence")
	}
}

func TestChooseFolder(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(dir, "Zürich = 🎮")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	other, err := sharePath(other)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, input, override, want string
		save, redirected            bool
	}{
		{"accept", "\n", "", dir, false, false},
		{"browse once", "b\n\n", "", other, false, false},
		{"browse and save", "B\ny\n", "", other, true, false},
		{"quoted paste", "\"" + other + "\"\nY\n", "", other, true, false},
		{"unavailable directory", filepath.Join(dir, "missing") + "\n\n", "", dir, false, false},
		{"one-off override", "\n", other, other, false, false},
		{"override and browse", "b\n", dir, other, false, false},
		{"redirected", other + "\n", "", other, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ini := filepath.Join(t.TempDir(), iniName)
			text := "\ufeff[sharing]\r\n; keep this\r\nDefault_Folder=" + dir + "\r\n[activity]\r\nactivity_log=false\r\nlog_ip=true\r\n"
			if err := os.WriteFile(ini, []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
			prefs := preferences{ini: ini, folder: dir}
			pick := func(start string) (string, error) {
				if start != dir {
					t.Fatal("wrong starting folder")
				}
				return other, nil
			}
			if tc.redirected {
				pick = nil
			}
			in := bufio.NewReader(strings.NewReader(tc.input + "next\n"))
			root, err := chooseFolder(in, prefs, tc.override, pick)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			want, err := sharePath(tc.want)
			if err != nil || root.Name() != want {
				t.Fatal("wrong folder", err)
			}
			if line, _ := in.ReadString('\n'); line != "next\n" {
				t.Fatal("consumed next prompt")
			}
			if tc.save {
				text = strings.Replace(text, dir, other, 1)
			}
			if data, err := os.ReadFile(ini); err != nil || string(data) != text {
				t.Fatal("unexpected settings", err)
			}
		})
	}
}

func TestPickerCancelAndFailure(t *testing.T) {
	suggested := t.TempDir()
	for _, err := range []error{nil, errors.New("picker unavailable")} {
		called := false
		pick := func(string) (string, error) { called = true; return "", err }
		in := bufio.NewReader(strings.NewReader("b\n"))
		root, got := chooseFolder(in, preferences{folder: suggested}, "", pick)
		if root != nil || !called || !errors.Is(got, io.EOF) {
			t.Fatal("expected another prompt", got)
		}
	}
}

func TestSaveFolderMissingKey(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, iniName)
	if err := os.WriteFile(file, []byte("[activity]\nactivity_log=false"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := saveFolder(file, dir); err != nil {
		t.Fatal(err)
	}
	p, err := loadPreferences(dir, "")
	if err != nil || p.folder != dir || p.log != "" {
		t.Fatal("missing key", err)
	}
	if err := saveFolder(file, dir+"\nlog_ip=true"); err == nil {
		t.Fatal("accepted multiline path")
	}
	if err := os.WriteFile(file, []byte("bad setting"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := saveFolder(file, dir); err == nil {
		t.Fatal("overwrote invalid INI")
	}
}
