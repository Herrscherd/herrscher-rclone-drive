package rclonedrive

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"

	"github.com/Herrscherd/herrscher-rclone-drive/driveapi"
	"github.com/Herrscherd/herrscher-rclone-drive/internal/gdrive"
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

func keyOf(err error) string {
	failure, ok := errors.AsType[*messageError](err)
	if !ok {
		return ""
	}
	return failure.key
}

func TestAnOutcomeUnknownKeepsItsMessage(t *testing.T) {
	err := driveFailure(fmt.Errorf("%w: %w", driveapi.ErrOutcomeUnknown, &gdrive.StatusError{Op: "the permissions", Code: http.StatusUnauthorized}))
	if !errors.Is(err, driveapi.ErrOutcomeUnknown) {
		t.Fatalf("err = %v, want ErrOutcomeUnknown kept", err)
	}
	if strings.Contains(err.Error(), "sign in") {
		t.Fatalf("err = %q, the sign-in message replaced the outcome", err)
	}
}

func TestTheDriveFailuresKeepTheirCauseAndAKey(t *testing.T) {
	refused := &gdrive.StatusError{Op: "the permissions", Code: http.StatusInternalServerError}
	if err := driveFailure(refused); keyOf(err) != keyDriveRefused || !errors.Is(err, refused) {
		t.Fatalf("500: err = %v, want keyDriveRefused with its cause", err)
	}
	if err := driveFailure(&gdrive.StatusError{Op: "the permissions", Code: http.StatusUnauthorized}); keyOf(err) != keyReconnect {
		t.Fatalf("401: err = %v, want keyReconnect", err)
	}
	if err := driveFailure(&gdrive.NoAnswerError{Op: "the permissions", Cause: io.EOF}); keyOf(err) != keyDriveNoAnswer || !errors.Is(err, io.EOF) {
		t.Fatalf("no answer: err = %v, want keyDriveNoAnswer with its cause", err)
	}
	if err := driveFailure(gdrive.ErrTooManyPages); keyOf(err) != keyDriveTooManyPages || !errors.Is(err, gdrive.ErrTooManyPages) {
		t.Fatalf("pages: err = %v, want keyDriveTooManyPages", err)
	}
	badAddress := &gdrive.StatusError{Op: "the grant", Code: http.StatusBadRequest}
	err := driveFailure(fmt.Errorf("%w: %w", &driveapi.AddressRefusedError{Address: "bob@example.test"}, badAddress))
	if keyOf(err) != keyShareRefused || !strings.Contains(err.Error(), "bob@example.test") || !strings.Contains(err.Error(), "400") || !errors.Is(err, badAddress) {
		t.Fatalf("400: err = %v, want keyShareRefused naming the address and 400", err)
	}
	forbidden := &gdrive.StatusError{Op: "the grant", Code: http.StatusForbidden}
	err = driveFailure(fmt.Errorf("%w: %w", &driveapi.AddressRefusedError{Address: "bob@example.test"}, forbidden))
	if keyOf(err) != keyShareForbidden || !strings.Contains(err.Error(), "bob@example.test") || !strings.Contains(err.Error(), "403") || !errors.Is(err, forbidden) {
		t.Fatalf("403: err = %v, want keyShareForbidden naming the address and 403", err)
	}
}

func TestTheConfigDumpIsReadUpToItsBound(t *testing.T) {
	fits := &boundedBuffer{limit: 4}
	if _, err := fits.Write([]byte("abcd")); err != nil {
		t.Fatal(err)
	}
	if data, err := fits.result(); err != nil || string(data) != "abcd" {
		t.Fatalf("fits: data = %q, err = %v, want the whole dump", data, err)
	}
	over := &boundedBuffer{limit: 4}
	if _, err := over.Write([]byte("abcdef")); err != nil {
		t.Fatal(err)
	}
	if data, err := over.result(); keyOf(err) != keyDumpTooLarge || data != nil {
		t.Fatalf("over: data = %q, err = %v, want keyDumpTooLarge and no partial dump", data, err)
	}
}

func TestAnUnshareFailureIsTranslatedLikeAShare(t *testing.T) {
	if err := unshareError(&gdrive.StatusError{Op: "the permissions", Code: http.StatusUnauthorized}); keyOf(err) != keyReconnect {
		t.Fatalf("err = %v, want keyReconnect", err)
	}
}
