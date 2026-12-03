package main

import (
	"os"
	"testing"
)

// TestMain keeps every test away from the real ~/.atrui folder: the event
// log, the command socket and the project list all live in a throwaway one.
// The folder is under /tmp because Unix socket paths are limited to about 100
// characters on macOS.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("/tmp", "atrui-test")
	if err != nil {
		panic(err)
	}
	os.Setenv("ATRUI_HOME", home)
	os.Setenv("ATRUI_SOCK", home+"/run.sock")
	os.Setenv("ATRUI_BUS_DB", home+"/bus.db")
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
