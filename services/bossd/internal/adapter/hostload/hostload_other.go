//go:build !darwin && !linux

package hostload

import "errors"

func read() (Reading, error) {
	return Reading{}, errors.New("not supported on this platform")
}
