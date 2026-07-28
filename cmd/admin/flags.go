package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

func flagString(args []string, name, def string) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--"+name && i+1 < len(args) {
			return args[i+1]
		}
		if strings.HasPrefix(a, "--"+name+"=") {
			return strings.TrimPrefix(a, "--"+name+"=")
		}
	}
	return def
}

func flagInt(args []string, name string, def int) int {
	s := flagString(args, name, "")
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		fatal(fmt.Errorf("--%s: %w", name, err))
	}
	return n
}

func flagDuration(args []string, name string, def time.Duration) time.Duration {
	s := flagString(args, name, "")
	if s == "" {
		return def
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		fatal(fmt.Errorf("--%s: %w", name, err))
	}
	return d
}
