package mediaserver

import (
	"context"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
)

const connectionPageSize = 100

var _ core.ConnectionChecker = (*Service)(nil)

// Connections lists every registered server.
func (s *Service) Connections(ctx context.Context) ([]core.Connection, error) {
	var connections []core.Connection
	after := ""
	for {
		servers, err := s.ListInviteServers(ctx, after, connectionPageSize)
		if err != nil {
			return nil, err
		}
		for _, server := range servers {
			connections = append(connections, core.Connection{
				Kind: core.ConnectionMediaServer, ID: server.ID, Name: server.Name,
			})
		}
		if len(servers) < connectionPageSize {
			return connections, nil
		}
		after = core.MediaServerNameKey(servers[len(servers)-1].Name)
	}
}

// CheckConnection asks a server for its identity, which needs the stored key. It
// takes no slot: many images at once would otherwise look like an outage.
func (s *Service) CheckConnection(ctx context.Context, id string) error {
	call, err := s.adapterWithoutSlot(ctx, id, "probe")
	if err != nil {
		return err
	}
	defer call.release()
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	if _, err := call.entry.adapter.Probe(callCtx); err != nil {
		return fmt.Errorf("check media server: %w", err)
	}
	return nil
}
