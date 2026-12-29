package driveapi

import (
	"context"
	"io"
)

// Depositor puts files into the one folder a drive offers its peers; every folder it takes is relative to that folder, and the zero [Folder] is refused with [ErrInvalidFolder].
type Depositor interface {
	FolderExists(ctx context.Context, folder Folder) (bool, error)
	Deposit(ctx context.Context, deposit Deposit) (StoredFile, error)
}

// Deposit is one file to put in a folder: its name, its size in bytes and its content, which must hold exactly that size.
type Deposit struct {
	folder  Folder
	name    FileName
	size    int64
	content io.Reader
}

// NewDeposit checks the parts of a deposit: a folder (the offered folder or a parsed one, never the zero Folder), a name, a size of zero or more and content.
func NewDeposit(folder Folder, name FileName, size int64, content io.Reader) (Deposit, error) {
	if !folder.Valid() || name.String() == "" || size < 0 || content == nil {
		return Deposit{}, ErrInvalidDeposit
	}
	return Deposit{folder: folder, name: name, size: size, content: content}, nil
}

// Folder is the folder the file goes into.
func (d Deposit) Folder() Folder { return d.folder }

// Name is the name the file takes in its folder.
func (d Deposit) Name() FileName { return d.name }

// Size is the number of bytes the content must hold.
func (d Deposit) Size() int64 { return d.size }

// Content is the bytes of the file.
func (d Deposit) Content() io.Reader { return d.content }

// StoredFile designates a deposited file, with the reference the provider gave it, so the file can be shared later.
type StoredFile struct {
	Ref string `json:"ref"`
}

// NewStoredFile checks the reference of a stored file.
func NewStoredFile(ref string) (StoredFile, error) {
	if ref == "" {
		return StoredFile{}, ErrInvalidStoredFile
	}
	return StoredFile{Ref: ref}, nil
}
