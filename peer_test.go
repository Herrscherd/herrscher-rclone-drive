package rclonedrive

import (
	"errors"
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

func TestAnUploadThatNeverStartedIsUnsentAndAStartedOneIsUnknown(t *testing.T) {
	cause := errors.New("the upload failed")
	for _, tc := range []struct {
		name    string
		started bool
		want    error
		absent  error
	}{
		{name: "never started", want: connector.ErrUnsent, absent: driveapi.ErrOutcomeUnknown},
		{name: "started", started: true, want: driveapi.ErrOutcomeUnknown, absent: connector.ErrUnsent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := uploadFailure(tc.started, cause)
			if !errors.Is(err, tc.want) || errors.Is(err, tc.absent) || !errors.Is(err, cause) {
				t.Fatalf("err = %v, want %v, its cause and not %v", err, tc.want, tc.absent)
			}
		})
	}
}
