package main

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"syscall"
)

func newSpool() (*os.File, error) {
	const fileFlagDeleteOnClose = 0x04000000
	path := filepath.Join(os.TempDir(), "lanpair-"+rand.Text()+".tmp")
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		0, nil, syscall.CREATE_NEW, fileFlagDeleteOnClose|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, &os.PathError{Op: "create", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}
