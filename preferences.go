package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	iniName    = "SharingIsCaring.ini"
	logName    = "SharingIsCaring.activity.log"
	defaultINI = "; Edit this file while the app is closed. -dir overrides the suggested folder.\r\n" +
		"; Leave default_folder blank to suggest your Downloads folder.\r\n" +
		"[sharing]\r\ndefault_folder=\r\n\r\n" +
		"; L shows recent activity. The log contains relative filenames, times and byte counts.\r\n" +
		"; Client numbers reset at startup. Set log_ip=true to include network addresses.\r\n" +
		"[activity]\r\nactivity_log=true\r\nlog_ip=false\r\n"
)

type preferences struct {
	folder, ini, log string
	logIP            bool
}

func privateName(name string) bool {
	return strings.HasPrefix(strings.ToLower(name), ".sharingiscaring.ini-") ||
		strings.EqualFold(name, iniName) || strings.EqualFold(name, logName) || strings.EqualFold(name, logName+".1")
}

func readPreferences(text string) (preferences, error) {
	p := preferences{log: logName}
	for i, line := range strings.Split(strings.TrimPrefix(text, "\ufeff"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == ';' || line[0] == '#' || strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			continue
		}
		key, v, ok := strings.Cut(line, "=")
		if !ok {
			return preferences{}, fmt.Errorf("expected key=value at line %d", i+1)
		}
		v = strings.TrimSpace(v)
		key = strings.ToLower(strings.TrimSpace(key))
		switch key {
		case "default_folder":
			p.folder = strings.Trim(v, "\"")
		case "activity_log", "log_ip":
			enabled, err := strconv.ParseBool(v)
			if err != nil {
				return preferences{}, fmt.Errorf("expected true or false at line %d", i+1)
			}
			if key == "log_ip" {
				p.logIP = enabled
			} else if enabled {
				p.log = logName
			} else {
				p.log = ""
			}
		default:
			return preferences{}, fmt.Errorf("unknown setting at line %d", i+1)
		}
	}
	return p, nil
}

// Change only the suggestion, preserving comments, activity settings and BOM.
func saveFolder(file, folder string) error {
	if !filepath.IsAbs(folder) || strings.ContainsAny(folder, "\r\n") {
		return errors.New("invalid folder")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	text := string(data)
	if _, err := readPreferences(text); err != nil {
		return err
	}
	bom := ""
	if strings.HasPrefix(text, "\ufeff") {
		bom, text = "\ufeff", text[len("\ufeff"):]
	}
	newline := "\n"
	if strings.Contains(text, "\r\n") {
		newline = "\r\n"
	}
	lines := strings.Split(text, newline)
	found := false
	for i, line := range lines {
		key, _, ok := strings.Cut(line, "=")
		if ok && strings.EqualFold(strings.TrimSpace(key), "default_folder") {
			lines[i] = key + "=" + folder
			found = true
		}
	}
	if !found {
		lines = append(lines, "[sharing]", "default_folder="+folder, "")
	}
	// Replace the INI only after a complete write, even when the drive is full.
	tmp, err := os.CreateTemp(filepath.Dir(file), "."+iniName+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(bom + strings.Join(lines, newline))
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}

func loadPreferences(dir, fallback string) (preferences, error) {
	var last error
	for _, base := range []string{dir, fallback} {
		if !filepath.IsAbs(base) {
			continue
		}
		file := filepath.Join(base, iniName)
		data, err := os.ReadFile(file)
		if os.IsNotExist(err) {
			if err = os.MkdirAll(base, 0700); err == nil {
				var f *os.File
				f, err = os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if err == nil {
					_, err = f.WriteString(defaultINI)
					err = errors.Join(err, f.Close())
					if err != nil {
						return preferences{}, err
					}
					data = []byte(defaultINI)
				} else if os.IsExist(err) {
					data, err = os.ReadFile(file)
				}
			}
			if err != nil {
				last = err
				continue
			}
		}
		if err != nil {
			return preferences{}, err
		}
		p, err := readPreferences(string(data))
		if err != nil {
			return preferences{}, fmt.Errorf("check %s: %w", file, err)
		}
		p.ini = file
		if p.log != "" {
			p.log = filepath.Join(base, logName)
			if err := ensureActivityFile(p.log); err != nil {
				if fallback == base || !filepath.IsAbs(fallback) {
					return p, err
				}
				p.log = filepath.Join(fallback, logName)
				if err := os.MkdirAll(fallback, 0700); err != nil {
					return p, err
				}
				if err := ensureActivityFile(p.log); err != nil {
					return p, err
				}
			}
		}
		return p, nil
	}
	return preferences{}, fmt.Errorf("cannot create settings: %w", last)
}
