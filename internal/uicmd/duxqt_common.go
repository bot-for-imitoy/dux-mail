package uicmd

// duxQtArgv is the argv dux-qt-base expects.
//
// dqb_main follows the `qs` CLI contract and expects argv[0] to be present,
// exactly like a normal process. Quickshell only accepts a config path with
// `-p`, so the generated wrapper carries both the entry point and the snapshot.
func duxQtArgv(program, configPath string) []string {
	return []string{program, "-p", configPath}
}
