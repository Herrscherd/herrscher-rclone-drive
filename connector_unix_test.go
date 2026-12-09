//go:build !windows

package rclonedrive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connectortest"

	"github.com/Herrscherd/herrscher-rclone-drive/internal/fakerclone"
	"github.com/Herrscherd/herrscher-rclone-drive/internal/filelock"
)

func browserDrive(t *testing.T, dir string) *remote {
	t.Helper()
	drive, err := build(t.Context(), contracts.ConnectorConfig{Instance: mustName(t, "gdrive"), Kind: kindGoogleDrive, Dir: dir}, keptSecrets{})
	if err != nil {
		t.Fatal(err)
	}
	return drive
}

func pathCall(t *testing.T, name, raw string, maxBytes int64) contracts.OperationCall {
	t.Helper()
	path, err := contracts.ParseScopedPath(raw)
	if err != nil {
		t.Fatal(err)
	}
	return contracts.OperationCall{Target: mustName(t, name), Paths: map[string]contracts.ScopedPath{paramPath: path}, MaxBytes: maxBytes}
}

func readAll(t *testing.T, output contracts.OperationOutput, err error) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	content, readErr := io.ReadAll(output.Stream)
	if closeErr := output.Stream.Close(); readErr != nil || closeErr != nil {
		t.Fatalf("stream: %v, %v", readErr, closeErr)
	}
	return string(content)
}

func s3Config(t *testing.T) contracts.ConnectorConfig {
	t.Helper()
	return contracts.ConnectorConfig{Instance: mustName(t, "bucket"), Kind: kindS3, Dir: t.TempDir(), Settings: contracts.PluginConfig{Settings: map[string]string{settingAccessKey: "AKID"}}}
}

func TestTheConnectorNeverReturnsTheSecretOfAKeyDrive(t *testing.T) {
	fake := fakerclone.Install(t)
	fake.Put(t, "bucket", "a.md", "x")
	source := contracts.OperationCall{Target: mustName(t, "bucket"), Sources: map[string]io.Reader{paramFrom: strings.NewReader("y")}, MaxBytes: CopyBytes}
	source.Paths = pathCall(t, "bucket", "b.md", 0).Paths
	connectortest.CheckConnectorKeepsSecrets(t, Connector(), s3Config(t),
		connectortest.Invocation{Operation: operationLs, Call: contracts.OperationCall{Target: mustName(t, "bucket")}},
		connectortest.Invocation{Operation: operationRead, Call: pathCall(t, "bucket", "a.md", CopyBytes)},
		connectortest.Invocation{Operation: operationRead, Call: pathCall(t, "bucket", "missing.md", CopyBytes)},
		connectortest.Invocation{Operation: operationWrite, Call: source},
	)
}

func TestAReadStreamStopsWhenItIsClosed(t *testing.T) {
	fake := fakerclone.Install(t)
	fake.Put(t, "gdrive", "a.md", "x")
	fake.HoldReads(t)
	connectortest.CheckConnectorStreamUnblocks(t, read, browserDrive(t, t.TempDir()), pathCall(t, "gdrive", "a.md", CopyBytes))
}

func TestACancelledCallReturnsAtOnce(t *testing.T) {
	fake := fakerclone.Install(t)
	fake.Put(t, "bucket", "a.md", "x")
	instance, err := Connector().Build(t.Context(), s3Config(t), keptSecrets{settingSecret: "s"})
	if err != nil {
		t.Fatal(err)
	}
	connectortest.CheckConnectorHonoursCancel(t, instance, connectortest.Invocation{Operation: operationRead, Call: pathCall(t, "bucket", "a.md", CopyBytes)})
}

func TestTheFailuresAreTheOnesTheHostTellsApart(t *testing.T) {
	fakerclone.Install(t)
	instance, err := Connector().Build(t.Context(), s3Config(t), keptSecrets{settingSecret: "s"})
	if err != nil {
		t.Fatal(err)
	}
	connectortest.CheckConnectorError(t, instance, connectortest.Invocation{Operation: operationRead, Call: pathCall(t, "bucket", "missing.md", CopyBytes)}, contracts.ErrConnectorNotFound)
	t.Setenv(commandEnv, filepath.Join(t.TempDir(), "absent"))
	unstarted, err := Connector().Build(t.Context(), s3Config(t), keptSecrets{settingSecret: "s"})
	if err != nil {
		t.Fatal(err)
	}
	write := pathCall(t, "bucket", "a.md", CopyBytes)
	write.Sources = map[string]io.Reader{paramFrom: strings.NewReader("y")}
	connectortest.CheckConnectorError(t, unstarted, connectortest.Invocation{Operation: operationWrite, Call: write}, contracts.ErrConnectorUnsent)
}

func TestRcloneRunsOnTheConnectorsOwnConfigWithoutTheOperatorsVariables(t *testing.T) {
	fake := fakerclone.Install(t)
	dir := t.TempDir()
	t.Setenv("RCLONE_CONFIG", "/home/someone/.config/rclone/rclone.conf")
	t.Setenv("RCLONE_DRIVE_TOKEN", "leak")
	fake.Put(t, "gdrive", "Neublox/a.md", "x")
	drive := browserDrive(t, dir)

	output, err := list(t.Context(), drive, pathCall(t, "gdrive", "Neublox", 0))
	if items, listed := output.Data.([]Item); err != nil || !listed || len(items) != 1 || items[0].Name != "a.md" {
		t.Fatalf("ls = %+v, %v", output.Data, err)
	}
	if _, err := read(t.Context(), drive, pathCall(t, "gdrive", "Neublox/missing.md", CopyBytes)); !errors.Is(err, ErrNoSuchFile) {
		t.Fatalf("a missing file: err = %v, want ErrNoSuchFile", err)
	}
	runs := strings.Join(fake.Runs(t), "\n")
	if strings.Contains(runs, "RCLONE_") {
		t.Fatalf("rclone saw the operator's variables:\n%s", runs)
	}
	want := "--config " + filepath.Join(dir, configFile) + " --ask-password=false lsjson --max-depth 1 --no-mimetype -- gdrive:Neublox"
	if !strings.Contains(runs, want) {
		t.Fatalf("runs:\n%s\nwant a line %q", runs, want)
	}
}

func TestAKeyDriveReachesRcloneThroughTheEnvironmentOfItsRunAlone(t *testing.T) {
	fake := fakerclone.Install(t)
	fake.Put(t, "bucket", "a.md", "x")
	drive, err := build(t.Context(), s3Config(t), keptSecrets{settingSecret: "topsecret"})
	if err != nil {
		t.Fatal(err)
	}
	output, err := read(t.Context(), drive, pathCall(t, "bucket", "a.md", CopyBytes))
	if content := readAll(t, output, err); content != "x" {
		t.Fatalf("read = %q", content)
	}
	if runs := strings.Join(fake.Runs(t), "\n"); !strings.Contains(runs, "RCLONE_CONFIG_BUCKET_SECRET_ACCESS_KEY=topsecret") {
		t.Fatalf("rclone did not get the secret in its environment:\n%s", runs)
	}
	for _, line := range fake.Runs(t) {
		if strings.HasPrefix(line, "--config") && strings.Contains(line, "topsecret") {
			t.Fatalf("the secret reached argv: %q", line)
		}
	}
}

func waitHold(t *testing.T, hold fakerclone.Hold) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !hold.Started() {
		if time.Now().After(deadline) {
			t.Fatal("the read never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestARemovalWaitsForTheRunThatMayRefreshAToken(t *testing.T) {
	fake := fakerclone.Install(t)
	dir := t.TempDir()
	fake.Put(t, "gdrive", "a.md", "x")
	hold := fake.HoldReads(t)
	drive := browserDrive(t, dir)
	reading := make(chan error, 1)
	go func() {
		output, err := read(t.Context(), drive, pathCall(t, "gdrive", "a.md", CopyBytes))
		if err == nil {
			_, err = io.ReadAll(output.Stream)
			err = errors.Join(err, output.Stream.Close())
		}
		reading <- err
	}()
	waitHold(t, hold)
	removed := make(chan error, 1)
	go func() {
		removed <- forget(t.Context(), contracts.ConnectorConfig{Instance: mustName(t, "gdrive"), Kind: kindGoogleDrive, Dir: dir})
	}()
	select {
	case err := <-removed:
		t.Fatalf("the removal ran while a read held the configuration: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	hold.Release(t)
	if err := <-reading; err != nil {
		t.Fatalf("read: %v", err)
	}
	if err := <-removed; err != nil {
		t.Fatalf("remove: %v", err)
	}
	runs := strings.Join(fake.Runs(t), "\n")
	if strings.Index(runs, "end cat") > strings.Index(runs, "config delete gdrive") {
		t.Fatalf("the delete started before the read ended:\n%s", runs)
	}
}

func TestAKeyDriveNeverWaitsForTheConfigLock(t *testing.T) {
	fake := fakerclone.Install(t)
	fake.Put(t, "bucket", "a.md", "x")
	config := s3Config(t)
	release, err := filelock.Acquire(t.Context(), filepath.Join(config.Dir, configFile)+rcloneLockSuffix)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	drive, err := build(t.Context(), config, keptSecrets{settingSecret: "s"})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		output, readErr := read(t.Context(), drive, pathCall(t, "bucket", "a.md", CopyBytes))
		if readErr == nil {
			readErr = output.Stream.Close()
		}
		done <- readErr
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a key drive waited for the lock of the rclone configuration")
	}
}

func TestAListingStopsAtItsLimitInsteadOfFailing(t *testing.T) {
	fake := fakerclone.Install(t)
	for index := range ListEntries + 5 {
		fake.Put(t, "gdrive", fmt.Sprintf("Big/%05d-%s", index, strings.Repeat("n", 200)), "")
	}
	output, err := list(t.Context(), browserDrive(t, t.TempDir()), pathCall(t, "gdrive", "Big", 0))
	items, listed := output.Data.([]Item)
	if err != nil || !listed || len(items) != ListEntries || output.Meta != (listing{Truncated: true}) {
		t.Fatalf("ls = %d items, meta %+v, %v, want %d and the listing marked cut", len(items), output.Meta, err, ListEntries)
	}
}

func TestAReadOfAFolderIsRefused(t *testing.T) {
	fake := fakerclone.Install(t)
	fake.Put(t, "gdrive", "Neublox/a.md", "a")
	if _, err := read(t.Context(), browserDrive(t, t.TempDir()), pathCall(t, "gdrive", "Neublox", CopyBytes)); !errors.Is(err, ErrIsFolder) {
		t.Fatalf("a read of a folder: err = %v, want ErrIsFolder", err)
	}
}

func linkedRun(t *testing.T, dir, name string, claim func() error, links *[]string) contracts.SignInRun {
	t.Helper()
	return contracts.SignInRun{
		Config: contracts.ConnectorConfig{Instance: mustName(t, name), Kind: kindDropbox, Dir: dir},
		Link:   func(link, note string) { *links = append(*links, link+" | "+note) },
		Claim:  claim,
		Text:   func(key string, _ map[string]any) string { return key },
	}
}

func TestALinkedSignInHandsTheLinkAndKeepsTheTokenOutOfArgv(t *testing.T) {
	fake := fakerclone.Install(t)
	dir := t.TempDir()
	var links []string
	grant, err := browserSignIn(kindDropbox)(t.Context(), linkedRun(t, dir, "box", func() error { return nil }, &links))
	if err != nil || len(grant.Secrets) != 0 {
		t.Fatalf("sign in = %v, %v, want no secret for the host", grant.Secrets, err)
	}
	if len(links) != 1 || links[0] != "http://127.0.0.1:53682/auth?state=fakestate | rclonedrive.sign_in_link_note" {
		t.Fatalf("links = %q, want the link rclone printed and the note of the plugin", links)
	}
	config, err := os.ReadFile(filepath.Join(dir, configFile))
	if err != nil || !strings.Contains(string(config), fakerclone.SignInProof) {
		t.Fatalf("the configuration does not hold the token rclone wrote: %q, %v", config, err)
	}
	if info, err := os.Stat(filepath.Join(dir, configFile)); err != nil || info.Mode().Perm() != fileMode {
		t.Fatalf("configuration mode = %v, %v, want 0600", info, err)
	}
	for _, line := range fake.Runs(t) {
		if !strings.HasPrefix(line, "RCLONE_") && strings.Contains(line, fakerclone.SignInProof) {
			t.Fatalf("the token reached argv: %q", line)
		}
	}
	if held, err := holds(t.Context(), dir, mustName(t, "box")); err != nil || !held {
		t.Fatalf("Holds(box) = %v, %v, want the remote kept", held, err)
	}
}

var errTaken = errors.New("taken while the sign in waited")

func TestASignInWhoseNameWasTakenWritesNothing(t *testing.T) {
	fake := fakerclone.Install(t)
	dir := t.TempDir()
	var links []string
	_, err := browserSignIn(kindDropbox)(t.Context(), linkedRun(t, dir, "box", func() error { return errTaken }, &links))
	if !errors.Is(err, errTaken) {
		t.Fatalf("sign in = %v, want the claim's refusal", err)
	}
	if runs := strings.Join(fake.Runs(t), "\n"); strings.Contains(runs, "config create") || strings.Contains(runs, "config delete") {
		t.Fatalf("the sign in touched the configuration: %q", runs)
	}
}

func TestACancelledSignInKillsRcloneAndLeavesNoRemote(t *testing.T) {
	fake := fakerclone.Install(t)
	dir := t.TempDir()
	signIn := fake.HoldSignIns(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	var links []string
	go func() {
		_, err := browserSignIn(kindGoogleDrive)(ctx, linkedRun(t, dir, "box", func() error { return nil }, &links))
		done <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !signIn.Started() {
		if time.Now().After(deadline) {
			t.Fatal("the sign in never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("a cancelled sign in reported success")
	}
	signIn.Complete(t)
	time.Sleep(300 * time.Millisecond)
	if signIn.Finished() {
		t.Fatal("rclone authorize outlived the cancel")
	}
	if held, err := holds(t.Context(), dir, mustName(t, "box")); err != nil || held {
		t.Fatalf("Holds(box) = %v, %v, want no remote", held, err)
	}
}

func TestAProtonSignInKeepsThePasswordAndTheCodeOutOfArgv(t *testing.T) {
	fake := fakerclone.Install(t)
	dir := t.TempDir()
	fake.Put(t, "pd", "notes.md", "x")
	password, err := contracts.NewConnectorSecret("hunter2")
	if err != nil {
		t.Fatal(err)
	}
	code, err := contracts.NewConnectorSecret("246810")
	if err != nil {
		t.Fatal(err)
	}
	run := contracts.SignInRun{
		Config:  contracts.ConnectorConfig{Instance: mustName(t, "pd"), Kind: kindProton, Dir: dir, Settings: contracts.PluginConfig{Settings: map[string]string{settingUsername: "alice"}}},
		Secrets: map[string]contracts.ConnectorSecret{settingSecret: password, settingCode: code},
		Claim:   func() error { return nil },
	}
	if grant, signInErr := protonSignIn(t.Context(), run); signInErr != nil || len(grant.Secrets) != 0 {
		t.Fatalf("proton sign in = %v, %v, want no secret for the host", grant.Secrets, signInErr)
	}
	runs := fake.Runs(t)
	for _, line := range runs {
		if !strings.HasPrefix(line, "RCLONE_") && (strings.Contains(line, "hunter2") || strings.Contains(line, "246810")) {
			t.Fatalf("a secret reached argv: %q", line)
		}
	}
	joined := strings.Join(runs, "\n")
	for _, want := range []string{"config create pd protondrive username=alice", "RCLONE_CONFIG_PD_PASSWORD=" + fakerclone.Obscured("hunter2"), "RCLONE_CONFIG_PD_2FA=246810"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("runs = %q, want %q", runs, want)
		}
	}
	config, err := os.ReadFile(filepath.Join(dir, configFile))
	if err != nil || strings.Contains(string(config), "hunter2") || strings.Contains(string(config), "246810") {
		t.Fatalf("the configuration = %q, %v, want neither the password nor the code", config, err)
	}
}

func TestAFailedProtonSignInRemovesItsRemote(t *testing.T) {
	fake := fakerclone.Install(t)
	dir := t.TempDir()
	password, err := contracts.NewConnectorSecret("wrong")
	if err != nil {
		t.Fatal(err)
	}
	run := contracts.SignInRun{
		Config:  contracts.ConnectorConfig{Instance: mustName(t, "pd"), Kind: kindProton, Dir: dir, Settings: contracts.PluginConfig{Settings: map[string]string{settingUsername: "alice"}}},
		Secrets: map[string]contracts.ConnectorSecret{settingSecret: password},
		Claim:   func() error { return nil },
	}
	if _, err := protonSignIn(t.Context(), run); err == nil {
		t.Fatal("a sign in whose first stat failed reported success")
	}
	runs := strings.Join(fake.Runs(t), "\n")
	if !strings.Contains(runs, "config create pd") || !strings.Contains(runs, "config delete pd") || strings.Index(runs, "config delete pd") < strings.Index(runs, "lsjson --stat") {
		t.Fatalf("runs:\n%s\nwant the half written remote deleted after the failed sign in", runs)
	}
}

func TestTheToolReportsTheVersionOfRclone(t *testing.T) {
	fakerclone.Install(t)
	found, err := tool(t.Context(), t.TempDir())
	if err != nil || found.Version != "rclone v1.75.1-fake" || found.Remedy == "" {
		t.Fatalf("tool = %+v, %v", found, err)
	}
	t.Setenv(commandEnv, filepath.Join(t.TempDir(), "absent"))
	if found, err := tool(t.Context(), t.TempDir()); err == nil || found.Version != "" || found.Command == "" {
		t.Fatalf("tool without rclone = %+v, %v, want the command that did not run", found, err)
	}
}

func readClosed(t *testing.T, drive *remote, path string) error {
	t.Helper()
	output, err := read(t.Context(), drive, pathCall(t, "gdrive", path, CopyBytes))
	if err != nil {
		return err
	}
	_, err = io.ReadAll(output.Stream)
	return errors.Join(err, output.Stream.Close())
}

func TestAWaitingRemovalStopsNewReads(t *testing.T) {
	fake := fakerclone.Install(t)
	dir := t.TempDir()
	fake.Put(t, "gdrive", "a.md", "x")
	hold := fake.HoldReads(t)
	drive := browserDrive(t, dir)
	first := make(chan error, 1)
	go func() { first <- readClosed(t, drive, "a.md") }()
	waitHold(t, hold)
	removed := make(chan error, 1)
	go func() { removed <- NewRclone(dir).DeleteRemote(t.Context(), "gdrive") }()
	time.Sleep(300 * time.Millisecond)
	second := make(chan error, 1)
	go func() { second <- readClosed(t, drive, "a.md") }()
	time.Sleep(300 * time.Millisecond)
	hold.Release(t)
	for _, done := range []chan error{first, removed, second} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	runs := fake.Runs(t)
	deleted, statsAfter := -1, 0
	for index, run := range runs {
		if strings.HasSuffix(run, "config delete gdrive") {
			deleted = index
		}
		if deleted >= 0 && strings.Contains(run, "lsjson --stat") {
			statsAfter++
		}
	}
	if stats := strings.Count(strings.Join(runs, "\n"), "lsjson --stat"); deleted < 0 || stats != 2 || statsAfter != 1 {
		t.Fatalf("runs:\n%s\nwant the second read to start after the removal", strings.Join(runs, "\n"))
	}
}
