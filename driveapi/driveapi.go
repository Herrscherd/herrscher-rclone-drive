// Package driveapi is what the drive connector offers its peers: one folder the operator chose, deposits that never overwrite a file, and shares that give read access to named addresses.
package driveapi

import "errors"

var (
	// ErrNoOfferedFolder reports a peer asking for a folder while the operator offers none.
	ErrNoOfferedFolder = errors.New("no folder is offered to the peers of this drive")
	// ErrFolderAbsent reports a deposit into a folder, relative to the offered folder, that the drive does not hold.
	ErrFolderAbsent = errors.New("the offered folder is absent from the drive")
	// ErrFileExists reports a deposit onto a file that is already on the drive.
	ErrFileExists = errors.New("a file of that name is already on the drive")
	// ErrOutcomeUnknown reports a deposit or a share that started and whose result is unknown: it is never retried.
	ErrOutcomeUnknown = errors.New("the outcome is unknown: the drive may hold the file, it is not retried")
	// ErrSharingUnsupported reports a share asked of a drive whose provider cannot give read access to named addresses.
	ErrSharingUnsupported = errors.New("this drive cannot share with named addresses")
	// ErrAddressRefused is the sentinel of [AddressRefusedError].
	ErrAddressRefused = errors.New("the provider refused an address")
	// ErrInvalidFolder reports a folder path, relative to the offered folder, that is absolute, empty or not valid UTF-8, or holds a backslash, a control character, an empty segment or a . or .. segment.
	ErrInvalidFolder = errors.New("not a folder path of the drive")
	// ErrInvalidFileName reports a file name that is empty or not valid UTF-8, holds a slash, a backslash or a control character, or is . or ..
	ErrInvalidFileName = errors.New("not a file name of the drive")
	// ErrInvalidStoredFile reports a stored file without the reference the provider gave it.
	ErrInvalidStoredFile = errors.New("a stored file needs the reference the provider gave it")
	// ErrInvalidDeposit reports a deposit without a folder, a name, a size of zero or more, or content.
	ErrInvalidDeposit = errors.New("a deposit needs a folder, a file name, a size of zero or more and content")
	// ErrNoAddress reports a share request that names no address.
	ErrNoAddress = errors.New("a share names at least one address")
	// ErrInvalidAddress reports an address that is empty or holds a space or a control character.
	ErrInvalidAddress = errors.New("an address is empty or holds a space or a control character")
)

// AddressRefusedError names the address the provider refused to share with, so the caller can tell the operator which one.
type AddressRefusedError struct {
	Address string
}

// Error describes the refused address.
func (e *AddressRefusedError) Error() string {
	return "the provider refused to share with " + e.Address
}

// Is reports that the error is [ErrAddressRefused].
func (e *AddressRefusedError) Is(target error) bool { return target == ErrAddressRefused }
