package rclonedrive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/Herrscherd/herrscher-rclone-drive/driveapi"
	"github.com/Herrscherd/herrscher-rclone-drive/internal/gdrive"
)

const (
	keyShareFolder       = "rclonedrive.error.share_folder"
	keyShareNoID         = "rclonedrive.error.share_no_id"
	keyShareNoLink       = "rclonedrive.error.share_no_link"
	keyShareLinkUnsafe   = "rclonedrive.error.share_link_unsafe"
	keyNoSignIn          = "rclonedrive.error.no_access_token"
	keyReconnect         = "rclonedrive.error.reconnect"
	keyUnsharePending    = "rclonedrive.error.unshare_pending"
	paramAddresses       = "Addresses"
	keyShareDuplicate    = "rclonedrive.error.share_duplicate"
	keyShareUnchecked    = "rclonedrive.error.share_unchecked"
	keyShareRefused      = "rclonedrive.error.share_refused"
	keyShareForbidden    = "rclonedrive.error.share_forbidden"
	keyDumpTooLarge      = "rclonedrive.error.dump_too_large"
	paramName            = "Name"
	keyDriveRefused      = "rclonedrive.error.drive_refused"
	keyDriveNoAnswer     = "rclonedrive.error.drive_no_answer"
	keyDriveTooManyPages = "rclonedrive.error.drive_too_many_pages"
	paramCode            = "Code"
	paramCount           = "Count"
	paramAddress         = "Address"
	shareNameLimit       = 1000
	unauthorized         = 401
)

var (
	errShareFolder     = &messageError{key: keyShareFolder, text: "the file is a folder: nothing was shared"}
	errShareNoID       = &messageError{key: keyShareNoID, text: "the drive gave the file no identifier: nothing was shared"}
	errShareNoLink     = &messageError{key: keyShareNoLink, text: "the drive gave the file no link: nothing was shared"}
	errShareLinkUnsafe = &messageError{key: keyShareLinkUnsafe, text: "the link the drive gave is not an https link of Google: nothing was shared"}
	errNoAccessToken   = &messageError{key: keyNoSignIn, text: "rclone holds no access token for the drive: sign in to it again"}
	errShareUnchecked  = &messageError{key: keyShareUnchecked, text: "the folder holds too many entries to check the name of the file: nothing was changed"}
)

var _ driveapi.Sharer = (*peerShare)(nil)

type peerShare struct {
	drive    *remote
	offered  string
	endpoint string
}

type unsupportedShare struct{}

func (unsupportedShare) Share(context.Context, driveapi.ShareRequest) (driveapi.Shared, error) {
	return driveapi.Shared{}, driveapi.ErrSharingUnsupported
}

func (unsupportedShare) Unshare(context.Context, driveapi.Shared) error {
	return driveapi.ErrSharingUnsupported
}

type peerValue struct {
	*peerDrive
	driveapi.Sharer
}

func (s *peerShare) Share(ctx context.Context, request driveapi.ShareRequest) (driveapi.Shared, error) {
	file := request.File()
	driveID, err := s.fileID(ctx, file)
	if err != nil {
		return driveapi.Shared{}, unsent(err)
	}
	client, err := s.client(ctx)
	if err != nil {
		return driveapi.Shared{}, unsent(err)
	}
	raw, err := client.Link(ctx, driveID)
	if err != nil {
		return driveapi.Shared{}, unsent(driveFailure(err))
	}
	link, err := checkedLink(raw)
	if err != nil {
		return driveapi.Shared{}, unsent(err)
	}
	grants, err := client.Share(ctx, driveID, request.Addresses())
	return driveapi.Shared{File: file, Link: link, Grants: grants}, driveFailure(err)
}

func (s *peerShare) Unshare(ctx context.Context, shared driveapi.Shared) error {
	if shared.File.Ref == "" {
		return driveapi.ErrInvalidStoredFile
	}
	addresses := make([]string, 0, len(shared.Grants))
	for _, grant := range shared.Grants {
		if grant.Address == "" {
			return driveapi.ErrInvalidAddress
		}
		addresses = append(addresses, grant.Address)
	}
	if len(addresses) == 0 {
		return nil
	}
	driveID, err := s.fileID(ctx, shared.File)
	if err != nil {
		return unshareBlocked(addresses, err)
	}
	client, err := s.client(ctx)
	if err != nil {
		return unshareBlocked(addresses, err)
	}
	return unshareError(client.Unshare(ctx, driveID, addresses))
}

func (s *peerShare) fileID(ctx context.Context, file driveapi.StoredFile) (string, error) {
	ref, err := driveapi.ParseFolder(file.Ref)
	if err != nil {
		return "", err
	}
	item, err := s.drive.runner.Stat(ctx, s.location(ref.String()))
	if err != nil {
		return "", err
	}
	if item.IsDir {
		return "", errShareFolder
	}
	if item.ID == "" {
		return "", errShareNoID
	}
	if err := s.uniqueChain(ctx, ref.String()); err != nil {
		return "", err
	}
	return item.ID, nil
}

func (s *peerShare) uniqueChain(ctx context.Context, ref string) error {
	segments := strings.Split(path.Join(s.offered, ref), "/")
	for depth := range segments {
		if err := s.uniqueName(ctx, path.Join(segments[:depth]...), segments[depth]); err != nil {
			return err
		}
	}
	return nil
}

func (s *peerShare) uniqueName(ctx context.Context, parent, name string) error {
	items, truncated, err := s.drive.runner.List(ctx, s.drive.name+":"+parent, shareNameLimit)
	if err != nil {
		return err
	}
	if truncated {
		return errShareUnchecked
	}
	count := 0
	for _, item := range items {
		if item.Name == name {
			count++
		}
	}
	if count > 1 {
		return duplicateError(count, name)
	}
	return nil
}

func duplicateError(count int, name string) error {
	return &messageError{
		key:    keyShareDuplicate,
		text:   fmt.Sprintf("the folder holds %d entries named %s: nothing was changed", count, name),
		params: map[string]any{paramCount: count, paramName: name},
	}
}

func unshareBlocked(addresses []string, cause error) error {
	return unshareError(&gdrive.RemainingError{Addresses: addresses, Cause: cause})
}

func (s *peerShare) client(ctx context.Context) (*gdrive.Client, error) {
	dump, err := s.drive.runner.Dump(ctx)
	if err != nil {
		return nil, err
	}
	token, err := accessTokenOf(dump, s.drive.name)
	if err != nil {
		return nil, err
	}
	client := gdrive.New(token)
	client.Endpoint = s.endpoint
	return client, nil
}

func (s *peerShare) location(ref string) string {
	return s.drive.name + ":" + path.Join(s.offered, ref)
}

func accessTokenOf(dump []byte, remote string) (string, error) {
	var sections map[string]struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(dump, &sections); err != nil {
		return "", errNoAccessToken
	}
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal([]byte(sections[remote].Token), &token); err != nil || token.AccessToken == "" {
		return "", errNoAccessToken
	}
	return token.AccessToken, nil
}

func checkedLink(raw string) (string, error) {
	if raw == "" {
		return "", errShareNoLink
	}
	link, err := url.Parse(raw)
	if err != nil || link.Scheme != "https" || !isGoogleHost(link.Hostname()) {
		return "", errShareLinkUnsafe
	}
	return raw, nil
}

func isGoogleHost(host string) bool {
	return host == "google.com" || strings.HasSuffix(host, ".google.com")
}

func driveFailure(err error) error {
	if err == nil || errors.Is(err, driveapi.ErrOutcomeUnknown) {
		return err
	}
	if refused, ok := errors.AsType[*driveapi.AddressRefusedError](err); ok {
		code := statusCodeOf(err)
		key, text := keyShareRefused, fmt.Sprintf("the drive refused the address %s (HTTP %d): nothing more was shared", refused.Address, code)
		if code == http.StatusForbidden {
			key, text = keyShareForbidden, fmt.Sprintf("the drive refused to share with %s (HTTP %d): the account may lack the right to share this file, nothing more was shared", refused.Address, code)
		}
		return &messageError{
			key:    key,
			text:   text,
			params: map[string]any{paramAddress: refused.Address, paramCode: code},
			cause:  err,
		}
	}
	if status, ok := errors.AsType[*gdrive.StatusError](err); ok {
		if status.Code == unauthorized {
			return &messageError{key: keyReconnect, text: "the drive refused the sign in: sign in to it again", cause: err}
		}
		return &messageError{
			key:    keyDriveRefused,
			text:   fmt.Sprintf("the drive refused the request (HTTP %d)", status.Code),
			params: map[string]any{paramCode: status.Code},
			cause:  err,
		}
	}
	if _, ok := errors.AsType[*gdrive.NoAnswerError](err); ok {
		return &messageError{key: keyDriveNoAnswer, text: "the drive did not answer: check the connection and try again", cause: err}
	}
	if errors.Is(err, gdrive.ErrTooManyPages) {
		return &messageError{key: keyDriveTooManyPages, text: "the drive lists more permissions than the connector reads: nothing was shared", cause: err}
	}
	return err
}

func statusCodeOf(err error) int {
	if status, ok := errors.AsType[*gdrive.StatusError](err); ok {
		return status.Code
	}
	return 0
}

func unshareError(err error) error {
	remaining, ok := errors.AsType[*gdrive.RemainingError](err)
	if !ok {
		return driveFailure(err)
	}
	joined := strings.Join(remaining.Addresses, ", ")
	return &messageError{
		key:    keyUnsharePending,
		text:   "could not take back the access of " + joined,
		params: map[string]any{paramAddresses: joined},
		cause:  err,
	}
}
