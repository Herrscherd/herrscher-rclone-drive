package rclonedrive

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"strings"

	"github.com/Herrscherd/herrscher-rclone-drive/driveapi"
	"github.com/Herrscherd/herrscher-rclone-drive/internal/gdrive"
)

const (
	keyShareFolder     = "rclonedrive.error.share_folder"
	keyShareNoID       = "rclonedrive.error.share_no_id"
	keyShareNoLink     = "rclonedrive.error.share_no_link"
	keyShareLinkUnsafe = "rclonedrive.error.share_link_unsafe"
	keyNoSignIn        = "rclonedrive.error.no_access_token"
	keyReconnect       = "rclonedrive.error.reconnect"
	keyUnsharePending  = "rclonedrive.error.unshare_pending"
	paramAddresses     = "Addresses"
	unauthorized       = 401
)

var (
	errShareFolder     = &messageError{key: keyShareFolder, text: "the file is a folder: nothing was shared"}
	errShareNoID       = &messageError{key: keyShareNoID, text: "the drive gave the file no identifier: nothing was shared"}
	errShareNoLink     = &messageError{key: keyShareNoLink, text: "the drive gave the file no link: nothing was shared"}
	errShareLinkUnsafe = &messageError{key: keyShareLinkUnsafe, text: "the link the drive gave is not an https link of Google: nothing was shared"}
	errNoAccessToken   = &messageError{key: keyNoSignIn, text: "rclone holds no access token for the drive: sign in to it again"}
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
		return driveapi.Shared{}, unsent(reconnectable(err))
	}
	link, err := checkedLink(raw)
	if err != nil {
		return driveapi.Shared{}, unsent(err)
	}
	grants, err := client.Share(ctx, driveID, request.Addresses())
	return driveapi.Shared{File: file, Link: link, Grants: grants}, reconnectable(err)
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
		return err
	}
	client, err := s.client(ctx)
	if err != nil {
		return err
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
	return item.ID, nil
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

func reconnectable(err error) error {
	status, ok := errors.AsType[*gdrive.StatusError](err)
	if !ok || status.Code != unauthorized {
		return err
	}
	return &messageError{key: keyReconnect, text: "the drive refused the sign in: sign in to it again", cause: err}
}

func unshareError(err error) error {
	remaining, ok := errors.AsType[*gdrive.RemainingError](err)
	if !ok {
		return err
	}
	joined := strings.Join(remaining.Addresses, ", ")
	return &messageError{
		key:    keyUnsharePending,
		text:   "could not take back the access of " + joined,
		params: map[string]any{paramAddresses: joined},
		cause:  err,
	}
}
