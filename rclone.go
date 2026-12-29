package rclonedrive

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Herrscherd/herrscher-contracts/connector"

	"github.com/Herrscherd/herrscher-rclone-drive/internal/filelock"
)

const (
	defaultRclone      = "rclone"
	commandEnv         = "HERRSCHER_RCLONE"
	configFile         = "rclone.conf"
	rcloneEnvPrefix    = "RCLONE_"
	listOutputBytes    = 8 << 20
	statOutputBytes    = 64 << 10
	stderrBytes        = 4 << 10
	detailRunes        = 300
	exitDirNotFound    = 3
	exitFileNotFound   = 4
	rcloneWaitDelay    = 5 * time.Second
	versionOutputBytes = 4 << 10
	dumpOutputBytes    = 1 << 20
	logPrefixFields    = 3
	logDateSlashes     = 2
	rcloneLockSuffix   = ".lock"
	rcloneGateSuffix   = ".gate"
	askPasswordOff     = "--ask-password=false"
	rcloneConfigCmd    = "config"
	rcloneCreateCmd    = "create"
	dirMode            = os.FileMode(0o700)
	fileMode           = os.FileMode(0o600)
)

var (
	// ErrNoSuchFile reports a path the remote does not hold. It comes with
	// [connector.ErrNotFound].
	ErrNoSuchFile = errors.New("no such file or folder on the drive")
	// ErrIsFolder reports a read of a path that is a folder.
	ErrIsFolder = errors.New("the path is a folder: list it with drive ls")
)

// RcloneError reports an rclone run that failed, with the last line it wrote on stderr.
type RcloneError struct {
	Op     string
	Code   int
	Detail string
	Cause  error
}

func (e *RcloneError) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("rclone %s failed: %v", e.Op, e.Cause)
	}
	return fmt.Sprintf("rclone %s failed: %s", e.Op, e.Detail)
}

func (e *RcloneError) Unwrap() error { return e.Cause }

// Rclone runs rclone against the configuration file the connector owns, with
// every RCLONE_ variable of the environment left out, so the operator's own
// rclone setup never leaks in. A run that may refresh a token holds a shared
// lock beside the configuration, and a run that rewrites it on purpose holds
// that lock alone, so a sign in or a removal never races a refresh. A gate
// taken before either lets a waiting sign in or removal stop new shared
// holders, so steady reads cannot starve it.
type Rclone struct {
	argv     []string
	config   string
	env      []string
	unlocked bool
	held     bool
}

// NewRclone builds the runner on the configuration kept in dir.
// HERRSCHER_RCLONE names another command, split on spaces.
func NewRclone(dir string) Rclone {
	fields := strings.Fields(os.Getenv(commandEnv))
	if len(fields) == 0 {
		fields = []string{defaultRclone}
	}
	return Rclone{argv: fields, config: filepath.Join(dir, configFile)}
}

// With is the runner with env added to the environment of each rclone it starts.
func (r Rclone) With(env []string) Rclone {
	r.env = append(append([]string(nil), r.env...), env...)
	return r
}

// WithoutConfig is the runner for a remote defined in the environment alone,
// which never reads nor writes the configuration, so it takes no lock on it.
func (r Rclone) WithoutConfig() Rclone {
	r.unlocked = true
	return r
}

func (r Rclone) lockHeld() Rclone {
	r.held = true
	return r
}

// Command is the rclone command the runner starts.
func (r Rclone) Command() string { return strings.Join(r.argv, " ") }

// Item is one item of a folder listing.
type Item struct {
	ID      string    `json:"ID"`
	Path    string    `json:"Path"`
	Name    string    `json:"Name"`
	Size    int64     `json:"Size"`
	ModTime time.Time `json:"ModTime"`
	IsDir   bool      `json:"IsDir"`
}

// List lists one level of target, at most limit items. It reports whether more were left out.
func (r Rclone) List(ctx context.Context, target string, limit int) ([]Item, bool, error) {
	var items []Item
	truncated := false
	err := r.stream(ctx, "lsjson", func(out io.Reader) (bool, error) {
		counted := &countingReader{reader: io.LimitReader(out, listOutputBytes)}
		decoded, more, decodeErr := decodeItems(json.NewDecoder(counted), limit)
		items = decoded
		if decodeErr != nil && counted.read >= listOutputBytes {
			truncated = true
			return true, nil
		}
		truncated = more
		return more, decodeErr
	}, "lsjson", "--max-depth", "1", "--no-mimetype", "--", target)
	if err != nil {
		return nil, false, err
	}
	return items, truncated, nil
}

func decodeItems(decoder *json.Decoder, limit int) ([]Item, bool, error) {
	if _, err := decoder.Token(); err != nil {
		return nil, false, err
	}
	var items []Item
	for decoder.More() {
		if len(items) == limit {
			return items, true, nil
		}
		var item Item
		if err := decoder.Decode(&item); err != nil {
			return items, false, err
		}
		items = append(items, item)
	}
	return items, false, nil
}

// Stat describes target.
func (r Rclone) Stat(ctx context.Context, target string) (Item, error) {
	var item Item
	err := r.stream(ctx, "lsjson", func(out io.Reader) (bool, error) {
		return false, json.NewDecoder(io.LimitReader(out, statOutputBytes)).Decode(&item)
	}, "lsjson", "--stat", "--no-mimetype", "--", target)
	return item, err
}

// Cat streams the content of target, at most limit bytes and one more, so the
// reader of the stream sees a file past its cap. The stream holds the shared
// lock until it is closed, and its Close stops rclone, which unblocks a Read
// under way.
func (r Rclone) Cat(ctx context.Context, target string, limit int64) (io.ReadCloser, error) {
	release, err := r.shared(ctx)
	if err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithCancel(ctx)
	cmd := r.prepare(runCtx, []string{askPasswordOff, "cat", "--count", strconv.FormatInt(limit+1, 10), "--", target})
	cmd.Stdin = bytes.NewReader(nil)
	errOut := &tailBuffer{limit: stderrBytes}
	cmd.Stderr = errOut
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		release()
		return nil, &RcloneError{Op: "cat", Cause: err}
	}
	return &catStream{out: out, cmd: cmd, cancel: cancel, release: release, errOut: errOut}, nil
}

type catStream struct {
	out     io.Reader
	cmd     *exec.Cmd
	cancel  context.CancelFunc
	release func()
	errOut  *tailBuffer
	once    sync.Once
	waitErr error
}

func (s *catStream) Read(buffer []byte) (int, error) {
	read, err := s.out.Read(buffer)
	if errors.Is(err, io.EOF) {
		if waitErr := s.wait(); waitErr != nil {
			return read, rcloneFailure("cat", waitErr, s.errOut.String())
		}
	}
	return read, err
}

func (s *catStream) wait() error {
	s.once.Do(func() {
		s.waitErr = s.cmd.Wait()
		s.cancel()
		s.release()
	})
	return s.waitErr
}

func (s *catStream) Close() error {
	s.cancel()
	if err := s.wait(); err != nil {
		slog.Debug("rclone cat stopped", "err", err)
	}
	return nil
}

// Write stores the bytes read from body at target, announcing size to rclone
// when sized. It reports whether rclone started, which is when anything may
// have reached the remote: a write that failed before, on a cancelled
// context, the lock or the start itself, sent nothing.
func (r Rclone) Write(ctx context.Context, target string, body io.Reader, size int64, sized bool) (bool, error) {
	release, err := r.shared(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	args := []string{askPasswordOff, "rcat"}
	if sized {
		args = append(args, "--size", strconv.FormatInt(size, 10))
	}
	cmd := r.prepare(ctx, append(args, "--", target))
	cmd.Stdin = body
	errOut := &tailBuffer{limit: stderrBytes}
	cmd.Stdout, cmd.Stderr = io.Discard, errOut
	if err := cmd.Start(); err != nil {
		return false, &RcloneError{Op: "rcat", Cause: err}
	}
	if runErr := cmd.Wait(); runErr != nil {
		return true, rcloneFailure("rcat", runErr, errOut.String())
	}
	return true, nil
}

// Dump is the configuration of every remote as rclone prints it, read under the shared lock because rclone may have just refreshed a token.
func (r Rclone) Dump(ctx context.Context) ([]byte, error) {
	release, err := r.shared(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	cmd := r.prepare(ctx, []string{askPasswordOff, rcloneConfigCmd, "dump"})
	cmd.Stdin = bytes.NewReader(nil)
	out := &boundedBuffer{limit: dumpOutputBytes}
	errOut := &tailBuffer{limit: stderrBytes}
	cmd.Stdout, cmd.Stderr = out, errOut
	if runErr := cmd.Run(); runErr != nil {
		return nil, rcloneFailure("config dump", runErr, errOut.String())
	}
	return out.result()
}

var errDumpTooLarge = &messageError{key: keyDumpTooLarge, text: "rclone's configuration is too large for the connector to read: nothing was changed"}

type boundedBuffer struct {
	data     []byte
	limit    int
	exceeded bool
}

func (b *boundedBuffer) Write(chunk []byte) (int, error) {
	written := len(chunk)
	if room := b.limit - len(b.data); written > room {
		b.exceeded = true
		chunk = chunk[:room]
	}
	b.data = append(b.data, chunk...)
	return written, nil
}

func (b *boundedBuffer) result() ([]byte, error) {
	if b.exceeded {
		return nil, errDumpTooLarge
	}
	return b.data, nil
}

// Version is the first line of rclone version.
func (r Rclone) Version(ctx context.Context) (string, error) {
	cmd := r.prepare(ctx, []string{"version"})
	out := &tailBuffer{limit: versionOutputBytes}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(nil), out, io.Discard
	if err := cmd.Run(); err != nil {
		return "", rcloneFailure("version", err, "")
	}
	first, _, _ := strings.Cut(out.String(), "\n")
	return strings.TrimSpace(first), nil
}

// DeleteRemote removes the remote name from the configuration, once no other rclone runs on it.
func (r Rclone) DeleteRemote(ctx context.Context, name string) error {
	release, err := r.exclusive(ctx)
	if err != nil {
		return err
	}
	defer release()
	return r.deleteHeld(ctx, name)
}

func (r Rclone) deleteHeld(ctx context.Context, name string) error {
	return r.runQuiet(ctx, "config delete", []string{askPasswordOff, rcloneConfigCmd, "delete", name})
}

func (r Rclone) runQuiet(ctx context.Context, operation string, args []string) error {
	cmd := r.prepare(ctx, args)
	errOut := &tailBuffer{limit: stderrBytes}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(nil), io.Discard, errOut
	if runErr := cmd.Run(); runErr != nil {
		return rcloneFailure(operation, runErr, errOut.String())
	}
	return nil
}

// CreateRemote runs rclone config create in the terminal, which signs in
// through the browser for an OAuth kind, once claim holds under the exclusive
// lock. The other runs wait until it ends.
func (r Rclone) CreateRemote(ctx context.Context, name, rcloneType string, params []string, term connector.SignInTerminal, claim func() error) error {
	release, err := r.exclusive(ctx)
	if err != nil {
		return err
	}
	defer release()
	if err := claim(); err != nil {
		return err
	}
	cmd := r.prepare(ctx, append([]string{rcloneConfigCmd, rcloneCreateCmd, name, rcloneType}, params...))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = term.In, term.Out, term.Err
	if cmd.Stderr == nil {
		cmd.Stderr = term.Out
	}
	if runErr := cmd.Run(); runErr != nil {
		return &RcloneError{Op: "config create", Code: exitCode(runErr), Cause: runErr}
	}
	return nil
}

func (r Rclone) shared(ctx context.Context) (func(), error) {
	if r.unlocked || r.held {
		return func() {}, nil
	}
	if err := ensureDir(r.config); err != nil {
		return nil, err
	}
	passed, err := filelock.Acquire(ctx, r.config+rcloneGateSuffix)
	if err != nil {
		return nil, err
	}
	defer passed()
	return filelock.AcquireShared(ctx, r.config+rcloneLockSuffix)
}

func (r Rclone) exclusive(ctx context.Context) (func(), error) {
	if err := ensureDir(r.config); err != nil {
		return nil, err
	}
	closeGate, err := filelock.Acquire(ctx, r.config+rcloneGateSuffix)
	if err != nil {
		return nil, err
	}
	release, err := filelock.Acquire(ctx, r.config+rcloneLockSuffix)
	if err != nil {
		closeGate()
		return nil, err
	}
	return func() {
		release()
		closeGate()
	}, nil
}

func (r Rclone) prepare(ctx context.Context, args []string) *exec.Cmd {
	argv := append(append(append([]string{}, r.argv[1:]...), "--config", r.config), args...)
	cmd := exec.CommandContext(ctx, r.argv[0], argv...)
	cmd.Env = append(withoutRcloneVariables(os.Environ()), r.env...)
	cmd.WaitDelay = rcloneWaitDelay
	return cmd
}

func (r Rclone) stream(ctx context.Context, operation string, consume func(io.Reader) (bool, error), args ...string) error {
	release, err := r.shared(ctx)
	if err != nil {
		return err
	}
	defer release()
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := r.prepare(runCtx, append([]string{askPasswordOff}, args...))
	cmd.Stdin = bytes.NewReader(nil)
	errOut := &tailBuffer{limit: stderrBytes}
	cmd.Stderr = errOut
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return &RcloneError{Op: operation, Cause: err}
	}
	stopped, consumeErr := consume(out)
	if stopped {
		cancel()
		reapStopped(cmd)
		return consumeErr
	}
	_, drainErr := io.Copy(io.Discard, out)
	if waitErr := cmd.Wait(); waitErr != nil {
		return rcloneFailure(operation, waitErr, errOut.String())
	}
	if consumeErr != nil {
		return &RcloneError{Op: operation, Cause: consumeErr}
	}
	return drainErr
}

func reapStopped(cmd *exec.Cmd) {
	if err := cmd.Wait(); err != nil {
		slog.Debug("rclone stopped early", "err", err)
	}
}

func rcloneFailure(operation string, runErr error, stderr string) error {
	code := exitCode(runErr)
	failure := &RcloneError{Op: operation, Code: code, Detail: lastLine(stderr), Cause: runErr}
	if code == exitDirNotFound || code == exitFileNotFound {
		failure.Cause = errors.Join(ErrNoSuchFile, connector.ErrNotFound, runErr)
	}
	return failure
}

func exitCode(err error) int {
	if exited, ok := errors.AsType[*exec.ExitError](err); ok {
		return exited.ExitCode()
	}
	return 0
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	line := strings.TrimSpace(lines[len(lines)-1])
	if _, after, found := strings.Cut(line, " : "); found {
		line = after
	} else if fields := strings.SplitN(line, " ", logPrefixFields); len(fields) == logPrefixFields && strings.Count(fields[0], "/") == logDateSlashes {
		line = fields[logPrefixFields-1]
	}
	if runes := []rune(line); len(runes) > detailRunes {
		line = string(runes[:detailRunes])
	}
	return line
}

func withoutRcloneVariables(environ []string) []string {
	kept := make([]string, 0, len(environ))
	for _, pair := range environ {
		if !strings.HasPrefix(strings.ToUpper(pair), rcloneEnvPrefix) {
			kept = append(kept, pair)
		}
	}
	return kept
}

func ensureDir(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	return os.Chmod(dir, dirMode)
}

type countingReader struct {
	reader io.Reader
	read   int64
}

func (c *countingReader) Read(chunk []byte) (int, error) {
	count, err := c.reader.Read(chunk)
	c.read += int64(count)
	return count, err
}

type tailBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (t *tailBuffer) Write(chunk []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, err := t.buf.Write(chunk); err != nil {
		return 0, err
	}
	if extra := t.buf.Len() - t.limit; extra > 0 {
		tail := append([]byte(nil), t.buf.Bytes()[extra:]...)
		t.buf.Reset()
		if _, err := t.buf.Write(tail); err != nil {
			return 0, err
		}
	}
	return len(chunk), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.buf.String()
}

func (t *tailBuffer) Bytes() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]byte(nil), t.buf.Bytes()...)
}

// HasRemote reports whether the configuration holds the remote name.
func (r Rclone) HasRemote(name string) (bool, error) {
	raw, err := os.ReadFile(r.config)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	header := "[" + name + "]"
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) == header {
			return true, nil
		}
	}
	return false, scanner.Err()
}
