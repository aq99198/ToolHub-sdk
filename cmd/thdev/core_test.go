package main

import (
	"archive/zip"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureCoreVerifiesArchiveAndCachedBinary(t *testing.T) {
	dir := t.TempDir()
	const name = "toolhub-core"
	zipPath := filepath.Join(t.TempDir(), "core.zip")
	file, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	member, err := writer.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("runtime")
	if _, err = member.Write(data); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	digest, err := fileSHA256(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	asset := coreAsset{digest, fmt.Sprintf("%x", sha256.Sum256(data))}
	calls := 0
	fetch := func(string, string) (string, error) { calls++; return zipPath, nil }
	if _, err = ensureCore(dir, name, "x.zip", coreAsset{"wrong", asset.binarySHA}, fetch); err == nil {
		t.Fatal("accepted invalid archive")
	}
	if _, err = ensureCore(dir, name, "x.zip", coreAsset{digest, "wrong"}, fetch); err == nil {
		t.Fatal("accepted invalid binary")
	}
	if _, err = os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
		t.Fatal("failed check installed executable")
	}
	path, err := ensureCore(dir, name, "x.zip", asset, fetch)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ensureCore(dir, name, "x.zip", asset, fetch); err != nil || calls != 3 {
		t.Fatalf("cache miss: %v %d", err, calls)
	}
	if err = os.WriteFile(path, []byte("changed"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = ensureCore(dir, name, "x.zip", asset, fetch); err != nil || calls != 4 {
		t.Fatalf("cache repair failed: %v %d", err, calls)
	}
}
