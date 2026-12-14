package rclonedrive

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const fileListEverySeconds = 300

func declaredVerbs() []contracts.UIVerb {
	plugin := pluginDeclaration()
	family := plugin.Connector.Family()
	owner := plugin.Manifest.Kind
	verbs := []contracts.UIVerb{{Path: []string{family, "list"}, Owner: owner, ReadOnly: true}}
	for _, spec := range plugin.Connector.Operations() {
		verbs = append(verbs, contracts.UIVerb{Path: []string{family, spec.Name}, Owner: owner, ReadOnly: spec.Effect == contracts.EffectRead})
	}
	return verbs
}

func loadInterface(plugin contracts.Plugin) (contracts.UIBundle, error) {
	bundle, err := contracts.LoadUI(&plugin)
	if err != nil {
		return contracts.UIBundle{}, err
	}
	if err := bundle.CheckVerbs(declaredVerbs()); err != nil {
		return contracts.UIBundle{}, err
	}
	return bundle, nil
}

func mutatedUI(t *testing.T, from, to string) fs.FS {
	t.Helper()
	files := fstest.MapFS{}
	err := fs.WalkDir(uiRoot{}, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(uiRoot{}, name)
		if err != nil {
			return err
		}
		if name == contracts.UIDeclarationFile {
			text := string(data)
			if !strings.Contains(text, from) {
				t.Fatalf("ui.json holds no %q to mutate", from)
			}
			data = []byte(strings.Replace(text, from, to, 1))
		}
		files[name] = &fstest.MapFile{Data: data}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestTheInterfaceLoadsAndItsVerbsAreDeclared(t *testing.T) {
	plugin := pluginDeclaration()
	if err := contracts.ValidateUI(&plugin); err != nil {
		t.Fatal(err)
	}
	if _, err := loadInterface(plugin); err != nil {
		t.Fatal(err)
	}
}

func bindingWithVerb(block *contracts.UIBlock, verb string) *contracts.UIBinding {
	if block.Bind != nil && slices.Equal(block.Bind.Verb, []string{"drive", verb}) {
		return block.Bind
	}
	for index := range block.Children {
		if found := bindingWithVerb(&block.Children[index], verb); found != nil {
			return found
		}
	}
	return nil
}

func TestTheFileListRefreshesOnItsDeclaredPeriod(t *testing.T) {
	bundle, err := loadInterface(pluginDeclaration())
	if err != nil {
		t.Fatal(err)
	}
	for index := range bundle.Declaration.Views {
		binding := bindingWithVerb(&bundle.Declaration.Views[index].Root, operationLs)
		if binding == nil {
			continue
		}
		if binding.Refresh.EverySeconds != fileListEverySeconds {
			t.Fatalf("drive ls refreshes every %d seconds, want %d", binding.Refresh.EverySeconds, fileListEverySeconds)
		}
		return
	}
	t.Fatal("no view binds drive ls")
}

func TestTheInterfaceRefusesABrokenDeclaration(t *testing.T) {
	cases := []struct {
		name string
		from string
		to   string
		want error
	}{
		{name: "invalid ui.json", from: "{", to: "{{", want: contracts.ErrUIDeclaration},
		{name: "unknown text key", from: `"rclonedrive.ui.rail.drive"`, to: `"rclonedrive.ui.rail.missing"`, want: contracts.ErrUIText},
		{name: "view not declared", from: `"opens": "rclone-drive.drives"`, to: `"opens": "rclone-drive.nope"`, want: contracts.ErrUIOpens},
		{name: "binding reads an undeclared verb", from: `"ls"]`, to: `"nope"]`, want: contracts.ErrUIVerb},
		{name: "binding reads a writing verb", from: `"ls"]`, to: `"write"]`, want: contracts.ErrUIWrite},
		{name: "binding refreshes too often", from: `"everySeconds": 300`, to: `"everySeconds": 1`, want: contracts.ErrUIBinding},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plugin := pluginDeclaration()
			plugin.UI = mutatedUI(t, tc.from, tc.to)
			if _, err := loadInterface(plugin); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
