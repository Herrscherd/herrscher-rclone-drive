package driveapi

import (
	"context"
	"slices"
	"strings"
	"unicode"
)

// Sharer gives read access to a stored file to named addresses and takes it back. It has no level of access: every share is read only. When Share fails, the Shared it returns holds the grants already added, so the caller can take them back with Unshare; an address that already had access before the call is never among them.
type Sharer interface {
	Share(ctx context.Context, request ShareRequest) (Shared, error)
	Unshare(ctx context.Context, shared Shared) error
}

// ShareRequest asks for read access to one stored file, for at least one named address.
type ShareRequest struct {
	file      StoredFile
	addresses []string
}

// ParseShareRequest checks a share request: a stored file, and at least one address with no space or control character.
func ParseShareRequest(file StoredFile, addresses []string) (ShareRequest, error) {
	if file.Ref == "" {
		return ShareRequest{}, ErrInvalidStoredFile
	}
	if len(addresses) == 0 {
		return ShareRequest{}, ErrNoAddress
	}
	for _, address := range addresses {
		if address == "" || strings.ContainsFunc(address, isSpaceOrControl) {
			return ShareRequest{}, ErrInvalidAddress
		}
	}
	return ShareRequest{file: file, addresses: slices.Clone(addresses)}, nil
}

// File is the stored file the request shares.
func (r ShareRequest) File() StoredFile { return r.file }

// Addresses are the named addresses the request shares with.
func (r ShareRequest) Addresses() []string { return slices.Clone(r.addresses) }

// Grant is one address that the provider gave read access to.
type Grant struct {
	Address string `json:"address"`
}

// Shared is the result of a share: the stored file, its link and the grants the provider really added, enough to take them back. It is kept as JSON until the send that uses it ends.
type Shared struct {
	File   StoredFile `json:"file"`
	Link   string     `json:"link"`
	Grants []Grant    `json:"grants"`
}

func isSpaceOrControl(char rune) bool {
	return unicode.IsSpace(char) || unicode.IsControl(char)
}
