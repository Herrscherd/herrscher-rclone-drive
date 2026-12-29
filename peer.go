package rclonedrive

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"

	"github.com/Herrscherd/herrscher-rclone-drive/driveapi"
	"github.com/Herrscherd/herrscher-rclone-drive/internal/filelock"

	"github.com/Herrscherd/herrscher-contracts/connector"
)

const (
	depositLockPrefix = "deposit-"
	depositLockSuffix = ".lock"
	skipShortcutsEnv  = "RCLONE_DRIVE_SKIP_SHORTCUTS=true"
)

var (
	errContentSize     = errors.New("the content does not hold the size announced: nothing was sent")
	errDepositTooLarge = errors.New("the file is larger than a deposit may be: nothing was sent")
)

var _ driveapi.Depositor = (*peerDrive)(nil)

type peerDrive struct {
	drive   *remote
	offered string
	lock    string
}

func peer(ctx context.Context, config connector.Config, secrets connector.Secrets) (any, error) {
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

func checkPeerFolder(config connector.Config) error {
	if config.Settings.Get(settingPeerFolder) == "" {
		return nil
	}
	_, err := offeredFolder(config)
	return err
}

func offeredFolder(config connector.Config) (driveapi.Folder, error) {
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
	if !folder.Valid() {
		return false, driveapi.ErrInvalidFolder
	}
	return p.folderExists(ctx, p.location(folder.String()))
}

func (p *peerDrive) Deposit(ctx context.Context, deposit driveapi.Deposit) (driveapi.StoredFile, error) {
	content, err := wholeContent(deposit)
	if err != nil {
		return driveapi.StoredFile{}, unsent(err)
	}
	release, err := p.lockDeposits(ctx)
	if err != nil {
		return driveapi.StoredFile{}, unsent(err)
	}
	defer release()
	if err = p.checkDepositable(ctx, deposit); err != nil {
		return driveapi.StoredFile{}, unsent(err)
	}
	target := p.location(deposit.Folder().String(), deposit.Name().String())
	started, err := p.drive.runner.Write(ctx, target, bytes.NewReader(content), deposit.Size(), true)
	if err != nil {
		return driveapi.StoredFile{}, uploadFailure(started, err)
	}
	return driveapi.NewStoredFile(path.Join(deposit.Folder().String(), deposit.Name().String()))
}

func uploadFailure(started bool, cause error) error {
	if !started {
		return unsent(cause)
	}
	return fmt.Errorf("%w: %w", driveapi.ErrOutcomeUnknown, cause)
}

func wholeContent(deposit driveapi.Deposit) ([]byte, error) {
	if deposit.Size() > CopyBytes {
		return nil, errDepositTooLarge
	}
	content, err := io.ReadAll(io.LimitReader(deposit.Content(), deposit.Size()+1))
	if err != nil {
		return nil, err
	}
	if int64(len(content)) != deposit.Size() {
		return nil, errContentSize
	}
	return content, nil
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
