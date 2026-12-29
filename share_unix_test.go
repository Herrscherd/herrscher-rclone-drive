//go:build !windows

package rclonedrive

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Herrscherd/herrscher-contracts/connector"

	"github.com/Herrscherd/herrscher-rclone-drive/driveapi"
	"github.com/Herrscherd/herrscher-rclone-drive/internal/fakerclone"
	"github.com/Herrscherd/herrscher-rclone-drive/internal/gdrive"
)

const shareFile = "a.md"

type googleStub struct {
	mu            sync.Mutex
	link          string
	hits          int
	posts         int
	authorization []string
}

func (g *googleStub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.hits++
	g.authorization = append(g.authorization, r.Header.Get("Authorization"))
	switch {
	case r.Method == http.MethodPost:
		g.posts++
		answerBody(w, "{}")
	case strings.HasSuffix(r.URL.Path, "/permissions"):
		answerBody(w, `{"permissions":[]}`)
	default:
		answerBody(w, `{"webViewLink":"`+g.link+`"}`)
	}
}

func answerBody(w http.ResponseWriter, body string) {
	if _, err := io.WriteString(w, body); err != nil {
		return
	}
}

type shareSetup struct {
	fake   fakerclone.Rclone
	stub   *googleStub
	share  *peerShare
	server *httptest.Server
}

func newShareSetup(t *testing.T) shareSetup {
	t.Helper()
	fake := fakerclone.Install(t)
	fake.Put(t, "gdrive", "Depot/"+shareFile, "hello")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "rclone.conf"), []byte("[gdrive]\ntype = drive\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stub := &googleStub{link: "https://drive.google.com/file/d/id-a.md/view"}
	server := httptest.NewServer(stub)
	t.Cleanup(server.Close)
	drive := browserDrive(t, dir)
	return shareSetup{fake: fake, stub: stub, share: &peerShare{drive: drive, offered: "Depot", endpoint: server.URL}, server: server}
}

func shareOf(t *testing.T, share *peerShare, ref string, addresses ...string) (driveapi.Shared, error) {
	t.Helper()
	file := driveapi.StoredFile{Ref: ref}
	request, err := driveapi.ParseShareRequest(file, addresses)
	if err != nil {
		t.Fatal(err)
	}
	return share.Share(t.Context(), request)
}

func TestAShareUsesTheTokenRcloneHoldsAndGivesTheLinkAndTheGrants(t *testing.T) {
	setup := newShareSetup(t)
	shared, err := shareOf(t, setup.share, shareFile, "bob@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if shared.Link != setup.stub.link || len(shared.Grants) != 1 || shared.Grants[0].Address != "bob@example.test" {
		t.Fatalf("shared = %+v, want the link and bob", shared)
	}
	for _, header := range setup.stub.authorization {
		if header != "Bearer "+fakerclone.SignInProof {
			t.Fatalf("authorization = %q, want the token rclone holds", header)
		}
	}
}

func TestAFileOutsideTheOfferedFolderIsRefusedBeforeAnyCall(t *testing.T) {
	setup := newShareSetup(t)
	_, err := shareOf(t, setup.share, "../secret.md", "bob@example.test")
	if !errors.Is(err, driveapi.ErrInvalidFolder) {
		t.Fatalf("err = %v, want ErrInvalidFolder", err)
	}
	if setup.stub.hits != 0 {
		t.Fatalf("hits = %d, want none", setup.stub.hits)
	}
}

func TestAFolderIsNotShared(t *testing.T) {
	setup := newShareSetup(t)
	if err := os.MkdirAll(filepath.Join(setup.fake.Root, "gdrive", "Depot", "dossier"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := shareOf(t, setup.share, "dossier", "bob@example.test")
	if !errors.Is(err, errShareFolder) {
		t.Fatalf("err = %v, want errShareFolder", err)
	}
	if setup.stub.posts != 0 {
		t.Fatalf("posts = %d, want none", setup.stub.posts)
	}
}

func TestAFileWithoutLinkIsRefusedBeforeAnyWrite(t *testing.T) {
	setup := newShareSetup(t)
	setup.stub.link = ""
	_, err := shareOf(t, setup.share, shareFile, "bob@example.test")
	if !errors.Is(err, errShareNoLink) || !errors.Is(err, connector.ErrUnsent) {
		t.Fatalf("err = %v, want errShareNoLink, unsent", err)
	}
	if setup.stub.posts != 0 {
		t.Fatalf("posts = %d, want none", setup.stub.posts)
	}
}

func TestAnUnsafeLinkIsRefusedBeforeAnyWrite(t *testing.T) {
	setup := newShareSetup(t)
	setup.stub.link = "http://evil.example.test/x"
	_, err := shareOf(t, setup.share, shareFile, "bob@example.test")
	if !errors.Is(err, errShareLinkUnsafe) {
		t.Fatalf("err = %v, want errShareLinkUnsafe", err)
	}
	if setup.stub.posts != 0 {
		t.Fatalf("posts = %d, want none", setup.stub.posts)
	}
}

func TestAFileOfADriveWithoutItsTokenIsRefused(t *testing.T) {
	setup := newShareSetup(t)
	if err := os.WriteFile(setup.share.drive.runner.config, []byte("[other]\ntype = drive\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := shareOf(t, setup.share, shareFile, "bob@example.test")
	if !errors.Is(err, errNoAccessToken) {
		t.Fatalf("err = %v, want errNoAccessToken", err)
	}
}

func TestAReauthorisationIsAskedWhenTheDriveRefusesTheSignIn(t *testing.T) {
	setup := newShareSetup(t)
	unauthorized := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(unauthorized.Close)
	setup.share.endpoint = unauthorized.URL
	_, err := shareOf(t, setup.share, shareFile, "bob@example.test")
	if !errors.Is(err, connector.ErrUnsent) || !strings.Contains(err.Error(), "sign in") {
		t.Fatalf("err = %v, want a sign in request, unsent", err)
	}
}

func TestAnUnshareNeedsAStoredFileAndNamedAddresses(t *testing.T) {
	setup := newShareSetup(t)
	if err := setup.share.Unshare(t.Context(), driveapi.Shared{Grants: []driveapi.Grant{{Address: "bob@example.test"}}}); !errors.Is(err, driveapi.ErrInvalidStoredFile) {
		t.Errorf("no file: err = %v, want ErrInvalidStoredFile", err)
	}
	if err := setup.share.Unshare(t.Context(), driveapi.Shared{File: driveapi.StoredFile{Ref: shareFile}, Grants: []driveapi.Grant{{}}}); !errors.Is(err, driveapi.ErrInvalidAddress) {
		t.Errorf("empty address: err = %v, want ErrInvalidAddress", err)
	}
}

func TestAFileWithTheNameOfAnotherIsRefusedBeforeAnyWrite(t *testing.T) {
	setup := newShareSetup(t)
	t.Setenv("FAKE_RCLONE_DUP", shareFile)
	_, err := shareOf(t, setup.share, shareFile, "bob@example.test")
	if keyOf(err) != keyShareDuplicate {
		t.Fatalf("err = %v, want the duplicate-name refusal", err)
	}
	if setup.stub.posts != 0 {
		t.Fatalf("posts = %d, want none", setup.stub.posts)
	}
	err = setup.share.Unshare(t.Context(), driveapi.Shared{File: driveapi.StoredFile{Ref: shareFile}, Grants: []driveapi.Grant{{Address: "bob@example.test"}}})
	if keyOf(err) != keyUnsharePending {
		t.Fatalf("unshare err = %v, want the pending-removal message naming bob", err)
	}
}

func TestAFolderTooLongToCheckIsRefusedBeforeAnyWrite(t *testing.T) {
	setup := newShareSetup(t)
	for index := range shareNameLimit {
		setup.fake.Put(t, "gdrive", fmt.Sprintf("Depot/f%04d.md", index), "x")
	}
	_, err := shareOf(t, setup.share, shareFile, "bob@example.test")
	if keyOf(err) != keyShareUnchecked {
		t.Fatalf("err = %v, want the unchecked-folder refusal", err)
	}
	if setup.stub.posts != 0 {
		t.Fatalf("posts = %d, want none", setup.stub.posts)
	}
}

func TestAHomonymAboveTheFileIsRefusedBeforeAnyWrite(t *testing.T) {
	setup := newShareSetup(t)
	setup.fake.Put(t, "gdrive", "Depot/sub/a.md", "hello")
	t.Setenv("FAKE_RCLONE_DUP", "sub")
	_, err := shareOf(t, setup.share, "sub/a.md", "bob@example.test")
	if keyOf(err) != keyShareDuplicate {
		t.Fatalf("err = %v, want the duplicate-name refusal on a parent folder", err)
	}
	if setup.stub.posts != 0 {
		t.Fatalf("posts = %d, want none", setup.stub.posts)
	}
}

func TestAHomonymOfTheOfferedFolderIsRefusedBeforeAnyWrite(t *testing.T) {
	setup := newShareSetup(t)
	t.Setenv("FAKE_RCLONE_DUP", "Depot")
	_, err := shareOf(t, setup.share, shareFile, "bob@example.test")
	if keyOf(err) != keyShareDuplicate {
		t.Fatalf("err = %v, want the duplicate-name refusal on the offered folder", err)
	}
	if setup.stub.posts != 0 {
		t.Fatalf("posts = %d, want none", setup.stub.posts)
	}
}

func TestAnUnshareBlockedBeforeAnyRemovalNamesEveryAddress(t *testing.T) {
	grants := []driveapi.Grant{{Address: "bob@example.test"}, {Address: "carol@example.test"}}
	t.Run("homonym", func(t *testing.T) {
		setup := newShareSetup(t)
		t.Setenv("FAKE_RCLONE_DUP", shareFile)
		err := setup.share.Unshare(t.Context(), driveapi.Shared{File: driveapi.StoredFile{Ref: shareFile}, Grants: grants})
		assertUnshareBlocked(t, err, keyShareDuplicate)
	})
	t.Run("no token", func(t *testing.T) {
		setup := newShareSetup(t)
		if err := os.WriteFile(setup.share.drive.runner.config, []byte("[other]\ntype = drive\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		err := setup.share.Unshare(t.Context(), driveapi.Shared{File: driveapi.StoredFile{Ref: shareFile}, Grants: grants})
		assertUnshareBlocked(t, err, keyNoSignIn)
	})
}

func assertUnshareBlocked(t *testing.T, err error, causeKey string) {
	t.Helper()
	remaining, ok := errors.AsType[*gdrive.RemainingError](err)
	if keyOf(err) != keyUnsharePending || !ok {
		t.Fatalf("err = %v, want the pending-removal message naming the addresses", err)
	}
	if !strings.Contains(err.Error(), "bob@example.test, carol@example.test") {
		t.Fatalf("err = %q, want every address named", err)
	}
	if keyOf(remaining.Cause) != causeKey {
		t.Fatalf("cause = %v, want the cause %s kept", remaining.Cause, causeKey)
	}
}
