package gdrive

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Herrscherd/herrscher-contracts/connector"

	"github.com/Herrscherd/herrscher-rclone-drive/driveapi"
)

const (
	testToken = "secret-token-value"
	testFile  = "file-1"
	testLink  = "https://drive.google.com/file/d/file-1/view"
)

type fakeDrive struct {
	mu                sync.Mutex
	token             string
	perms             []permission
	pageSize          int
	link              string
	redirectTo        string
	refuse            map[string]bool
	failPost          map[string]bool
	lose              map[string]bool
	loseIgnored       map[string]bool
	failDelete        map[string]bool
	forbid            map[string]bool
	vanished          map[string]bool
	failListAfterPost bool
	posted            bool
	hits              int
	postEmails        []string
	postQueries       []url.Values
	postRoles         []string
	deletedIDs        []string
}

func newFakeDrive(t *testing.T) (*fakeDrive, *Client) {
	t.Helper()
	fake := &fakeDrive{token: testToken, link: testLink, refuse: make(map[string]bool), failPost: make(map[string]bool), lose: make(map[string]bool), loseIgnored: make(map[string]bool), failDelete: make(map[string]bool), forbid: make(map[string]bool), vanished: make(map[string]bool)}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	client := New(testToken)
	client.Endpoint = server.URL
	return fake, client
}

func (f *fakeDrive) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hits++
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if f.redirectTo != "" {
		http.Redirect(w, r, f.redirectTo, http.StatusFound)
		return
	}
	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/permissions"):
		if f.failListAfterPost && f.posted {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		f.listPage(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/drive/v3/files/"):
		answerJSON(w, map[string]string{"webViewLink": f.link})
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/permissions"):
		f.grant(w, r)
	case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/permissions/"):
		f.revoke(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeDrive) listPage(w http.ResponseWriter, r *http.Request) {
	offset := 0
	if token := r.URL.Query().Get("pageToken"); token != "" {
		parsed, err := strconv.Atoi(token)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		offset = parsed
	}
	size := f.pageSize
	if size == 0 {
		size = len(f.perms)
	}
	end := min(offset+size, len(f.perms))
	page := struct {
		NextPageToken string       `json:"nextPageToken,omitempty"`
		Permissions   []permission `json:"permissions"`
	}{Permissions: f.perms[offset:end]}
	if end < len(f.perms) {
		page.NextPageToken = strconv.Itoa(end)
	}
	answerJSON(w, page)
}

func (f *fakeDrive) grant(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Role         string `json:"role"`
		EmailAddress string `json:"emailAddress"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	f.postEmails = append(f.postEmails, body.EmailAddress)
	f.postQueries = append(f.postQueries, r.URL.Query())
	f.postRoles = append(f.postRoles, body.Role)
	switch {
	case f.refuse[body.EmailAddress]:
		w.WriteHeader(http.StatusBadRequest)
		return
	case f.forbid[body.EmailAddress]:
		w.WriteHeader(http.StatusForbidden)
		return
	case f.failPost[body.EmailAddress]:
		w.WriteHeader(http.StatusInternalServerError)
		return
	case f.loseIgnored[body.EmailAddress]:
		dropConnection(w)
		return
	}
	f.perms = append(f.perms, permission{ID: fmt.Sprintf("p-%d", len(f.perms)+1), Type: userType, Role: readerRole, EmailAddress: body.EmailAddress})
	f.posted = true
	if f.lose[body.EmailAddress] {
		dropConnection(w)
		return
	}
	answerJSON(w, struct{}{})
}

func (f *fakeDrive) revoke(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	if f.failDelete[id] {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if f.vanished[id] {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	f.deletedIDs = append(f.deletedIDs, id)
	kept := f.perms[:0]
	for _, perm := range f.perms {
		if perm.ID != id {
			kept = append(kept, perm)
		}
	}
	f.perms = kept
	w.WriteHeader(http.StatusNoContent)
}

func dropConnection(w http.ResponseWriter) {
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		return
	}
	conn, _, err := hijacker.Hijack()
	if err != nil {
		return
	}
	if err := conn.Close(); err != nil {
		return
	}
}

func answerJSON(w http.ResponseWriter, body any) {
	if err := json.NewEncoder(w).Encode(body); err != nil {
		return
	}
}

func reader(id, email string) permission {
	return permission{ID: id, Type: userType, Role: readerRole, EmailAddress: email}
}

func writer(id, email string) permission {
	return permission{ID: id, Type: userType, Role: "writer", EmailAddress: email}
}

func share(t *testing.T, client *Client, addresses ...string) ([]driveapi.Grant, error) {
	t.Helper()
	return client.Share(t.Context(), testFile, addresses)
}

func grantsOf(grants []driveapi.Grant) []string {
	var addresses []string
	for _, grant := range grants {
		addresses = append(addresses, grant.Address)
	}
	return addresses
}

func TestAGrantIsAReaderWithNoNotificationAndSharedDrive(t *testing.T) {
	fake, client := newFakeDrive(t)
	grants, err := share(t, client, "bob@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if got := grantsOf(grants); len(got) != 1 || got[0] != "bob@example.test" {
		t.Fatalf("grants = %v, want bob", got)
	}
	query := fake.postQueries[0]
	if query.Get("sendNotificationEmail") != "false" || query.Get("supportsAllDrives") != "true" {
		t.Errorf("query = %v, want sendNotificationEmail=false and supportsAllDrives=true", query)
	}
	if len(fake.postRoles) != 1 || fake.postRoles[0] != readerRole {
		t.Errorf("roles sent = %v, want one reader", fake.postRoles)
	}
	if fake.perms[0].Role != readerRole || fake.perms[0].Type != userType {
		t.Errorf("permission = %+v, want a user reader", fake.perms[0])
	}
}

func TestAnAddressThatAlreadyHasAccessIsNeitherChangedNorGranted(t *testing.T) {
	fake, client := newFakeDrive(t)
	fake.perms = []permission{writer("p-1", "Ana@example.test")}
	grants, err := share(t, client, "ana@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if len(grants) != 0 || len(fake.postEmails) != 0 {
		t.Fatalf("grants = %v, posts = %v: an address with access must be left alone", grants, fake.postEmails)
	}
	if fake.perms[0].Role != "writer" {
		t.Errorf("role = %q, want the writer kept", fake.perms[0].Role)
	}
}

func TestEveryPageOfPermissionsIsReadBeforeAnyGrant(t *testing.T) {
	fake, client := newFakeDrive(t)
	fake.pageSize = 1
	fake.perms = []permission{reader("p-1", "dan@example.test"), reader("p-2", "eve@example.test"), reader("p-3", "carol@example.test")}
	grants, err := share(t, client, "carol@example.test", "bob@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if got := grantsOf(grants); len(got) != 1 || got[0] != "bob@example.test" {
		t.Fatalf("grants = %v, want only bob: carol is on the last page", got)
	}
}

func TestRepeatedAddressesCountOnce(t *testing.T) {
	fake, client := newFakeDrive(t)
	grants, err := share(t, client, "bob@example.test", "BOB@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.postEmails) != 1 || len(grants) != 1 {
		t.Fatalf("posts = %v, grants = %v: a repeated address is one grant", fake.postEmails, grants)
	}
}

func TestARefusedAddressIsNamedAndTheGrantsSoFarAreReturned(t *testing.T) {
	fake, client := newFakeDrive(t)
	fake.refuse["zoe@example.test"] = true
	grants, err := share(t, client, "bob@example.test", "zoe@example.test", "ann@example.test")
	var refused *driveapi.AddressRefusedError
	if !errors.As(err, &refused) || refused.Address != "zoe@example.test" {
		t.Fatalf("err = %v, want an AddressRefusedError naming zoe", err)
	}
	if got := grantsOf(grants); len(got) != 1 || got[0] != "bob@example.test" {
		t.Fatalf("grants = %v, want bob, the add that already happened", got)
	}
}

func TestALostAddResponseIsSettledByRereadingTheAccess(t *testing.T) {
	t.Run("the add happened", func(t *testing.T) {
		fake, client := newFakeDrive(t)
		fake.lose["bob@example.test"] = true
		grants, err := share(t, client, "bob@example.test")
		if err != nil {
			t.Fatalf("err = %v, want nil: the access is there", err)
		}
		if got := grantsOf(grants); len(got) != 1 || got[0] != "bob@example.test" {
			t.Fatalf("grants = %v, want bob", got)
		}
	})
	t.Run("the add did not happen", func(t *testing.T) {
		fake, client := newFakeDrive(t)
		fake.loseIgnored["bob@example.test"] = true
		grants, err := share(t, client, "bob@example.test")
		if err == nil || errors.Is(err, driveapi.ErrOutcomeUnknown) {
			t.Fatalf("err = %v, want the add to have failed, not an unknown outcome", err)
		}
		if len(grants) != 0 {
			t.Fatalf("grants = %v, want none", grantsOf(grants))
		}
	})
	t.Run("the reread fails too", func(t *testing.T) {
		fake, client := newFakeDrive(t)
		fake.lose["bob@example.test"] = true
		fake.failListAfterPost = true
		grants, err := share(t, client, "bob@example.test")
		if !errors.Is(err, driveapi.ErrOutcomeUnknown) {
			t.Fatalf("err = %v, want ErrOutcomeUnknown", err)
		}
		if got := grantsOf(grants); len(got) != 1 || got[0] != "bob@example.test" {
			t.Fatalf("grants = %v, want bob so the caller can take it back", got)
		}
	})
}

func TestAFailedAddIsNeverRetried(t *testing.T) {
	fake, client := newFakeDrive(t)
	fake.failPost["bob@example.test"] = true
	if _, err := share(t, client, "bob@example.test"); err == nil {
		t.Fatal("err = nil, want the failed add")
	}
	if len(fake.postEmails) != 1 {
		t.Fatalf("posts = %v, want the add tried once", fake.postEmails)
	}
}

func TestAFailureBeforeAnyWriteIsUnsent(t *testing.T) {
	fake, client := newFakeDrive(t)
	fake.token = "another-token"
	_, err := share(t, client, "bob@example.test")
	if !errors.Is(err, connector.ErrUnsent) {
		t.Fatalf("err = %v, want connector.ErrUnsent", err)
	}
	if len(fake.postEmails) != 0 {
		t.Fatalf("posts = %v, want none before the listing succeeded", fake.postEmails)
	}
}

func TestTheAccessTokenNeverAppearsInAnError(t *testing.T) {
	fake, client := newFakeDrive(t)
	fake.token = "another-token"
	_, err := share(t, client, "bob@example.test")
	if err == nil || strings.Contains(err.Error(), testToken) {
		t.Fatalf("err = %v, want an error without the token", err)
	}
}

func TestARedirectIsNotFollowedWithTheToken(t *testing.T) {
	fake, client := newFakeDrive(t)
	other := &fakeDrive{token: testToken, refuse: make(map[string]bool)}
	elsewhere := httptest.NewServer(other)
	t.Cleanup(elsewhere.Close)
	fake.redirectTo = elsewhere.URL + "/drive/v3/files/x/permissions"
	_, err := share(t, client, "bob@example.test")
	var status *StatusError
	if !errors.As(err, &status) || status.Code != http.StatusFound {
		t.Fatalf("err = %v, want the 302 returned as is", err)
	}
	if other.hits != 0 {
		t.Fatalf("the redirected host got %d requests, want none", other.hits)
	}
}

func TestLinkIsTheWebViewLinkOfTheFile(t *testing.T) {
	_, client := newFakeDrive(t)
	link, err := client.Link(t.Context(), testFile)
	if err != nil || link != testLink {
		t.Fatalf("link = %q, err = %v, want %q", link, err, testLink)
	}
}

func TestUnshareTakesBackOnlyTheDirectReadersWeGranted(t *testing.T) {
	fake, client := newFakeDrive(t)
	inherited := reader("p-4", "dan@example.test")
	inherited.Details = []detail{{Inherited: true}}
	fake.perms = []permission{reader("p-1", "bob@example.test"), writer("p-2", "carol@example.test"), inherited, reader("p-5", "erin@example.test")}
	err := client.Unshare(t.Context(), testFile, []string{"bob@example.test", "carol@example.test", "dan@example.test", "missing@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.deletedIDs) != 1 || fake.deletedIDs[0] != "p-1" {
		t.Fatalf("deleted = %v, want only p-1, bob's direct reader access", fake.deletedIDs)
	}
}

func TestAFailedRemovalDoesNotStopTheOthersAndNamesWhatRemains(t *testing.T) {
	fake, client := newFakeDrive(t)
	fake.perms = []permission{reader("p-1", "bob@example.test"), reader("p-2", "erin@example.test")}
	fake.failDelete["p-1"] = true
	err := client.Unshare(t.Context(), testFile, []string{"bob@example.test", "erin@example.test"})
	var remaining *RemainingError
	if !errors.As(err, &remaining) || len(remaining.Addresses) != 1 || remaining.Addresses[0] != "bob@example.test" {
		t.Fatalf("err = %v, want a RemainingError naming bob", err)
	}
	if len(fake.deletedIDs) != 1 || fake.deletedIDs[0] != "p-2" {
		t.Fatalf("deleted = %v, want erin removed after bob failed", fake.deletedIDs)
	}
}

func TestAGrantRefusedWithForbiddenNamesTheAddressAndTheCode(t *testing.T) {
	fake, client := newFakeDrive(t)
	fake.forbid["bob@example.test"] = true
	_, err := share(t, client, "bob@example.test")
	refused, ok := errors.AsType[*driveapi.AddressRefusedError](err)
	if !ok || refused.Address != "bob@example.test" {
		t.Fatalf("err = %v, want an AddressRefusedError naming bob", err)
	}
	status, ok := errors.AsType[*StatusError](err)
	if !ok || status.Code != http.StatusForbidden {
		t.Fatalf("err = %v, want the HTTP 403 of the grant", err)
	}
}

func TestAnAccessAlreadyGoneIsNotAFailure(t *testing.T) {
	fake, client := newFakeDrive(t)
	fake.perms = []permission{reader("p-1", "bob@example.test")}
	fake.vanished["p-1"] = true
	if err := client.Unshare(t.Context(), testFile, []string{"bob@example.test"}); err != nil {
		t.Fatalf("err = %v, want nil: the access is already gone", err)
	}
}

func TestUnshareOfNothingCallsNothing(t *testing.T) {
	fake, client := newFakeDrive(t)
	if err := client.Unshare(t.Context(), testFile, nil); err != nil {
		t.Fatal(err)
	}
	if fake.hits != 0 {
		t.Fatalf("hits = %d, want none", fake.hits)
	}
}

func TestAListingLongerThanThePageLimitIsRefusedBeforeAnyGrant(t *testing.T) {
	fake, client := newFakeDrive(t)
	fake.pageSize = 1
	for index := range 1001 {
		fake.perms = append(fake.perms, reader(fmt.Sprintf("p-%d", index), fmt.Sprintf("user%d@example.test", index)))
	}
	_, err := share(t, client, "bob@example.test")
	if !errors.Is(err, ErrTooManyPages) {
		t.Fatalf("err = %v, want ErrTooManyPages", err)
	}
	if fake.posted {
		t.Fatal("a grant was written although the permissions were not read in full")
	}
}
