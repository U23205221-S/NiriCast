package main

import (
	"path/filepath"
	"testing"
)

func TestJoinInstancesIsAloneOnlyWhenNobodyElseRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "niricast.lock")
	first, alone := joinInstances(path)
	if !alone {
		t.Fatal("first instance should be alone")
	}
	second, alone := joinInstances(path)
	if alone {
		t.Fatal("second instance should see the first one")
	}
	_ = first.Close()
	third, alone := joinInstances(path)
	if alone {
		t.Fatal("third instance should see the second one after the first ended")
	}
	_ = second.Close()
	_ = third.Close()
	last, alone := joinInstances(path)
	if !alone {
		t.Fatal("locks were not released")
	}
	_ = last.Close()

	if lock, alone := joinInstances("niricast.lock"); lock != nil || alone {
		t.Fatal("lock must not be created in the working directory when XDG_RUNTIME_DIR is unset")
	}
}
