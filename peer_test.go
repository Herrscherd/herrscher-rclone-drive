package rclonedrive

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/Herrscherd/herrscher-rclone-drive/driveapi"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"
)

func mustFolder(t *testing.T, raw string) driveapi.Folder {
	t.Helper()
	folder, err := driveapi.ParseFolder(raw)
	if err != nil {
		t.Fatal(err)
	}
	return folder
}

func mustFileName(t *testing.T, raw string) driveapi.FileName {
	t.Helper()
	name, err := driveapi.ParseFileName(raw)
	if err != nil {
		t.Fatal(err)
	}
	return name
}

func TestAPeerIsRefusedWithoutAnOfferedFolder(t *testing.T) {
	_, err := peer(t.Context(), connector.Config{Kind: kindS3}, nil)
	if !errors.Is(err, driveapi.ErrNoOfferedFolder) {
		t.Fatalf("peer without peer-folder: err = %v, want ErrNoOfferedFolder", err)
	}
}

func TestAPeerFolderIsAPathInsideTheDrive(t *testing.T) {
	for _, raw := range []string{"/abs", "../up", "Depot/../../x", `a\b`, "a//b"} {
		config := connector.Config{Kind: kindS3, Settings: contracts.PluginConfig{Settings: map[string]string{settingPeerFolder: raw}}}
		if err := checkPeerFolder(config); !errors.Is(err, driveapi.ErrInvalidFolder) {
			t.Errorf("peer-folder %q: err = %v, want ErrInvalidFolder", raw, err)
		}
	}
	config := connector.Config{Kind: kindS3, Settings: contracts.PluginConfig{Settings: map[string]string{settingPeerFolder: "Depot/Partage"}}}
	if err := checkPeerFolder(config); err != nil {
		t.Fatalf("peer-folder Depot/Partage: err = %v, want none", err)
	}
}

func TestAnnouncedSizeIsTheOnlyLengthAccepted(t *testing.T) {
	cases := []struct {
		name    string
		content string
		size    int64
		kept    bool
	}{
		{name: "exact", content: "abc", size: 3, kept: true},
		{name: "empty", content: "", size: 0, kept: true},
		{name: "longer", content: "abcd", size: 3},
		{name: "shorter", content: "ab", size: 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			content := &sizedReader{body: io.LimitReader(strings.NewReader(tc.content), tc.size+1), want: tc.size}
			_, err := io.ReadAll(content)
			if tc.kept != (err == nil) || content.broken == tc.kept {
				t.Fatalf("read err = %v, broken = %v; want kept = %v", err, content.broken, tc.kept)
			}
			if !tc.kept && !errors.Is(err, errContentSize) {
				t.Fatalf("read err = %v, want errContentSize", err)
			}
		})
	}
}
