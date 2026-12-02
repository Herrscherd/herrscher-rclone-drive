package rclonedrive

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

//go:embed locales
var localeFS embed.FS

type localeRoot struct{}

func (localeRoot) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	file, err := localeFS.Open(path.Join("locales", name))
	if err != nil {
		return nil, fmt.Errorf("rclone drive locales: %w", err)
	}
	return file, nil
}

type listing struct {
	Truncated bool `json:"truncated"`
}

func listText(view contracts.TextView) (string, error) {
	var items []Item
	if err := json.Unmarshal(view.Data, &items); err != nil {
		return "", err
	}
	var cut listing
	if len(view.Meta) > 0 {
		if err := json.Unmarshal(view.Meta, &cut); err != nil {
			return "", err
		}
	}
	if len(items) == 0 {
		return view.Text("rclonedrive.ls.empty", map[string]any{"Drive": view.Target.String(), "Path": view.Path(paramPath).String()}), nil
	}
	lines := make([]string, 0, len(items)+1)
	for index := range items {
		lines = append(lines, itemLine(&items[index]))
	}
	if cut.Truncated {
		lines = append(lines, view.Text("rclonedrive.ls.truncated", map[string]any{"Limit": ListEntries}))
	}
	return strings.Join(lines, "\n"), nil
}

func itemLine(item *Item) string {
	if item.IsDir {
		return item.Name + "/"
	}
	return fmt.Sprintf("%s  %d  %s", item.Name, item.Size, item.ModTime.UTC().Format(time.RFC3339))
}
