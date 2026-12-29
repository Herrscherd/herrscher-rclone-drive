package rclonedrive

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"

	"github.com/Herrscherd/herrscher-rclone-drive/driveapi"
)

func TestOnlyAGoogleDriveSharesAndTheOtherKindsRefuseBeforeAnyCall(t *testing.T) {
	for _, kind := range []string{kindS3, kindR2, kindDropbox, kindOneDrive, kindProton} {
		config := connector.Config{Kind: kind, Settings: peerSettings(kind)}
		value, err := peer(t.Context(), config, keptSecrets{settingSecret: "topsecret"})
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		sharer, ok := value.(driveapi.Sharer)
		if !ok {
			t.Fatalf("%s: peer = %T, want a driveapi.Sharer", kind, value)
		}
		request, err := driveapi.ParseShareRequest(driveapi.StoredFile{Ref: "Depot/a.md"}, []string{"bob@example.test"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sharer.Share(t.Context(), request); !errors.Is(err, driveapi.ErrSharingUnsupported) {
			t.Errorf("%s: Share err = %v, want ErrSharingUnsupported", kind, err)
		}
		if err := sharer.Unshare(t.Context(), driveapi.Shared{File: driveapi.StoredFile{Ref: "Depot/a.md"}}); !errors.Is(err, driveapi.ErrSharingUnsupported) {
			t.Errorf("%s: Unshare err = %v, want ErrSharingUnsupported", kind, err)
		}
	}
}

func TestAGoogleDriveDepositorIsAlsoASharer(t *testing.T) {
	config := connector.Config{Instance: mustName(t, "gdrive"), Kind: kindGoogleDrive, Dir: t.TempDir(), Settings: peerSettings(kindGoogleDrive)}
	value, err := peer(t.Context(), config, keptSecrets{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := value.(driveapi.Depositor); !ok {
		t.Errorf("peer = %T, want a driveapi.Depositor", value)
	}
	if _, ok := value.(driveapi.Sharer); !ok {
		t.Errorf("peer = %T, want a driveapi.Sharer", value)
	}
}

func TestALinkIsSharedOnlyWhenItIsHTTPSOnGoogle(t *testing.T) {
	for _, tc := range []struct {
		link string
		ok   bool
	}{
		{link: "https://drive.google.com/file/d/x/view", ok: true},
		{link: "https://docs.google.com/x", ok: true},
		{link: "http://drive.google.com/file/d/x/view"},
		{link: "https://google.com.example.test/x"},
		{link: "https://drive.example.test/x"},
		{link: ""},
	} {
		_, err := checkedLink(tc.link)
		if (err == nil) != tc.ok {
			t.Errorf("checkedLink(%q) err = %v, want ok = %v", tc.link, err, tc.ok)
		}
	}
}

func TestTheAccessTokenIsReadFromTheRemoteSectionOnly(t *testing.T) {
	dump := []byte(`{"other":{"token":"{\"access_token\":\"wrong\"}"},"gdrive":{"type":"drive","token":"{\"access_token\":\"right\",\"refresh_token\":\"r\"}"}}`)
	token, err := accessTokenOf(dump, "gdrive")
	if err != nil || token != "right" {
		t.Fatalf("token = %q, err = %v, want right", token, err)
	}
	for _, raw := range []string{`{}`, `{"gdrive":{"token":"{}"}}`, `{"gdrive":{"token":"{\"access_token\":\"\"}"}}`, `not json`} {
		if _, err := accessTokenOf([]byte(raw), "gdrive"); !errors.Is(err, errNoAccessToken) {
			t.Errorf("accessTokenOf(%s) err = %v, want errNoAccessToken", raw, err)
		}
	}
}

func TestAnErrorOfTheTokenNamesNoTokenValue(t *testing.T) {
	dump, err := json.Marshal(map[string]any{"gdrive": map[string]string{"token": "{not json"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = accessTokenOf(dump, "gdrive")
	if err == nil || strings.Contains(err.Error(), "not json") {
		t.Fatalf("err = %v, want a message without the token", err)
	}
}

func peerSettings(string) contracts.PluginConfig {
	return contracts.PluginConfig{Settings: map[string]string{settingPeerFolder: "Depot", settingAccessKey: "AKID", settingAccount: "account", settingUsername: "someone"}}
}
