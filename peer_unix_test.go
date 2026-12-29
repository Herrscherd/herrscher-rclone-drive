//go:build !windows

package rclonedrive

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/Herrscherd/herrscher-rclone-drive/driveapi"
	"github.com/Herrscherd/herrscher-rclone-drive/internal/fakerclone"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"
)

const peerTestFolder = "Depot"

func peerS3Config(t *testing.T) connector.Config {
	t.Helper()
	config := s3Config(t)
	config.Settings.Settings[settingPeerFolder] = peerTestFolder
	return config
}

func depositorOf(t *testing.T, config connector.Config) driveapi.Depositor {
	t.Helper()
	value, err := peer(t.Context(), config, keptSecrets{settingSecret: "topsecret"})
	if err != nil {
		t.Fatal(err)
	}
	depositor, ok := value.(driveapi.Depositor)
	if !ok {
		t.Fatalf("peer = %T, want a driveapi.Depositor", value)
	}
	return depositor
}

func newDeposit(t *testing.T, folder, name, content string) driveapi.Deposit {
	t.Helper()
	offered, err := driveapi.ParseFolder(folder)
	if err != nil {
		t.Fatal(err)
	}
	fileName, err := driveapi.ParseFileName(name)
	if err != nil {
		t.Fatal(err)
	}
	deposit, err := driveapi.NewDeposit(offered, fileName, int64(len(content)), strings.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	return deposit
}

func waitUntil(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the fake rclone")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestADepositLandsInsideThePeerFolderAndNowhereAbove(t *testing.T) {
	fake := fakerclone.Install(t)
	fake.Put(t, "bucket", peerTestFolder+"/Dossier/keep.md", "")
	depositor := depositorOf(t, peerS3Config(t))

	stored, err := depositor.Deposit(t.Context(), newDeposit(t, "Dossier", "a.md", "hello"))
	if err != nil {
		t.Fatal(err)
	}
	if got := fake.Get(t, "bucket", peerTestFolder+"/Dossier/a.md"); got != "hello" {
		t.Fatalf("the peer folder holds %q, want hello", got)
	}
	if got := fake.Get(t, "bucket", "Dossier/a.md"); got != "" {
		t.Fatalf("a file landed above the peer folder: %q", got)
	}
	if stored.Ref != "Dossier/a.md" {
		t.Fatalf("stored reference = %q, want the path relative to the offered folder", stored.Ref)
	}
}

func TestAFolderIsSeenOnlyWhenItIsThere(t *testing.T) {
	fake := fakerclone.Install(t)
	fake.Put(t, "bucket", peerTestFolder+"/Dossier/keep.md", "")
	depositor := depositorOf(t, peerS3Config(t))

	present, err := depositor.FolderExists(t.Context(), mustFolder(t, "Dossier"))
	if err != nil || !present {
		t.Fatalf("Dossier exists = %v, %v; want true", present, err)
	}
	absent, err := depositor.FolderExists(t.Context(), mustFolder(t, "Absent"))
	if err != nil || absent {
		t.Fatalf("Absent exists = %v, %v; want false", absent, err)
	}
}

func TestADepositNeverOverwritesAFile(t *testing.T) {
	fake := fakerclone.Install(t)
	fake.Put(t, "bucket", peerTestFolder+"/Dossier/keep.md", "")
	depositor := depositorOf(t, peerS3Config(t))
	if _, err := depositor.Deposit(t.Context(), newDeposit(t, "Dossier", "a.md", "one")); err != nil {
		t.Fatal(err)
	}

	_, err := depositor.Deposit(t.Context(), newDeposit(t, "Dossier", "a.md", "two"))
	if !errors.Is(err, driveapi.ErrFileExists) || !errors.Is(err, connector.ErrUnsent) {
		t.Fatalf("second deposit: err = %v, want ErrFileExists before anything was sent", err)
	}
	if got := fake.Get(t, "bucket", peerTestFolder+"/Dossier/a.md"); got != "one" {
		t.Fatalf("the file holds %q, want the first content", got)
	}
}

func TestADepositNeverCreatesTheFolder(t *testing.T) {
	fake := fakerclone.Install(t)
	fake.Put(t, "bucket", peerTestFolder+"/keep.md", "")
	depositor := depositorOf(t, peerS3Config(t))

	_, err := depositor.Deposit(t.Context(), newDeposit(t, "Absent", "a.md", "x"))
	if !errors.Is(err, driveapi.ErrFolderAbsent) || !errors.Is(err, connector.ErrUnsent) {
		t.Fatalf("deposit into a missing folder: err = %v, want ErrFolderAbsent before anything was sent", err)
	}
	if got := fake.Get(t, "bucket", peerTestFolder+"/Absent/a.md"); got != "" {
		t.Fatalf("the missing folder was created with %q", got)
	}
}

func TestADriveOutOfReachIsUnsentAndABrokenUploadIsUnknownWithoutTheSecret(t *testing.T) {
	fake := fakerclone.Install(t)
	fake.Put(t, "bucket", peerTestFolder+"/Dossier/keep.md", "")
	t.Setenv(commandEnv, filepath.Join(t.TempDir(), "absent"))
	unstarted := depositorOf(t, peerS3Config(t))
	t.Setenv(commandEnv, fake.Command)
	started := depositorOf(t, peerS3Config(t))
	fake.Fail(t)

	_, err := unstarted.Deposit(t.Context(), newDeposit(t, "Dossier", "a.md", "x"))
	if !errors.Is(err, connector.ErrUnsent) || errors.Is(err, driveapi.ErrOutcomeUnknown) {
		t.Fatalf("before the start: err = %v, want unsent and not unknown", err)
	}
	if strings.Contains(err.Error(), "topsecret") {
		t.Fatalf("before the start: the error holds the secret: %v", err)
	}
	_, err = started.Deposit(t.Context(), newDeposit(t, "Dossier", "b.md", "x"))
	if !errors.Is(err, driveapi.ErrOutcomeUnknown) || errors.Is(err, connector.ErrUnsent) {
		t.Fatalf("after the start: err = %v, want outcome unknown and not unsent", err)
	}
	if strings.Contains(err.Error(), "topsecret") {
		t.Fatalf("after the start: the error holds the secret: %v", err)
	}
}

func TestAContentThatIsNotTheDepositAnnouncedIsNeverSent(t *testing.T) {
	broken := errors.New("the source broke")
	for _, tc := range []struct {
		name    string
		content io.Reader
		size    int64
		want    error
	}{
		{name: "longer", content: strings.NewReader("abcdef"), size: 3, want: errContentSize},
		{name: "shorter", content: strings.NewReader("abc"), size: 6, want: errContentSize},
		{name: "unreadable", content: iotest.ErrReader(broken), size: 6, want: broken},
		{name: "too large", content: strings.NewReader("abc"), size: CopyBytes + 1, want: errDepositTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := fakerclone.Install(t)
			fake.Put(t, "bucket", peerTestFolder+"/Dossier/keep.md", "")
			depositor := depositorOf(t, peerS3Config(t))
			deposit, err := driveapi.NewDeposit(mustFolder(t, "Dossier"), mustFileName(t, "a.md"), tc.size, tc.content)
			if err != nil {
				t.Fatal(err)
			}

			_, err = depositor.Deposit(t.Context(), deposit)
			if !errors.Is(err, tc.want) || !errors.Is(err, connector.ErrUnsent) {
				t.Fatalf("err = %v, want %v before anything was sent", err, tc.want)
			}
			if runs := strings.Join(fake.Runs(t), "\n"); strings.Contains(runs, "rcat") {
				t.Fatalf("rclone was asked to upload:\n%s", runs)
			}
		})
	}
}

func TestTheZeroFolderIsRefusedAndTheOfferedFolderIsSeen(t *testing.T) {
	fake := fakerclone.Install(t)
	fake.Put(t, "bucket", peerTestFolder+"/keep.md", "")
	depositor := depositorOf(t, peerS3Config(t))

	if _, err := depositor.FolderExists(t.Context(), driveapi.Folder{}); !errors.Is(err, driveapi.ErrInvalidFolder) {
		t.Fatalf("zero folder: err = %v, want ErrInvalidFolder", err)
	}
	present, err := depositor.FolderExists(t.Context(), driveapi.OfferedFolder())
	if err != nil || !present {
		t.Fatalf("offered folder exists = %v, %v; want true", present, err)
	}
}

func TestTheShortcutOptionReachesRcloneOnGoogleDrive(t *testing.T) {
	fake := fakerclone.Install(t)
	fake.Put(t, "gdrive", peerTestFolder+"/Dossier/keep.md", "")
	config := connector.Config{Instance: mustName(t, "gdrive"), Kind: kindGoogleDrive, Dir: t.TempDir(), Settings: contracts.PluginConfig{Settings: map[string]string{settingPeerFolder: peerTestFolder}}}
	depositor := depositorOf(t, config)
	if _, err := depositor.Deposit(t.Context(), newDeposit(t, "Dossier", "a.md", "x")); err != nil {
		t.Fatal(err)
	}
	if runs := strings.Join(fake.Runs(t), "\n"); !strings.Contains(runs, skipShortcutsEnv) {
		t.Fatalf("rclone runs lack %s:\n%s", skipShortcutsEnv, runs)
	}
}

type waitReportingContext struct {
	once  sync.Once
	waits chan struct{}
}

func (c *waitReportingContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waits) })
	return nil
}

func (*waitReportingContext) Deadline() (time.Time, bool) { return time.Time{}, false }

func (*waitReportingContext) Err() error { return nil }

func (*waitReportingContext) Value(any) any { return nil }

func TestADepositWaitsForTheOneUnderWayThenFindsItsFile(t *testing.T) {
	fake := fakerclone.Install(t)
	fake.Put(t, "bucket", peerTestFolder+"/Dossier/keep.md", "")
	hold := fake.HoldWrites(t)
	depositor := depositorOf(t, peerS3Config(t))
	first := newDeposit(t, "Dossier", "a.md", "one")
	result := make(chan error, 1)
	go func() {
		_, err := depositor.Deposit(t.Context(), first)
		result <- err
	}()
	waitUntil(t, hold.Started)
	before := len(fake.Runs(t))
	second := newDeposit(t, "Dossier", "a.md", "two")
	queued := make(chan error, 1)
	waiting := &waitReportingContext{waits: make(chan struct{})}
	go func() {
		_, err := depositor.Deposit(waiting, second)
		queued <- err
	}()
	select {
	case <-waiting.waits:
	case err := <-queued:
		t.Fatalf("queued deposit ended while another runs: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the queued deposit never waited for the lock")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	_, err := depositor.Deposit(ctx, newDeposit(t, "Dossier", "a.md", "three"))
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, connector.ErrUnsent) {
		t.Fatalf("deposit given up while another runs: err = %v, want the deadline before anything was sent", err)
	}
	if after := len(fake.Runs(t)); after != before {
		t.Fatalf("rclone wrote %d lines for the waiting deposits, want none", after-before)
	}
	hold.Release(t)
	if err := <-result; err != nil {
		t.Fatalf("first deposit: %v", err)
	}
	if err := <-queued; !errors.Is(err, driveapi.ErrFileExists) || !errors.Is(err, connector.ErrUnsent) {
		t.Fatalf("queued deposit: err = %v, want ErrFileExists before anything was sent", err)
	}
	if got := fake.Get(t, "bucket", peerTestFolder+"/Dossier/a.md"); got != "one" {
		t.Fatalf("the file holds %q, want the first content", got)
	}
}

func TestAFileThatCannotBeCheckedIsNeverOverwritten(t *testing.T) {
	fake := fakerclone.Install(t)
	fake.Put(t, "bucket", peerTestFolder+"/Dossier/a.md", "one")
	depositor := depositorOf(t, peerS3Config(t))
	fake.FailStat(t, "a.md")

	_, err := depositor.Deposit(t.Context(), newDeposit(t, "Dossier", "a.md", "two"))
	if !errors.Is(err, connector.ErrUnsent) || errors.Is(err, driveapi.ErrFileExists) || errors.Is(err, ErrNoSuchFile) {
		t.Fatalf("err = %v, want the failure of the check before anything was sent", err)
	}
	if got := fake.Get(t, "bucket", peerTestFolder+"/Dossier/a.md"); got != "one" {
		t.Fatalf("the file holds %q, want the first content", got)
	}
}

func TestTheZeroDepositIsRefusedBeforeRclone(t *testing.T) {
	fake := fakerclone.Install(t)
	depositor := depositorOf(t, peerS3Config(t))

	_, err := depositor.Deposit(t.Context(), driveapi.Deposit{})
	if !errors.Is(err, driveapi.ErrInvalidDeposit) || !errors.Is(err, connector.ErrUnsent) {
		t.Fatalf("err = %v, want ErrInvalidDeposit before anything was sent", err)
	}
	if runs := fake.Runs(t); len(runs) != 0 {
		t.Fatalf("rclone ran for the zero deposit: %v", runs)
	}
}

func TestANameIsHandedToRcloneAsItIs(t *testing.T) {
	folder := "-d{a}:*[x] "
	for _, name := range []string{"a:b.md", "*.md", "{x,y}.md", "-dash.md", "end "} {
		t.Run(name, func(t *testing.T) {
			fake := fakerclone.Install(t)
			fake.Put(t, "bucket", peerTestFolder+"/"+folder+"/keep.md", "")
			depositor := depositorOf(t, peerS3Config(t))
			if _, err := depositor.Deposit(t.Context(), newDeposit(t, folder, name, "")); err != nil {
				t.Fatal(err)
			}
			want := "rcat --size 0 -- bucket:" + peerTestFolder + "/" + folder + "/" + name
			if !slices.ContainsFunc(fake.Runs(t), func(run string) bool { return strings.HasSuffix(run, want) }) {
				t.Fatalf("rclone runs = %q, want one that ends with %q", fake.Runs(t), want)
			}
		})
	}
}
