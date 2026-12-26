package driveapi

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestAFolderRefusesEveryPathThatWouldLeaveTheOfferedRoot(t *testing.T) {
	for _, raw := range []string{"", "/", "/depots", "a/../b", "a/./b", "./a", "..", "a//b", "a/", `a\b`, "a\x00b", "a\nb"} {
		if _, err := ParseFolder(raw); !errors.Is(err, ErrInvalidFolder) {
			t.Errorf("ParseFolder(%q) err = %v, want ErrInvalidFolder", raw, err)
		}
	}
	for _, raw := range []string{"Herrscher", "Herrscher/depots", "rapports 2026/mai"} {
		folder, err := ParseFolder(raw)
		if err != nil || folder.String() != raw {
			t.Errorf("ParseFolder(%q) = %q, %v, want the same path", raw, folder.String(), err)
		}
	}
}

func TestAFileNameIsOneSegmentAndNeverEmpty(t *testing.T) {
	for _, raw := range []string{"", ".", "..", "a/b", "/a", "a/", `a\b`, "a\x00b"} {
		if _, err := ParseFileName(raw); !errors.Is(err, ErrInvalidFileName) {
			t.Errorf("ParseFileName(%q) err = %v, want ErrInvalidFileName", raw, err)
		}
	}
	name, err := ParseFileName("rapport 2026.pdf")
	if err != nil || name.String() != "rapport 2026.pdf" {
		t.Fatalf("ParseFileName = %q, %v, want the name", name.String(), err)
	}
}

func TestADepositNeedsEveryPart(t *testing.T) {
	folder := mustFolder(t, "Herrscher")
	name := mustFileName(t, "a.txt")
	content := strings.NewReader("abc")
	cases := map[string]func() (Deposit, error){
		"no folder":  func() (Deposit, error) { return NewDeposit(Folder{}, name, 3, content) },
		"no name":    func() (Deposit, error) { return NewDeposit(folder, FileName{}, 3, content) },
		"size -1":    func() (Deposit, error) { return NewDeposit(folder, name, -1, content) },
		"no content": func() (Deposit, error) { return NewDeposit(folder, name, 3, nil) },
	}
	for label, build := range cases {
		if _, err := build(); !errors.Is(err, ErrInvalidDeposit) {
			t.Errorf("%s: err = %v, want ErrInvalidDeposit", label, err)
		}
	}
	deposit, err := NewDeposit(folder, name, 0, content)
	if err != nil || deposit.Folder() != folder || deposit.Name() != name || deposit.Size() != 0 || deposit.Content() != content {
		t.Fatalf("NewDeposit with a zero size = %+v, %v, want the parts back", deposit, err)
	}
}

func TestTheOfferedRootIsADepositFolderAndTheZeroFolderIsNot(t *testing.T) {
	name := mustFileName(t, "a.txt")
	deposit, err := NewDeposit(OfferedFolder(), name, 0, strings.NewReader(""))
	if err != nil || deposit.Folder().String() != "" {
		t.Fatalf("a deposit into the offered root = %+v, %v, want it accepted", deposit, err)
	}
	if _, err := NewDeposit(Folder{}, name, 0, strings.NewReader("")); !errors.Is(err, ErrInvalidDeposit) {
		t.Fatalf("a deposit into the zero folder: err = %v, want ErrInvalidDeposit", err)
	}
	if _, err := ParseFolder(""); !errors.Is(err, ErrInvalidFolder) {
		t.Fatalf("ParseFolder(\"\") err = %v, want ErrInvalidFolder", err)
	}
}

func TestAStoredFileNeedsItsReference(t *testing.T) {
	if _, err := NewStoredFile(""); !errors.Is(err, ErrInvalidStoredFile) {
		t.Fatalf("NewStoredFile(\"\") err = %v, want ErrInvalidStoredFile", err)
	}
}

func TestAShareNeedsAFileAndANamedAddress(t *testing.T) {
	file := mustStoredFile(t, "Herrscher/a.txt")
	if _, err := ParseShareRequest(StoredFile{}, []string{"guest@example.org"}); !errors.Is(err, ErrInvalidStoredFile) {
		t.Errorf("no file: err = %v, want ErrInvalidStoredFile", err)
	}
	if _, err := ParseShareRequest(file, nil); !errors.Is(err, ErrNoAddress) {
		t.Errorf("no address: err = %v, want ErrNoAddress", err)
	}
	for _, address := range []string{"", "a b@example.org", "a\tb@example.org"} {
		if _, err := ParseShareRequest(file, []string{address}); !errors.Is(err, ErrInvalidAddress) {
			t.Errorf("address %q: err = %v, want ErrInvalidAddress", address, err)
		}
	}
	request, err := ParseShareRequest(file, []string{"guest@example.org"})
	if err != nil || request.File() != file || len(request.Addresses()) != 1 {
		t.Fatalf("ParseShareRequest = %+v, %v, want the file and its address", request, err)
	}
}

func TestASharedResultSurvivesAJSONRoundTripWithoutAnyLevel(t *testing.T) {
	file := mustStoredFile(t, "Herrscher/a.txt")
	shared := Shared{File: file, Link: "https://example.org/share", Grants: []Grant{{Address: "guest@example.org"}}}
	raw, err := json.Marshal(shared)
	if err != nil {
		t.Fatal(err)
	}
	var back Shared
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.File != shared.File || back.Link != shared.Link || len(back.Grants) != 1 || back.Grants[0] != shared.Grants[0] {
		t.Fatalf("round trip = %+v, want %+v", back, shared)
	}
	if strings.Contains(string(raw), "role") || strings.Contains(string(raw), "writer") {
		t.Fatalf("share JSON holds a level: %s", raw)
	}
}

func TestARefusedAddressNamesItAndMatchesItsSentinel(t *testing.T) {
	var err error = &AddressRefusedError{Address: "guest@example.org"}
	if !errors.Is(err, ErrAddressRefused) {
		t.Fatalf("errors.Is(%v, ErrAddressRefused) = false", err)
	}
	if !strings.Contains(err.Error(), "guest@example.org") {
		t.Fatalf("error %q does not name the refused address", err)
	}
}

func mustFolder(t *testing.T, raw string) Folder {
	t.Helper()
	folder, err := ParseFolder(raw)
	if err != nil {
		t.Fatal(err)
	}
	return folder
}

func mustFileName(t *testing.T, raw string) FileName {
	t.Helper()
	name, err := ParseFileName(raw)
	if err != nil {
		t.Fatal(err)
	}
	return name
}

func mustStoredFile(t *testing.T, ref string) StoredFile {
	t.Helper()
	file, err := NewStoredFile(ref)
	if err != nil {
		t.Fatal(err)
	}
	return file
}
