package domain

import (
	"strconv"
	"strings"
	"sync/atomic"
)

// ComputerName is what this computer is called to the person: its own name, with
// the number the cloud gives it when another one of theirs has that name.
type ComputerName struct {
	own   string
	cloud atomic.Pointer[string]
}

// NewComputerName returns the name of a computer that calls itself own.
func NewComputerName(own string) *ComputerName { return &ComputerName{own: own} }

// Learn takes over what the cloud calls this computer. It takes only the
// computer's own name, with or without a number: the name goes into what agents
// are told, so the cloud must not be able to put words there.
func (n *ComputerName) Learn(name string) {
	if name != n.own {
		number, ok := strings.CutPrefix(name, n.own+" ")
		if value, err := strconv.ParseUint(number, 10, 16); !ok || err != nil || value < 2 || strconv.FormatUint(value, 10) != number {
			return
		}
	}
	n.cloud.Store(&name)
}

func (n *ComputerName) String() string {
	if name := n.cloud.Load(); name != nil {
		return *name
	}
	return n.own
}
