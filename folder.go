package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ncruces/zenity"
)

type folderPicker func(string) (string, error)

func browseFolder(start string) (string, error) {
	opts := []zenity.Option{zenity.Title("Choose a folder to share"), zenity.Directory()}
	if start != "" {
		if path, err := filepath.Abs(start); err == nil {
			opts = append(opts, zenity.Filename(path))
		}
	}
	dir, err := zenity.SelectFile(opts...)
	if errors.Is(err, zenity.ErrCanceled) {
		return "", nil
	}
	return dir, err
}

func folderSuggestion(override, saved string) string {
	if override != "" {
		return override
	}
	if saved != "" {
		return saved
	}
	return downloadsFolder()
}

func chooseFolder(in *bufio.Reader, prefs preferences, override string, pick folderPicker) (*os.Root, error) {
	suggested := folderSuggestion(override, prefs.folder)
	fmt.Println(ui.section("Shared folder"))
	fmt.Println(ui.note("Anyone with the link can download files here and in all subfolders."))
	var options []string
	if suggested != "" {
		fmt.Println(ui.field("Suggested", ui.paint(sky, clean(suggested, 0))))
		options = append(options, ui.key("Enter", "Use this folder"))
	}
	if pick != nil {
		options = append(options, ui.key("B", "Browse"))
	}
	options = append(options, "Type or paste a path")
	for {
		answer, err := ask(in, ui.prompt(options...))
		if err != nil {
			return nil, err
		}
		if pick != nil && strings.EqualFold(answer, "b") {
			answer, err = pick(suggested)
			if err != nil {
				fmt.Println(ui.warn("Folder picker unavailable. Type or paste a path instead."))
				continue
			}
			if answer == "" {
				continue // Cancel never accepts the suggestion.
			}
		}
		if answer == "" {
			answer = suggested
		}
		folder, err := sharePath(answer)
		var root *os.Root
		if err == nil {
			root, err = os.OpenRoot(folder)
		}
		if err != nil {
			fmt.Println(ui.fail("Cannot open that directory."), clean(err.Error(), 0))
			continue
		}
		fmt.Println(ui.ok(ui.paint(mint, clean(root.Name(), 0))))
		if pick != nil && prefs.ini != "" && override == "" && answer != suggested && folder != suggested {
			save, err := ask(in, ui.prompt("Suggest this folder next time?", ui.key("Y", "Yes"), ui.key("Enter", "Just once")))
			if err != nil {
				root.Close()
				return nil, err
			}
			if strings.EqualFold(save, "y") {
				if err := saveFolder(prefs.ini, folder); err != nil {
					fmt.Println(ui.warn("Could not save the folder. Using it just this time."))
				}
			}
		}
		return root, nil
	}
}
