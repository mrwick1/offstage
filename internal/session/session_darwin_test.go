package session

import (
	"os"
	"testing"
)

func TestProcStartOnMacOS(t *testing.T) {
	start, err := ProcStart(os.Getpid())
	if err != nil || start == 0 || !PIDAlive(os.Getpid(), start) || PIDAlive(os.Getpid(), start+1) {
		t.Fatalf("start %d, %v", start, err)
	}
	if PIDAlive(999999999, 0) {
		t.Error("a pid that no process has is alive")
	}
	if procComm(os.Getpid()) == "" {
		t.Error("no name")
	}
}
