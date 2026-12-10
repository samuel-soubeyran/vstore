package main

import (
	"fmt"
	"os"
	"runtime/debug"
)

// HandleErr prints an error to stderr. Stack traces only when VSTORE_DEBUG is set.
// Never pass secrets (values, keys, passwords) in msg.
func HandleErr(err error, msg string) {
	fmt.Fprintf(os.Stderr, "vstore: %s: %v\n", msg, err)
	if os.Getenv("VSTORE_DEBUG") != "" {
		debug.PrintStack()
	}
}

func Fatal(err error, msg string) {
	HandleErr(err, msg)
	os.Exit(1)
}

func Warn(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, "vstore: "+format+"\n", args...)
}
