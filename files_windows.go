package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

type entry struct {
	Name     string
	Dir      bool
	Size     int64
	Modified int64
	Version  string
}

func validName(name string) bool {
	if name == "." {
		return true
	}
	if !fs.ValidPath(name) || !filepath.IsLocal(name) || strings.ContainsAny(name, "\\:\x00?*\"<>|") {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		stem, _, _ := strings.Cut(part, ".")
		if !filepath.IsLocal(strings.TrimRight(stem, " ")) {
			return false
		}
		if privateName(part) || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return false
		}
	}
	return true
}

const ignored = windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM | windows.FILE_ATTRIBUTE_REPARSE_POINT

func visible(i os.FileInfo) bool {
	data, ok := i.Sys().(*syscall.Win32FileAttributeData)
	return ok && data.FileAttributes&ignored == 0 && (i.Mode().IsRegular() || i.IsDir())
}

// Validate each component, including direct URL requests. os.Root is the
// confinement boundary, even if a local process replaces a directory mid-open.
func openInside(root *os.Root, name string) (*os.File, error) {
	if !validName(name) {
		return nil, fs.ErrNotExist
	}
	if name != "." {
		prefix := ""
		for part := range strings.SplitSeq(name, "/") {
			prefix += part
			i, err := root.Lstat(prefix)
			if err != nil || !visible(i) {
				return nil, fs.ErrNotExist
			}
			prefix += "/"
		}
	}
	return root.Open(name)
}

var reopen = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReOpenFile")

// Reopen the same kernel object with stricter sharing permissions. Never
// resolve an untrusted string a second time using an unrestricted CreateFile.
func protect(f *os.File) (*os.File, error) {
	h, _, err := reopen.Call(f.Fd(), windows.GENERIC_READ, windows.FILE_SHARE_READ, windows.FILE_FLAG_SEQUENTIAL_SCAN)
	runtime.KeepAlive(f)
	if windows.Handle(h) == windows.InvalidHandle {
		return nil, err
	}
	return os.NewFile(h, f.Name()), nil
}

type basicInfo struct {
	Created, Accessed, Written, Changed int64
	Attributes, Padding                 uint32
}

// NTFS ChangeTime also changes when a writer restores LastWriteTime.
// A metadata validator avoids hashing many gigabytes before the first byte.
func version(f *os.File) (string, error) {
	// A Windows short name can refer to a private settings or activity file.
	if strings.Contains(filepath.Base(f.Name()), "~") {
		buf := make([]uint16, 32768)
		n, err := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &buf[0], uint32(len(buf)), 0)
		if err != nil || n >= uint32(len(buf)) || privateName(filepath.Base(windows.UTF16ToString(buf[:n]))) {
			return "", fs.ErrPermission
		}
	}
	var id windows.ByHandleFileInformation
	var b basicInfo
	defer runtime.KeepAlive(f)
	h := windows.Handle(f.Fd())
	if err := windows.GetFileInformationByHandle(h, &id); err != nil {
		return "", err
	}
	if id.FileAttributes&(ignored|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 || id.NumberOfLinks != 1 {
		return "", fs.ErrPermission
	}
	if err := windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&b)), uint32(unsafe.Sizeof(b))); err != nil {
		return "", err
	}
	hash := sha256.Sum256(fmt.Appendf(nil, "%d:%d:%d:%d:%d:%d:%d:%d", id.VolumeSerialNumber, id.FileIndexHigh, id.FileIndexLow, id.FileSizeHigh, id.FileSizeLow, b.Created, b.Written, b.Changed))
	return fmt.Sprintf("%x", hash[:16]), nil
}

func list(ctx context.Context, root *os.Root, name string) ([]entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d, err := openInside(root, name)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	info, err := d.Stat()
	if err != nil || !info.IsDir() {
		return nil, errors.New("not a directory")
	}
	entries, err := d.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	rows := make([]entry, 0, len(entries))
	for _, de := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !utf8.ValidString(de.Name()) || !validName(de.Name()) {
			continue
		}
		i, err := de.Info()
		if err != nil || !visible(i) {
			continue
		}
		row := entry{Name: i.Name(), Dir: i.IsDir(), Size: i.Size(), Modified: i.ModTime().UnixMilli()}
		if !row.Dir {
			path := de.Name()
			if name != "." {
				path = name + "/" + path
			}
			f, err := root.Open(path)
			if err != nil {
				continue
			}
			row.Version, err = version(f)
			f.Close()
			if err != nil {
				continue
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}
