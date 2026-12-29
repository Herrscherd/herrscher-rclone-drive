package driveapi

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Folder is a checked folder path relative to the offered folder: a parsed path, or the offered folder itself through [OfferedFolder]. The zero Folder is neither.
type Folder struct {
	path string
	root bool
}

// OfferedFolder is the offered folder itself, the root every other Folder is relative to, which a deposit may name.
func OfferedFolder() Folder { return Folder{root: true} }

// ParseFolder checks a folder path relative to the offered folder: slash separated valid UTF-8, not absolute, with no backslash, control character, or empty, . or .. segment. The empty path is refused, use [OfferedFolder] for the root.
func ParseFolder(raw string) (Folder, error) {
	if reason := folderFault(raw); reason != "" {
		return Folder{}, fmt.Errorf("%w: %s", ErrInvalidFolder, reason)
	}
	return Folder{path: raw}, nil
}

// String renders the folder path relative to the offered folder, empty for the offered folder itself.
func (f Folder) String() string { return f.path }

// Valid reports whether the folder was parsed or is the offered folder: a [Depositor] refuses the zero Folder, which renders like the offered folder.
func (f Folder) Valid() bool { return f.root || f.path != "" }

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

// ParseFileName checks a file name: one segment of valid UTF-8 with no slash, backslash or control character, and not . or ..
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
	case !utf8.ValidString(raw):
		return "holds invalid UTF-8"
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
