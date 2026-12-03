package logging

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func privateLogPath(t *testing.T) string {
	t.Helper()
	directory := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(directory, "daemon.log")
}

func TestRotationRetainsBoundedPrivateBackups(t *testing.T) {
	path := privateLogPath(t)
	writer, err := Open(path, 8, 2)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"one\n", "two\n", "three\n", "four\n", "five\n"} {
		if _, err := writer.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	for name, expected := range map[string]string{path: "five\n", path + ".1": "four\n", path + ".2": "three\n"} {
		raw, err := os.ReadFile(name)
		if err != nil || string(raw) != expected {
			t.Fatalf("rotation must retain the newest complete records: %s %v", name, err)
		}
		info, _ := os.Stat(name)
		if info.Mode().Perm() != 0600 {
			t.Fatal("rotated logs must remain private")
		}
	}
	if _, err := os.Stat(path + ".3"); !os.IsNotExist(err) {
		t.Fatal("rotation must never exceed the configured backup count")
	}
}

func TestOversizedRecordStaysIntactAndNextWriteRotates(t *testing.T) {
	path := privateLogPath(t)
	writer, err := Open(path, 8, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	record := strings.Repeat("x", 30) + "\n"
	if _, err := writer.Write([]byte(record)); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("next\n")); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path + ".1")
	if string(raw) != record {
		t.Fatal("rotation must not truncate oversized JSON records")
	}
}

func TestUnsafeLogPathsAndOptionsFailClosed(t *testing.T) {
	path := privateLogPath(t)
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, 8, 1); err == nil {
		t.Fatal("log symlinks must be rejected")
	}
	raw, _ := os.ReadFile(outside)
	if string(raw) != "preserve" {
		t.Fatal("unsafe paths must not alter another file")
	}
	for _, options := range []struct {
		size    int64
		backups int
	}{{0, 1}, {8, 0}, {8, 21}} {
		if _, err := Open(privateLogPath(t), options.size, options.backups); err == nil {
			t.Fatal("invalid rotation policy must fail")
		}
	}
}

func TestConcurrentWritesRemainComplete(t *testing.T) {
	path := privateLogPath(t)
	writer, err := Open(path, 4096, 1)
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	for i := 0; i < 10; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for n := 0; n < 10; n++ {
				if _, err := writer.Write([]byte("record\n")); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	workers.Wait()
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if strings.Count(string(raw), "record\n") != 100 {
		t.Fatal("concurrent logging must preserve each complete record")
	}
}
