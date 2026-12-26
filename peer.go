package rclonedrive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"

	contracts "github.com/Herrscherd/herrscher-contracts"

	"github.com/Herrscherd/herrscher-rclone-drive/driveapi"
	"github.com/Herrscherd/herrscher-rclone-drive/internal/filelock"
)

const (
	depositLockPrefix = "deposit-"
	depositLockSuffix = ".lock"
	skipShortcutsEnv  = "RCLONE_DRIVE_SKIP_SHORTCUTS=true"
)

var (
	errContentSize = errors.New("the content is not the size announced: nothing is kept")
	errSizeKept    = errors.New("the content is not the size announced and the partial file could not be removed")
)

var _ driveapi.Depositor = (*peerDrive)(nil)

type peerDrive struct {
	drive   *remote
	offered string
	lock    string
}

func peer(ctx context.Context, config contracts.ConnectorConfig, secrets contracts.ConnectorSecrets) (any, error) {
	offered, err := offeredFolder(config)
	if err != nil {
		return nil, err
	}
	drive, err := build(ctx, config, secrets)
	if err != nil {
		return nil, err
	}
	if config.Kind == kindGoogleDrive {
		drive.runner = drive.runner.With([]string{skipShortcutsEnv})
	}
	lock := filepath.Join(config.Dir, depositLockPrefix+config.Instance.String()+depositLockSuffix)
	return &peerDrive{drive: drive, offered: offered.String(), lock: lock}, nil
}

func checkPeerFolder(config contracts.ConnectorConfig) error {
	if config.Settings.Get(settingPeerFolder) == "" {
		return nil
	}
	_, err := offeredFolder(config)
	return err
}

func offeredFolder(config contracts.ConnectorConfig) (driveapi.Folder, error) {
	raw := config.Settings.Get(settingPeerFolder)
	if raw == "" {
		return driveapi.Folder{}, driveapi.ErrNoOfferedFolder
	}
	offered, err := driveapi.ParseFolder(raw)
	if err != nil {
		return driveapi.Folder{}, fmt.Errorf("%s: %w", settingPeerFolder, err)
	}
	return offered, nil
}

func (p *peerDrive) FolderExists(ctx context.Context, folder driveapi.Folder) (bool, error) {
	return p.folderExists(ctx, p.location(folder.String()))
}

func (p *peerDrive) Deposit(ctx context.Context, deposit driveapi.Deposit) (driveapi.StoredFile, error) {
	release, err := p.lockDeposits(ctx)
	if err != nil {
		return driveapi.StoredFile{}, unsent(err)
	}
	defer release()
	if err = p.checkDepositable(ctx, deposit); err != nil {
		return driveapi.StoredFile{}, unsent(err)
	}
	target := p.location(deposit.Folder().String(), deposit.Name().String())
	content := &sizedReader{body: io.LimitReader(deposit.Content(), deposit.Size()+1), want: deposit.Size()}
	started, err := p.drive.runner.Write(ctx, target, content, deposit.Size(), true)
	if content.broken {
		return driveapi.StoredFile{}, p.discard(ctx, target)
	}
	if err != nil && !started {
		return driveapi.StoredFile{}, unsent(err)
	}
	if err != nil {
		return driveapi.StoredFile{}, fmt.Errorf("%w: %w", driveapi.ErrOutcomeUnknown, err)
	}
	return driveapi.NewStoredFile(path.Join(deposit.Folder().String(), deposit.Name().String()))
}

func (p *peerDrive) checkDepositable(ctx context.Context, deposit driveapi.Deposit) error {
	present, err := p.folderExists(ctx, p.location(deposit.Folder().String()))
	if err != nil {
		return err
	}
	if !present {
		return driveapi.ErrFolderAbsent
	}
	_, err = p.drive.runner.Stat(ctx, p.location(deposit.Folder().String(), deposit.Name().String()))
	if err == nil {
		return driveapi.ErrFileExists
	}
	if errors.Is(err, ErrNoSuchFile) {
		return nil
	}
	return err
}

func (p *peerDrive) discard(ctx context.Context, target string) error {
	if err := p.drive.runner.DeleteFile(ctx, target); err != nil {
		return fmt.Errorf("%w: %w", errSizeKept, err)
	}
	return errContentSize
}

func (p *peerDrive) folderExists(ctx context.Context, target string) (bool, error) {
	item, err := p.drive.runner.Stat(ctx, target)
	if errors.Is(err, ErrNoSuchFile) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return item.IsDir, nil
}

func (p *peerDrive) location(segments ...string) string {
	return p.drive.name + ":" + path.Join(append([]string{p.offered}, segments...)...)
}

func (p *peerDrive) lockDeposits(ctx context.Context) (func(), error) {
	if err := ensureDir(p.lock); err != nil {
		return nil, err
	}
	return filelock.Acquire(ctx, p.lock)
}

func unsent(cause error) error {
	return &unsentError{cause: cause}
}

type sizedReader struct {
	body   io.Reader
	want   int64
	read   int64
	broken bool
}

func (s *sizedReader) Read(chunk []byte) (int, error) {
	count, err := s.body.Read(chunk)
	s.read += int64(count)
	if s.read > s.want || (errors.Is(err, io.EOF) && s.read != s.want) {
		s.broken = true
		return count, errContentSize
	}
	return count, err
}
