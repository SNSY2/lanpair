package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

func TestSpoolReadWhileWritingAndClose(t *testing.T) {
	t.Setenv("TMP", t.TempDir())
	file, err := newSpool()
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString("abcd"); err != nil {
		t.Fatal(err)
	}
	var readers sync.WaitGroup
	for i := range 3 {
		readers.Go(func() {
			buf := make([]byte, 2)
			if _, err := file.ReadAt(buf, int64(i)); err != nil || string(buf) != "abcd"[i:i+2] {
				t.Errorf("read at %d got %q, %v", i, buf, err)
			}
		})
	}
	_, err = file.WriteString("ef")
	readers.Wait()
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 6)
	if _, err := file.ReadAt(buf, 0); err != nil || string(buf) != "abcdef" {
		t.Fatalf("after append got %q, %v", buf, err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file.Name()); !os.IsNotExist(err) {
		t.Fatalf("stat after close: %v", err)
	}
}

func TestSpoolDeletedOnProcessExit(t *testing.T) {
	if os.Getenv("LANPAIR_SPOOL_TEST_CHILD") == "1" {
		file, err := newSpool()
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close() // os.Exit skips this and keeps the handle live until exit.
		fmt.Print(file.Name())
		os.Exit(0)
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestSpoolDeletedOnProcessExit$")
	cmd.Env = append(os.Environ(), "TMP="+dir, "LANPAIR_SPOOL_TEST_CHILD=1")
	path, err := cmd.CombinedOutput()
	if err != nil || filepath.Dir(string(path)) != dir {
		t.Fatalf("child output %q, %v", path, err)
	}
	if _, err := os.Stat(string(path)); !os.IsNotExist(err) {
		t.Fatalf("stat after process exit: %v", err)
	}
}
