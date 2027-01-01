package main

import (
	"path/filepath"
	"testing"
)

func TestInstanceLockHasOneHolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "niricast.lock")
	first, ok := acquireInstanceLock(path)
	if !ok {
		t.Fatal("first instance could not take the lock")
	}
	if _, ok := acquireInstanceLock(path); ok {
		t.Fatal("second instance took a lock that is in use")
	}
	_ = first.Close()
	again, ok := acquireInstanceLock(path)
	if !ok {
		t.Fatal("lock was not released")
	}
	_ = again.Close()

	if _, ok := acquireInstanceLock("niricast.lock"); ok {
		t.Fatal("lock must not be created in the working directory when XDG_RUNTIME_DIR is unset")
	}
}
