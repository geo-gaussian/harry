// cspell:ignore PEERCRED
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"syscall"
)

func logEvent(event string, fields map[string]any) {
	entry := map[string]any{"event": event}
	for key, value := range fields {
		entry[key] = value
	}
	data, _ := json.Marshal(entry)
	fmt.Println(string(data))
}

func merge(a, b map[string]any) map[string]any {
	out := make(map[string]any, len(a)+len(b))
	for key, value := range a {
		out[key] = value
	}
	for key, value := range b {
		out[key] = value
	}
	return out
}

func sanitizeError(err error) string {
	if err == nil {
		return ""
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Op + " " + pathErr.Path + ": " + sanitizeError(pathErr.Err)
	}
	var syscallErr syscall.Errno
	if errors.As(err, &syscallErr) {
		return syscallErr.Error()
	}
	return err.Error()
}
