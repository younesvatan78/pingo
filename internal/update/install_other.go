//go:build !windows && !linux

package update

import "errors"

func Kind() string { return "" }

func Install(string) error { return errors.New("updates are not supported on this system") }
