//go:build !windows

package rclonedrive

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"

	"github.com/Herrscherd/herrscher-rclone-drive/internal/fakerclone"
)

const listingSample = `[{"name":"bravo","kind":"linked","folders":["Projets"],"default":"read","agents":{"agent-a":"write"}},{"name":"alpha","kind":"gdrive","default":"none"}]`

var (
	errPointerUnresolved = errors.New("ui pointer resolves in no value the verb emits")
	errNoSample          = errors.New("ui binding has no emitted value to check its pointers against")
)

func emittedValues(t *testing.T) map[string]any {
	t.Helper()
	fake := fakerclone.Install(t)
	fake.Put(t, "gdrive", "Neublox/a.md", "a")
	fake.Put(t, "gdrive", "Neublox/sub/b.md", "b")
	output, err := list(t.Context(), browserDrive(t, t.TempDir()), pathCall(t, "gdrive", "Neublox", 0))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := json.Marshal(output.Data)
	if err != nil {
		t.Fatal(err)
	}
	var drives []any
	if err := json.Unmarshal([]byte(listingSample), &drives); err != nil {
		t.Fatal(err)
	}
	var files []any
	if err := json.Unmarshal(entries, &files); err != nil {
		t.Fatal(err)
	}
	return map[string]any{"drive list": drives, "drive ls": files}
}

func resolvePointer(value any, pointer string) error {
	unescape := strings.NewReplacer("~1", "/", "~0", "~")
	for _, segment := range strings.Split(pointer[1:], "/") {
		key := unescape.Replace(segment)
		switch node := value.(type) {
		case map[string]any:
			next, found := node[key]
			if !found {
				return fmt.Errorf("%q: %w", pointer, errPointerUnresolved)
			}
			value = next
		case []any:
			index, isIndex := arrayIndex(key, len(node))
			if !isIndex {
				return fmt.Errorf("%q: %w", pointer, errPointerUnresolved)
			}
			value = node[index]
		default:
			return fmt.Errorf("%q: %w", pointer, errPointerUnresolved)
		}
	}
	return nil
}

func arrayIndex(segment string, length int) (int, bool) {
	if segment != "0" && (segment == "" || segment[0] == '0' || strings.Trim(segment, "0123456789") != "") {
		return 0, false
	}
	index, err := strconv.Atoi(segment)
	return index, err == nil && index < length
}

func checkParam(ref string, row any) error {
	pointer, isRow := strings.CutPrefix(ref, "$row/")
	if !isRow {
		return nil
	}
	return resolvePointer(row, "/"+pointer)
}

func checkBlock(block *contracts.UIBlock, row any, emitted map[string]any) error {
	if block.Bind == nil {
		return checkScope(block, row, emitted)
	}
	for name, ref := range block.Bind.Params {
		if err := checkParam(ref, row); err != nil {
			return fmt.Errorf("param %q: %w", name, err)
		}
	}
	verb := strings.Join(block.Bind.Verb, " ")
	rows, isRows := emitted[verb].([]any)
	if !isRows || len(rows) == 0 {
		return fmt.Errorf("%q: %w", verb, errNoSample)
	}
	for _, item := range rows {
		if err := checkScope(block, item, emitted); err != nil {
			return err
		}
	}
	return nil
}

func checkScope(block *contracts.UIBlock, row any, emitted map[string]any) error {
	for _, field := range block.Fields {
		if err := resolvePointer(row, field.Path); err != nil {
			return fmt.Errorf("field %q: %w", field.Path, err)
		}
	}
	for index := range block.Children {
		if err := checkBlock(&block.Children[index], row, emitted); err != nil {
			return err
		}
	}
	return nil
}

func checkPointers(bundle contracts.UIBundle, emitted map[string]any) error {
	for index := range bundle.Declaration.Views {
		view := &bundle.Declaration.Views[index]
		if err := checkBlock(&view.Root, nil, emitted); err != nil {
			return fmt.Errorf("view %s: %w", view.ID, err)
		}
	}
	return nil
}

func TestTheDeclaredPointersResolveInWhatTheVerbsEmit(t *testing.T) {
	bundle, err := loadInterface(pluginDeclaration())
	if err != nil {
		t.Fatal(err)
	}
	if err := checkPointers(bundle, emittedValues(t)); err != nil {
		t.Fatal(err)
	}
}

func TestTheDeclaredPointersRefuseAWrongKey(t *testing.T) {
	cases := []struct {
		name string
		from string
		to   string
	}{
		{name: "ls column reads a key the verb does not emit", from: `"path": "/Name"`, to: `"path": "/name"`},
		{name: "drive param reads the listing in the wrong case", from: `"$row/name"`, to: `"$row/Name"`},
		{name: "modified time read under another key", from: `"/ModTime"`, to: `"/Modified"`},
		{name: "card kind read under another key", from: `"path": "/kind"`, to: `"path": "/Kind"`},
	}
	emitted := emittedValues(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plugin := pluginDeclaration()
			plugin.UI = mutatedUI(t, tc.from, tc.to)
			bundle, err := loadInterface(plugin)
			if err != nil {
				t.Fatal(err)
			}
			if err := checkPointers(bundle, emitted); !errors.Is(err, errPointerUnresolved) {
				t.Fatalf("got %v, want %v", err, errPointerUnresolved)
			}
		})
	}
}

func TestResolvePointerDescendsIntoArrays(t *testing.T) {
	var rows []any
	if err := json.Unmarshal([]byte(listingSample), &rows); err != nil {
		t.Fatal(err)
	}
	if err := resolvePointer(rows[0], "/folders/0"); err != nil {
		t.Fatalf("/folders/0 does not resolve on the operator entry: %v", err)
	}
	for _, pointer := range []string{"/folders/1", "/folders/00", "/folders/-1", "/folders/x"} {
		if err := resolvePointer(rows[0], pointer); !errors.Is(err, errPointerUnresolved) {
			t.Fatalf("%s got %v, want %v", pointer, err, errPointerUnresolved)
		}
	}
	if err := resolvePointer(rows[1], "/folders/0"); !errors.Is(err, errPointerUnresolved) {
		t.Fatalf("/folders/0 on the minimal entry got %v, want %v", err, errPointerUnresolved)
	}
}
