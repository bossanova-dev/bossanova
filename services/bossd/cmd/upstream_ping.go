package main

import (
	server "github.com/recurser/bossd/api/daemon"
	"github.com/recurser/bossd/internal/adapter/upstreamping"
)

// upstreamPingingSmoke is the account smoke runner with the third-party key
// ping the daemon uses for profile accounts on add, refresh and test.
type upstreamPingingSmoke struct {
	server.AgentAccountSmokeRunner
	upstreamping.Pinger
}
