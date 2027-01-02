package core

import (
	"context"
	"time"
)

// RefusedSendsInRow is how many sends one after the other a client must refuse until they are
// no longer about a single release.
const RefusedSendsInRow = 3

// The reasons of AlertSendsStuck.
const (
	AlertReasonSendsRefused   = "refused"
	AlertReasonSendsUncertain = "uncertain"
	// AlertReasonTakesNothing is a setting at the client, which a person has to change.
	AlertReasonTakesNothing = "takes_nothing"
)

// ClientSends is how the sends to one registered client ended.
type ClientSends struct {
	ClientID, ClientName string
	// Refused is how many of the newest RefusedSendsInRow answers of the client were clear
	// refusals. What a person gave up does not count, and neither does a failure of a site.
	Refused int
	// UncertainSince is when the oldest send that is uncertain now became so, or zero.
	UncertainSince time.Time
	// WaitsSince is since when a release waits because of a setting of the client, and the
	// client has taken no other one. It is zero when none waits for that.
	WaitsSince time.Time
}

// ClientSendsReader reads the sends of every registered client.
type ClientSendsReader interface {
	ClientSends(ctx context.Context) ([]ClientSends, error)
}
