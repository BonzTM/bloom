package downloadmanager

import (
	"context"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
)

const connectionPageSize = 100

var _ core.ConnectionChecker = (*Service)(nil)

// Connections lists every registered manager.
func (s *Service) Connections(ctx context.Context) ([]core.Connection, error) {
	var connections []core.Connection
	after := ""
	for {
		managers, err := s.List(ctx, after, connectionPageSize)
		if err != nil {
			return nil, err
		}
		for _, manager := range managers {
			connections = append(connections, core.Connection{
				Kind: core.ConnectionDownloadManager, ID: manager.ID, Name: manager.Name,
			})
		}
		if len(managers) < connectionPageSize {
			return connections, nil
		}
		after = core.MediaServerNameKey(managers[len(managers)-1].Name)
	}
}

// CheckConnection asks a manager for its status, which needs the stored key.
func (s *Service) CheckConnection(ctx context.Context, id string) error {
	adapter, err := s.adapterByID(ctx, id)
	if err != nil {
		return err
	}
	if prober, ok := adapter.(core.ConnectionProber); ok {
		err = prober.CheckAccess(ctx)
	} else {
		_, err = adapter.Probe(ctx)
	}
	if err != nil {
		return fmt.Errorf("check download manager: %w", err)
	}
	return nil
}
