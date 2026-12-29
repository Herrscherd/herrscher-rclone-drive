package rclonedrive

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Herrscherd/herrscher-contracts/connector"
	"github.com/Herrscherd/herrscher-contracts/i18n"
	"github.com/Herrscherd/herrscher-contracts/i18n/i18ntest"
)

func TestTheCatalogHoldsEveryKeyTheConnectorNamesInEveryLanguage(t *testing.T) {
	i18ntest.Check(t, localeRoot{})
	catalog, err := i18n.NewCatalog(nil, localeRoot{})
	if err != nil {
		t.Fatal(err)
	}
	conn := Connector()
	keys := []string{"rclonedrive.ls.empty", "rclonedrive.ls.truncated", "rclonedrive.sign_in_starting", "rclonedrive.sign_in_link_note", "rclonedrive.health.remedy", keyContentSize, keyDepositTooLarge, keyShareFolder, keyShareNoID, keyShareNoLink, keyShareLinkUnsafe, keyNoSignIn, keyReconnect, keyUnsharePending, keyShareDuplicate, keyShareUnchecked, keyShareRefused, keyDriveRefused, keyDriveNoAnswer, keyDriveTooManyPages, keyShareForbidden, keyDumpTooLarge}
	for _, spec := range conn.Operations() {
		keys = append(keys, spec.Help)
		for _, param := range spec.Params {
			keys = append(keys, param.Help)
		}
	}
	for _, kind := range conn.Kinds() {
		keys = append(keys, kind.Help)
		for _, setting := range kind.Settings {
			keys = append(keys, setting.Help)
		}
	}
	for _, key := range keys {
		if !catalog.Has(key) {
			t.Errorf("the catalog has no message %q", key)
		}
	}
}

func listView(t *testing.T, items []Item) connector.TextView {
	t.Helper()
	raw, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	path, err := connector.ParseScopedPath("Neublox")
	if err != nil {
		t.Fatal(err)
	}
	return connector.TextView{
		Target: mustName(t, "gdrive"), Paths: map[string]connector.ScopedPath{paramPath: path}, Data: raw,
		Text: func(key string, params map[string]any) string { return fmt.Sprintf("%s %v", key, params) },
	}
}

func TestAListingReadsOneLinePerEntry(t *testing.T) {
	modified := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	text, err := listText(listView(t, []Item{{Name: "docs", IsDir: true}, {Name: "a.md", Size: 12, ModTime: modified}}))
	if err != nil || text != "docs/\na.md  12  2026-01-02T03:04:05Z" {
		t.Fatalf("listing = %q, %v", text, err)
	}
	empty, err := listText(listView(t, []Item{}))
	if err != nil || empty != "rclonedrive.ls.empty map[Drive:gdrive Path:Neublox]" {
		t.Fatalf("empty listing = %q, %v", empty, err)
	}
	exact, err := listText(listView(t, make([]Item, ListEntries)))
	if err != nil || strings.Contains(exact, "truncated") {
		t.Fatalf("a listing of exactly its limit says it was cut: %v", err)
	}
	cut := listView(t, []Item{{Name: "a.md"}})
	cut.Meta = json.RawMessage(`{"truncated":true}`)
	short, err := listText(cut)
	if err != nil || !strings.HasSuffix(short, fmt.Sprintf("rclonedrive.ls.truncated map[Limit:%d]", ListEntries)) {
		t.Fatalf("a listing cut short of its limit does not say so: %q, %v", short, err)
	}
}

func TestTheFoldersTheHostAnswersReadAsAListing(t *testing.T) {
	raw, err := json.Marshal([]connector.Scope{{Path: "Neublox", Name: "Neublox", IsDir: true}})
	if err != nil {
		t.Fatal(err)
	}
	view := listView(t, nil)
	view.Data = raw
	if text, err := listText(view); err != nil || text != "Neublox/" {
		t.Fatalf("scopes = %q, %v, want the folder as a listing line", text, err)
	}
}

func TestTheRefusalOfALargeDepositGivesTheCeilingInEachLanguage(t *testing.T) {
	catalog, err := i18n.NewCatalog(nil, localeRoot{})
	if err != nil {
		t.Fatal(err)
	}
	for language, want := range map[i18n.Language]string{i18n.English: "64 MiB", i18n.French: "64 Mio"} {
		text, err := catalog.Message(language, errDepositTooLarge.MessageKey(), errDepositTooLarge.MessageParams())
		if err != nil || !strings.Contains(text, want) {
			t.Errorf("%v refusal = %q, %v, want %q", language, text, err, want)
		}
	}
}
