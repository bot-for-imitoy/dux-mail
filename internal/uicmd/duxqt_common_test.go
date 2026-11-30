package uicmd

import "testing"

// TestDuxQtArgv pins the argv contract: dqb_main follows the qs CLI, which
// includes argv[0] and takes the config path with -p.
func TestDuxQtArgv(t *testing.T) {
	argv := duxQtArgv("dmail", "/tmp/ui-config.qml")
	want := []string{"dmail", "-p", "/tmp/ui-config.qml"}
	if len(argv) != len(want) {
		t.Fatalf("argv = %v, want %v", argv, want)
	}
	for i := range want {
		if argv[i] != want[i] {
			t.Fatalf("argv = %v, want %v", argv, want)
		}
	}
}
