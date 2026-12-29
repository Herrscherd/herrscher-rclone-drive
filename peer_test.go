package rclonedrive

import (
	"errors"
	"maps"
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

func TestAWrongPeerFolderStopsThePeerAndNothingElse(t *testing.T) {
	for _, raw := range []string{"/abs", "../up", "Depot/../../x", `a\b`, "a//b"} {
		config := connector.Config{Kind: kindGoogleDrive, Settings: contracts.PluginConfig{Settings: map[string]string{settingPeerFolder: raw}}}
		if _, err := peer(t.Context(), config, nil); !errors.Is(err, driveapi.ErrInvalidFolder) {
			t.Errorf("peer-folder %q: err = %v, want ErrInvalidFolder", raw, err)
		}
		if _, err := build(t.Context(), config, nil); err != nil {
			t.Errorf("peer-folder %q: the operations are refused with %v", raw, err)
		}
	}
}

func TestThePeerFolderNeverReachesTheRcloneConfiguration(t *testing.T) {
	const offered = "Depot-of-the-peers"
	settings := map[string]string{settingPeerFolder: offered, settingAccessKey: "AKID", settingAccount: "account", settingRegion: "region", settingUsername: "someone"}
	typed := maps.Clone(settings)
	typed[rcloneTypeSetting] = kindS3
	configs := []connector.Config{{Kind: kindS3, Settings: contracts.PluginConfig{Settings: typed}}}
	for _, kind := range []string{kindS3, kindR2} {
		configs = append(configs, connector.Config{Kind: kind, Settings: contracts.PluginConfig{Settings: settings}})
	}
	for _, config := range configs {
		config.Instance = mustName(t, "drive")
		drive, err := build(t.Context(), config, keptSecrets{settingSecret: "topsecret"})
		if err != nil {
			t.Fatalf("%s: %v", config.Kind, err)
		}
		env := strings.Join(drive.runner.env, "\n")
		if !strings.Contains(env, "AKID") {
			t.Fatalf("%s: the configuration of rclone lacks the access key:\n%s", config.Kind, env)
		}
		if strings.Contains(env, offered) {
			t.Errorf("%s: the configuration of rclone holds the peer folder:\n%s", config.Kind, env)
		}
	}
}
