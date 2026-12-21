//go:build !darwin || !cgo

package terminal

func processExecutable(int) string { return "" }

func processInExec(int) bool { return false }

func processShortStat(int) (int, string, bool) { return 0, "", false }

func darwinProcessStart(int) string { return "" }

func darwinProcessArgs(int) []string { return nil }

func darwinProcessCwd(int) (string, bool) { return "", false }

func darwinProcessGroupLeader(int) (ProcessInfo, bool) { return ProcessInfo{}, false }
