// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package artifactfs owns confined, integrity-checked artifact publication.
package artifactfs

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

var ErrIntegrity = errors.New("materialized generation or installation PKI failed integrity validation")

func Digest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func Directory(root *os.Root, name string, mode fs.FileMode) error {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return root.Mkdir(name, mode)
	}
	if err != nil || !info.IsDir() || info.Mode().Perm() != mode {
		return ErrIntegrity
	}
	return nil
}

func TempDirectory(root *os.Root, parent, prefix string) (string, error) {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", err
	}
	name := filepath.Join(parent, prefix+hex.EncodeToString(token[:]))
	return name, root.Mkdir(name, 0700)
}

func Write(root *os.Root, name string, raw []byte, mode fs.FileMode) error {
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Chmod(mode); err != nil {
		return err
	}
	if _, err := f.Write(raw); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return f.Close()
}

func SyncDirectory(root *os.Root, name string) error {
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func Read(root *os.Root, name string, mode fs.FileMode) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != mode || info.Size() > 16<<20 {
		return nil, ErrIntegrity
	}
	return root.ReadFile(name)
}
