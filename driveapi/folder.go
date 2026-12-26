package driveapi

import (
	"fmt"
	"strings"
	"unicode"
)

// Folder is a checked folder path of the drive, relative to its root, never empty.
type Folder struct {
	path string
}

// ParseFolder checks a folder path: relative, slash separated, with no empty, . or .. segment.
func ParseFolder(raw string) (Folder, error) {
	if reason := folderFault(raw); reason != "" {
		return Folder{}, fmt.Errorf("%w: %s", ErrInvalidFolder, reason)
	}
	return Folder{path: raw}, nil
}

// String renders the folder path.
func (f Folder) String() string { return f.path }

func folderFault(raw string) string {
	if strings.HasPrefix(raw, "/") {
		return "absolute"
	}
	return pathFault(raw)
}

// FileName is a checked name of one file inside a folder: a single segment, never empty, . or ..
type FileName struct {
	name string
}

// ParseFileName checks a file name: one segment with no slash, backslash or control character, and not . or ..
func ParseFileName(raw string) (FileName, error) {
	if reason := fileNameFault(raw); reason != "" {
		return FileName{}, fmt.Errorf("%w: %s", ErrInvalidFileName, reason)
	}
	return FileName{name: raw}, nil
}

// String renders the file name.
func (n FileName) String() string { return n.name }

func fileNameFault(raw string) string {
	if strings.Contains(raw, "/") {
		return "holds a slash"
	}
	return pathFault(raw)
}

func pathFault(raw string) string {
	switch {
	case raw == "":
		return "empty"
	case strings.ContainsRune(raw, '\\'):
		return "holds a backslash"
	case strings.ContainsFunc(raw, unicode.IsControl):
		return "holds a control character"
	}
	for segment := range strings.SplitSeq(raw, "/") {
		switch segment {
		case "":
			return "holds an empty segment"
		case ".", "..":
			return "holds a . or .. segment"
		}
	}
	return ""
}
